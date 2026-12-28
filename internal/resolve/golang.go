package resolve

import (
	"path"
	"regexp"
	"strings"

	"golang.org/x/mod/modfile"

	"langspider/internal/lang"
)

type goModule struct {
	dir      string // "." for the repo root
	path     string
	requires []string
}

type goResolver struct {
	modules map[string]*goModule   // by directory
	byPath  map[string][]*goModule // by module path; fixtures often share one
	files   map[string][]string    // directory -> non-test files
}

func newGoResolver(idx *index) *goResolver {
	r := &goResolver{
		modules: map[string]*goModule{},
		byPath:  map[string][]*goModule{},
		files:   map[string][]string{},
	}
	for _, p := range idx.Paths {
		if path.Base(p) != "go.mod" {
			continue
		}
		data, err := idx.Read(p)
		if err != nil {
			continue
		}
		m := &goModule{dir: path.Dir(p), path: modfile.ModulePath(data)}
		if m.path == "" {
			continue
		}
		// ParseLax ignores directives of newer Go versions.
		if f, err := modfile.ParseLax(p, data, nil); err == nil {
			for _, req := range f.Require {
				m.requires = append(m.requires, req.Mod.Path)
			}
		}
		r.modules[m.dir] = m
		r.byPath[m.path] = append(r.byPath[m.path], m)
	}
	for _, f := range idx.Files {
		if f.Language == "go" && !strings.HasSuffix(f.Path, "_test.go") {
			dir := path.Dir(f.Path)
			r.files[dir] = append(r.files[dir], f.Path)
		}
	}
	return r
}

func (r *goResolver) Resolve(from *lang.FileFacts, imp lang.Import) Target {
	fromDir := path.Dir(from.Path)
	if strings.HasPrefix(imp.Raw, "./") || strings.HasPrefix(imp.Raw, "../") { // GOPATH mode only
		return Target{Files: r.files[path.Join(fromDir, imp.Raw)]}
	}
	// The longest matching module path wins, as nested modules carve their
	// directory out of the outer module.
	for prefix := range ancestors(imp.Raw) {
		candidates := r.byPath[prefix]
		if len(candidates) == 0 {
			continue
		}
		m := nearestModule(candidates, fromDir)
		return Target{Files: r.files[path.Join(m.dir, strings.TrimPrefix(imp.Raw, prefix))]}
	}
	return r.external(fromDir, imp.Raw)
}

// nearestModule prefers the module containing dir, innermost first, and
// otherwise the one closest to the repo root.
func nearestModule(candidates []*goModule, dir string) *goModule {
	best := candidates[0]
	for d := range ancestors(dir) {
		for _, m := range candidates {
			if m.dir == d {
				return m
			}
		}
	}
	for _, m := range candidates[1:] {
		if depth(m.dir) < depth(best.dir) {
			best = m
		}
	}
	return best
}

func (r *goResolver) external(fromDir, importPath string) Target {
	for d := range ancestors(fromDir) {
		m := r.modules[d]
		if m == nil {
			continue
		}
		longest := ""
		for _, req := range m.requires {
			if len(req) > len(longest) && (importPath == req || strings.HasPrefix(importPath, req+"/")) {
				longest = req
			}
		}
		if longest != "" {
			return Target{External: longest}
		}
		break
	}
	first, _, _ := strings.Cut(importPath, "/")
	if !strings.Contains(first, ".") { // includes cgo's "C"
		return Target{External: importPath, Builtin: true}
	}
	return Target{External: guessModule(importPath)}
}

var majorVersion = regexp.MustCompile(`^v[0-9]+$`)

// guessModule derives a module path from an import path that no go.mod
// requirement covers, based on the conventions of well-known hosts.
func guessModule(importPath string) string {
	parts := strings.Split(importPath, "/")
	n := 2 // vanity hosts: go.uber.org/zap, k8s.io/api
	switch parts[0] {
	case "github.com", "gitlab.com", "bitbucket.org", "golang.org":
		n = 3
	case "gopkg.in":
		if len(parts) > 2 && !strings.Contains(parts[1], ".v") {
			n = 3
		}
	}
	if len(parts) > n && majorVersion.MatchString(parts[n]) {
		n++
	}
	return strings.Join(parts[:min(n, len(parts))], "/")
}
