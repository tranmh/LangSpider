package api

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// checkHost refuses requests that name another host than this server. A website
// can point its own domain at 127.0.0.1 (DNS rebinding) and is then of the same
// origin as this server for the browser, but it cannot change the Host header.
//
// Allowed are the names of the loopback interface, the address that the server
// listens on, and the configured names, each with any port: a port does not help
// an attacker, and the development server passes its own on.
func checkHost(options Options, next http.Handler) http.Handler {
	allowed := map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true}
	if host, _, err := net.SplitHostPort(options.Addr); err == nil {
		if ip, err := netip.ParseAddr(host); err != nil || !ip.IsUnspecified() {
			allowed[strings.ToLower(host)] = true
		}
	}
	delete(allowed, "")
	for _, name := range options.AllowedHosts {
		allowed[hostName(name)] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name := hostName(r.Host); name == "" || !allowed[name] {
			writeError(w, http.StatusForbidden, fmt.Sprintf("the host %q is not allowed; add it to LANGSPIDER_ALLOWED_HOSTS if it is this server", r.Host))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// hostName returns the host of "host", "host:port", "[::1]" or "[::1]:port" in
// lower case, or nothing if it has none of these forms.
func hostName(s string) string {
	s = strings.ToLower(s)
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		host = s
		if inner, ok := strings.CutPrefix(s, "["); ok {
			host, ok = strings.CutSuffix(inner, "]")
			if ip, err := netip.ParseAddr(host); !ok || err != nil || !ip.Is6() {
				return ""
			}
		}
	} else if strings.Trim(port, "0123456789") != "" {
		return ""
	}
	return host
}
