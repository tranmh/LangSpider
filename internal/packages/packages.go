// Package packages derives the package graph of a repo from its resolved
// imports and its manifests.
//
// # Packages of the repo (internal)
//
// Every source file belongs to exactly one internal package of its ecosystem
// (lang.Ecosystem: JavaScript and TypeScript share one, C and C++ share one):
//
//	Go       the import path: module path and directory. Test files belong to
//	         the package of their directory, also those of an x_test package.
//	Python   the dotted name of the package directory, counted from the first
//	         directory above it without __init__.py: src/app/db/x.py is in app.db.
//	PHP      the namespace, the first one if a file has several.
//	C#       the namespace of the first type in the file. A file without any,
//	         such as Program.cs, is in the root namespace of its project.
//	JS/TS    in a repo with workspaces, the name in the nearest package.json and
//	         the directory below that: @acme/ui/src/forms. Else the directory.
//	C/C++    the directory.
//
// Wherever a rule has no answer (Go without go.mod, Python scripts outside of a
// package, PHP without namespace, C# without project) it is the directory,
// relative to the repo, "." being the root. If a Go or Python name comes up in
// several places (two services that both have a package "app"), these are
// different packages, and all of them are called after their directory.
//
// # External packages
//
// They are what the resolvers put in Target.External: Go modules, npm packages,
// PyPI distributions, Composer packages or PHP namespaces, NuGet packages or C#
// namespaces, and for C and C++ the first directory of the include or the name
// of the header. Builtin ones belong to the standard library or the platform.
// Dependencies that manifests declare are matched by name (manifest.Key), which
// gives them a version and a scope; those that nothing imports are packages too.
// Dependencies on another package of the same repo are left out.
//
// Should an external package have the name of an internal one, " (external)" is
// added to its name, as names are unique in an ecosystem.
//
// # Dependencies
//
// Package A depends on B if a file of A imports a file of B, or B itself if it
// is external. The weight is the number of imports: import statements, and in C#
// and PHP also the distinct types that a file uses by name. One statement counts
// once for each package it reaches, however many files that is.
package packages

import (
	"cmp"
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strings"

	"langspider/internal/lang"
	"langspider/internal/manifest"
	"langspider/internal/resolve"
)

// Key identifies a package in a repo.
type Key struct {
	Language string // see lang.Ecosystem
	Name     string
}

type Package struct {
	Key
	External bool
	Builtin  bool
	// Version holds the distinct declared versions, joined by ", ".
	Version string
	Files   int // of the package itself, so 0 if external
	LOC     int
}

// Use is the dependency of a file on an external package.
type Use struct {
	Path    string
	Package Key
	Count   int // number of imports
}

// Dependency is the dependency From -> To.
type Dependency struct {
	From, To Key
	Weight   int // number of imports
	Files    int // distinct importing files
}

// Declaration is a dependency of the repo according to a manifest.
type Declaration struct {
	Package  Key
	Version  string
	Scope    string
	Manifest string
}

type Graph struct {
	Packages     []Package
	OfFile       map[string]Key // by path
	Uses         []Use
	Dependencies []Dependency
	Declarations []Declaration
}

// Build derives the package graph. The order of the results is deterministic.
func Build(paths []string, files []lang.FileFacts, imports []resolve.ResolvedImport, manifests []manifest.Manifest, read func(string) ([]byte, error)) Graph {
	g := Graph{OfFile: newNamer(paths, files, manifests, read).nameAll(files)}

	packages := map[Key]*Package{}
	for _, f := range files {
		key := g.OfFile[f.Path]
		p := packages[key]
		if p == nil {
			p = &Package{Key: key}
			packages[key] = p
		}
		p.Files++
		p.LOC += f.LOC
	}

	// Under this key a declared dependency finds the package that is imported.
	external := map[Key]Key{}
	addExternal := func(language, name string, builtin bool) Key {
		match := Key{language, manifest.Key(language, name)}
		if key, ok := external[match]; ok {
			return key
		}
		key := Key{language, name}
		if p := packages[key]; p != nil && !p.External {
			key.Name += " (external)"
		}
		packages[key] = &Package{Key: key, External: true, Builtin: builtin}
		external[match] = key
		return key
	}

	type use struct {
		path string
		to   Key
	}
	type pair struct{ from, to Key }
	uses := map[use]int{}
	dependencies := map[pair]*Dependency{}
	lastFile := map[pair]string{} // imports come file by file
	depend := func(file string, to Key) {
		key := pair{g.OfFile[file], to}
		if key.from == to {
			return
		}
		d := dependencies[key]
		if d == nil {
			d = &Dependency{From: key.from, To: to}
			dependencies[key] = d
		}
		d.Weight++
		if lastFile[key] != file {
			lastFile[key] = file
			d.Files++
		}
	}
	for _, imp := range imports {
		if name := imp.Target.External; name != "" {
			to := addExternal(lang.Ecosystem(imp.Language), name, imp.Target.Builtin)
			uses[use{imp.From, to}]++
			depend(imp.From, to)
			continue
		}
		var reached []Key
		for _, f := range imp.Target.Files {
			if to := g.OfFile[f]; !slices.Contains(reached, to) {
				reached = append(reached, to)
				depend(imp.From, to)
			}
		}
	}

	projects := map[Key]bool{}
	for _, m := range manifests {
		if m.Project != "" {
			projects[Key{string(m.Ecosystem), manifest.Key(m.Ecosystem.Language(), m.Project)}] = true
		}
	}
	versions := map[Key][]string{}
	for _, m := range manifests {
		language := m.Ecosystem.Language()
		for _, d := range m.Dependencies {
			if projects[Key{string(m.Ecosystem), manifest.Key(language, d.Name)}] {
				continue
			}
			key := addExternal(language, d.Name, false)
			g.Declarations = append(g.Declarations, Declaration{key, d.Version, d.Scope, m.Path})
			if d.Version != "" && !slices.Contains(versions[key], d.Version) {
				versions[key] = append(versions[key], d.Version)
			}
		}
	}
	for key, list := range versions {
		packages[key].Version = strings.Join(list, ", ")
	}

	compare := func(a, b Key) int {
		return cmp.Or(strings.Compare(a.Language, b.Language), strings.Compare(a.Name, b.Name))
	}
	for _, key := range slices.SortedFunc(maps.Keys(packages), compare) {
		g.Packages = append(g.Packages, *packages[key])
	}
	for u, n := range uses {
		g.Uses = append(g.Uses, Use{u.path, u.to, n})
	}
	slices.SortFunc(g.Uses, func(a, b Use) int { return cmp.Or(strings.Compare(a.Path, b.Path), compare(a.Package, b.Package)) })
	for _, d := range dependencies {
		g.Dependencies = append(g.Dependencies, *d)
	}
	slices.SortFunc(g.Dependencies, func(a, b Dependency) int { return cmp.Or(compare(a.From, b.From), compare(a.To, b.To)) })
	return g
}

// namer assigns files to internal packages.
type namer struct {
	pythonPackages map[string]bool    // directories with __init__.py
	goModules      map[string]string  // directory -> module path
	csProjects     map[string]string  // directory -> root namespace
	jsPackages     map[string]*string // directory -> name, only with workspaces
}

func newNamer(paths []string, files []lang.FileFacts, manifests []manifest.Manifest, read func(string) ([]byte, error)) *namer {
	n := &namer{map[string]bool{}, map[string]string{}, map[string]string{}, map[string]*string{}}
	for _, f := range files {
		if base := path.Base(f.Path); base == "__init__.py" || base == "__init__.pyi" {
			n.pythonPackages[path.Dir(f.Path)] = true
		}
	}
	workspaces := hasWorkspaces(paths, read)
	owner := map[string]string{} // npm name -> directory, the first and shortest one
	for _, m := range manifests {
		dir := path.Dir(m.Path)
		switch {
		case m.Project == "":
		case m.Ecosystem == manifest.Go:
			n.goModules[dir] = m.Project
		case path.Ext(m.Path) == ".csproj" && n.csProjects[dir] == "":
			n.csProjects[dir] = m.Project
		case m.Ecosystem == manifest.NPM && workspaces:
			if other, ok := owner[m.Project]; !ok || len(dir) < len(other) {
				owner[m.Project] = dir
			}
		}
	}
	for name, dir := range owner {
		if dir != "." { // the root only holds the workspaces together
			n.jsPackages[dir] = &name
		}
	}
	return n
}

// hasWorkspaces reports whether the repo is a JavaScript monorepo.
func hasWorkspaces(paths []string, read func(string) ([]byte, error)) bool {
	for _, p := range paths {
		switch path.Base(p) {
		case "pnpm-workspace.yaml", "lerna.json":
			return true
		case "package.json":
			var f struct{ Workspaces json.RawMessage }
			if data, err := read(p); err == nil && json.Unmarshal(data, &f) == nil && len(f.Workspaces) > 0 {
				return true
			}
		}
	}
	return false
}

func (n *namer) nameAll(files []lang.FileFacts) map[string]Key {
	names := map[string]Key{}
	dirs := map[Key][]string{} // of Go and Python packages
	for i := range files {
		f := &files[i]
		key := Key{lang.Ecosystem(f.Language), n.name(f)}
		names[f.Path] = key
		if dir := path.Dir(f.Path); (key.Language == "go" || key.Language == "python") && !slices.Contains(dirs[key], dir) {
			dirs[key] = append(dirs[key], dir)
		}
	}
	for p, key := range names {
		if len(dirs[key]) > 1 {
			names[p] = Key{key.Language, path.Dir(p)}
		}
	}
	return names
}

func (n *namer) name(f *lang.FileFacts) string {
	dir := path.Dir(f.Path)
	switch lang.Ecosystem(f.Language) {
	case "go":
		for d := dir; ; d = path.Dir(d) {
			if module := n.goModules[d]; module != "" {
				return path.Join(module, below(d, dir))
			}
			if d == "." {
				return dir
			}
		}
	case "python":
		base := dir
		for base != "." && n.pythonPackages[base] {
			base = path.Dir(base)
		}
		if base != dir {
			return strings.ReplaceAll(below(base, dir), "/", ".")
		}
	case "php":
		if f.Package != "" {
			return f.Package
		}
	case "csharp":
		if f.Package != "" {
			return f.Package
		}
		for d := dir; ; d = path.Dir(d) {
			if project := n.csProjects[d]; project != "" {
				return project
			}
			if d == "." {
				break
			}
		}
	case "javascript":
		for d := dir; d != "."; d = path.Dir(d) {
			if name := n.jsPackages[d]; name != nil {
				return path.Join(*name, below(d, dir))
			}
		}
	}
	return dir
}

// below returns the path of dir relative to its parent base.
func below(base, dir string) string {
	if base == "." {
		return dir
	}
	return strings.TrimPrefix(strings.TrimPrefix(dir, base), "/")
}
