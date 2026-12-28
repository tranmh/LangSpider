// Package repo turns a git URL or local path into a directory of source files.
package repo

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Source is a validated repository location.
type Source struct {
	// ID identifies the repo everywhere (Repo.id, API paths, cache directory).
	// It matches ValidID and is stable for the same source; the https and ssh
	// URLs of one repo share an ID.
	ID   string
	Name string
	// Location is the clone URL or the absolute path of a local directory.
	Location string
	Local    bool
}

var (
	validID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	// Hosts and users must not start with "-": ssh would read them as options.
	validHost = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(:[0-9]+)?$`)
	validUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	scpLike   = regexp.MustCompile(`^([^@/:\s]+)@([^@/:\s]+):([^\s]+)$`)
	notSlug   = regexp.MustCompile(`[^a-z0-9]+`)
)

// ValidID reports whether id has the form of a Source.ID. Such ids are safe to
// use as a single path element.
func ValidID(id string) bool { return validID.MatchString(id) }

// ParseSource validates a user-supplied repo location. Accepted are https://,
// ssh:// and git:// URLs, scp-like user@host:path, and existing local
// directories. Everything else git understands is rejected: file:// and
// bare-path clones (local paths are read in place instead), http:// (no
// integrity), and ext:: and other remote helpers (they run commands).
func ParseSource(s string) (Source, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return Source{}, errors.New("empty repository source")
	case strings.HasPrefix(s, "-"):
		return Source{}, errors.New("repository source must not start with '-'")
	case strings.Contains(s, "://"):
		return parseURL(s)
	}
	if m := scpLike.FindStringSubmatch(s); m != nil {
		return remote(s, m[1], m[2], m[3])
	}
	return parseLocal(s)
}

func parseURL(s string) (Source, error) {
	u, err := url.Parse(s)
	if err != nil {
		// url.Error repeats the input, which may contain credentials.
		return Source{}, errors.New("malformed repository URL")
	}
	switch u.Scheme {
	case "https", "git":
		if u.User != nil {
			return Source{}, errors.New("credentials in repository URLs are not supported; configure a git credential helper")
		}
	case "ssh":
		if _, ok := u.User.Password(); ok {
			return Source{}, errors.New("passwords in repository URLs are not supported")
		}
	default:
		return Source{}, fmt.Errorf("unsupported URL scheme %q: use https, ssh or git", u.Scheme)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return Source{}, errors.New("repository URL must not have a query or fragment")
	}
	return remote(s, u.User.Username(), u.Host, u.Path)
}

func remote(location, user, host, repoPath string) (Source, error) {
	if !validHost.MatchString(host) || user != "" && !validUser.MatchString(user) {
		return Source{}, errors.New("invalid host or user in repository URL")
	}
	if strings.HasPrefix(repoPath, "-") {
		return Source{}, errors.New("repository path must not start with '-'")
	}
	p := strings.TrimSuffix(path.Clean("/"+repoPath), ".git")
	if strings.Trim(p, "/") == "" {
		return Source{}, errors.New("repository URL has no path")
	}
	name := path.Base(p)
	return Source{
		ID:       makeID(name, strings.ToLower(host)+p),
		Name:     name,
		Location: location,
	}, nil
}

func parseLocal(s string) (Source, error) {
	abs, err := filepath.Abs(s)
	if err != nil {
		return Source{}, err
	}
	// The same directory reached through a symlink is the same repo.
	dir, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return Source{}, fmt.Errorf("not a supported URL or an existing directory: %s", s)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return Source{}, fmt.Errorf("not a directory: %s", s)
	}
	name := filepath.Base(dir)
	return Source{ID: makeID(name, "path:"+dir), Name: name, Location: dir, Local: true}, nil
}

// makeID combines a readable slug with a hash of the full location.
func makeID(name, key string) string {
	slug := notSlug.ReplaceAllString(strings.ToLower(name), "-")
	slug = strings.Trim(slug[:min(len(slug), 40)], "-")
	sum := sha256.Sum256([]byte(key))
	return cmp.Or(slug, "repo") + "-" + hex.EncodeToString(sum[:5])
}
