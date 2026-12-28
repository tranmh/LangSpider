package resolve

import (
	"path"
	"strings"

	"langspider/internal/lang"
)

// jsResolver resolves JavaScript and TypeScript imports.
type jsResolver struct {
	idx      *index
	configs  map[string]*tsconfig  // by directory of the importing file
	packages map[string]*jsPackage // packages in the repo, by name
}

func newJSResolver(idx *index) *jsResolver {
	r := &jsResolver{idx: idx, configs: map[string]*tsconfig{}, packages: map[string]*jsPackage{}}
	r.loadPackages()
	return r
}

func (r *jsResolver) Resolve(from *lang.FileFacts, imp lang.Import) Target {
	spec, tsFirst := imp.Raw, from.Language == "typescript"
	dir := path.Dir(from.Path)
	if isRelative(spec) {
		return r.probe(path.Join(dir, spec), tsFirst)
	}
	if name, ok := strings.CutPrefix(spec, "node:"); ok {
		return Target{External: packageName(name), Builtin: true}
	}

	aliased := false
	if c := r.configFor(dir); c != nil {
		t, matched := r.viaPaths(c, spec, tsFirst)
		if t.Resolved() {
			return t
		}
		aliased = matched
		if c.baseURL != "" {
			if t := r.probe(path.Join(c.baseURL, spec), tsFirst); t.Resolved() {
				return t
			}
		}
	}
	// "#x" (package.json imports), "/x" (served from the web root) and "@/x" or
	// "~/x" (bundler aliases) all refer to the repo itself, not to a package.
	if aliased || spec == "" || strings.ContainsRune("#/~", rune(spec[0])) || strings.HasPrefix(spec, "@/") {
		return Target{}
	}
	name := packageName(spec)
	if nodeBuiltins[name] {
		return Target{External: name, Builtin: true}
	}
	if pkg := r.packages[name]; pkg != nil {
		return r.inPackage(pkg, strings.TrimPrefix(strings.TrimPrefix(spec, name), "/"), tsFirst)
	}
	return Target{External: name}
}

func isRelative(spec string) bool {
	return spec == "." || spec == ".." || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../")
}

// packageName cuts a bare specifier down to "pkg" or "@scope/pkg".
// Specifiers with a scheme ("https://...", "bun:test") are kept whole.
func packageName(spec string) string {
	if strings.Contains(spec, ":") {
		return spec
	}
	n := 1
	if strings.HasPrefix(spec, "@") {
		n = 2
	}
	parts := strings.SplitN(spec, "/", n+1)
	return strings.Join(parts[:min(n, len(parts))], "/")
}

// viaPaths applies the config's "paths". matched reports that a specific
// pattern applied, so the specifier is an alias even if no file was found.
func (r *jsResolver) viaPaths(c *tsconfig, spec string, tsFirst bool) (t Target, matched bool) {
	best, star := "", ""
	for pattern := range c.paths {
		prefix, suffix, wildcard := strings.Cut(pattern, "*")
		if !wildcard {
			if pattern == spec {
				best, star = pattern, ""
				break
			}
			continue
		}
		if len(spec) < len(prefix)+len(suffix) || !strings.HasPrefix(spec, prefix) || !strings.HasSuffix(spec, suffix) {
			continue
		}
		bestPrefix, _, _ := strings.Cut(best, "*")
		if best == "" || len(prefix) > len(bestPrefix) || len(prefix) == len(bestPrefix) && pattern < best {
			best, star = pattern, spec[len(prefix):len(spec)-len(suffix)]
		}
	}
	if best == "" {
		return Target{}, false
	}
	matched = best != "*"
	for _, substitution := range c.paths[best] {
		p := path.Join(c.pathsDir, strings.Replace(substitution, "*", star, 1))
		if t := r.probe(p, tsFirst); t.Resolved() {
			return t, true
		}
		if strings.Contains(p, "node_modules/") {
			matched = false // points at an installed package
		}
	}
	return Target{}, matched
}

// inPackage resolves an import of a package that lives in the repo.
func (r *jsResolver) inPackage(pkg *jsPackage, sub string, tsFirst bool) Target {
	var candidates []string
	if sub == "" {
		candidates = append(candidates, pkg.entries...)
		candidates = append(candidates, "src/index", "index", "lib/index")
	} else {
		candidates = append(candidates, pkg.exportPaths("./"+sub)...)
		candidates = append(candidates, sub, "src/"+sub)
	}
	for _, c := range candidates {
		if t := r.probe(path.Join(pkg.dir, c), tsFirst); t.Resolved() {
			return t
		}
		// Entries usually name build output, which is not in the repo.
		for _, src := range sourceOf(c) {
			if t := r.probe(path.Join(pkg.dir, src), tsFirst); t.Resolved() {
				return t
			}
		}
	}
	return Target{}
}

func (p *jsPackage) exportPaths(sub string) []string {
	if raw, ok := p.exports[sub]; ok {
		return appendExportPaths(nil, raw)
	}
	// The longest matching pattern wins.
	best, star := "", ""
	for pattern := range p.exports {
		prefix, suffix, wildcard := strings.Cut(pattern, "*")
		better := len(pattern) > len(best) || len(pattern) == len(best) && pattern < best
		if wildcard && better && len(sub) >= len(prefix)+len(suffix) &&
			strings.HasPrefix(sub, prefix) && strings.HasSuffix(sub, suffix) {
			best, star = pattern, sub[len(prefix):len(sub)-len(suffix)]
		}
	}
	if best == "" {
		return nil
	}
	paths := appendExportPaths(nil, p.exports[best])
	for i := range paths {
		paths[i] = strings.ReplaceAll(paths[i], "*", star)
	}
	return paths
}

// sourceOf guesses the sources of a build output path, without extension:
// dist/esm/a.js -> src/esm/a, src/a, esm/a, a.
func sourceOf(p string) []string {
	p = strings.TrimPrefix(path.Clean(p), "/")
	for _, ext := range []string{".d.ts", ".d.mts", ".d.cts", ".js", ".mjs", ".cjs"} {
		if s, ok := strings.CutSuffix(p, ext); ok {
			p = s
			break
		}
	}
	out, rest, ok := strings.Cut(p, "/")
	if !ok || out != "dist" && out != "build" && out != "lib" && out != "out" {
		return nil
	}
	candidates := []string{"src/" + rest}
	_, inner, nested := strings.Cut(rest, "/")
	if nested {
		candidates = append(candidates, "src/"+inner)
	}
	candidates = append(candidates, rest)
	if nested {
		candidates = append(candidates, inner)
	}
	return candidates
}

var (
	tsProbeExts = []string{".ts", ".tsx", ".mts", ".cts", ".d.ts", ".d.mts", ".d.cts"}
	jsProbeExts = []string{".js", ".jsx", ".mjs", ".cjs"}
	// emittedFrom maps an output extension to the sources it is compiled from.
	emittedFrom = map[string][]string{
		".js":  {".ts", ".tsx", ".d.ts"},
		".jsx": {".tsx"},
		".mjs": {".mts", ".d.mts"},
		".cjs": {".cts", ".d.cts"},
	}
)

// probe finds the file that a path without node_modules lookup refers to: the
// exact file, the source of a compiled file, the path with an extension added,
// or a directory's index. tsFirst decides between a.ts and a.js.
func (r *jsResolver) probe(p string, tsFirst bool) Target {
	exts := append(jsProbeExts[:len(jsProbeExts):len(jsProbeExts)], tsProbeExts...)
	if tsFirst {
		exts = append(tsProbeExts[:len(tsProbeExts):len(tsProbeExts)], jsProbeExts...)
	}
	candidates := []string{p}
	ext := path.Ext(p)
	for _, src := range emittedFrom[ext] {
		candidates = append(candidates, strings.TrimSuffix(p, ext)+src)
	}
	for _, e := range exts {
		candidates = append(candidates, p+e)
	}
	for _, e := range exts {
		candidates = append(candidates, path.Join(p, "index"+e))
	}
	for _, c := range candidates {
		if r.idx.files[c] {
			return Target{Files: []string{c}}
		}
	}
	if file, _, ok := strings.Cut(p, "?"); ok { // bundler suffix: ./worker.ts?worker
		return r.probe(file, tsFirst)
	}
	for _, c := range []string{p, p + ".json"} {
		if r.idx.paths[c] {
			return Target{Asset: c}
		}
	}
	return Target{}
}

// nodeBuiltins lists the Node modules importable without the node: prefix.
var nodeBuiltins = func() map[string]bool {
	m := map[string]bool{}
	for _, name := range strings.Fields(`
		assert async_hooks buffer child_process cluster console constants crypto
		dgram diagnostics_channel dns domain events fs http http2 https inspector
		module net os path perf_hooks process punycode querystring readline repl
		stream string_decoder sys timers tls trace_events tty url util v8 vm wasi
		worker_threads zlib`) {
		m[name] = true
	}
	return m
}()
