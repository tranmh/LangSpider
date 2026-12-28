// Package resolve turns raw imports into the files or external packages they
// refer to, and call sites into the functions they call.
package resolve

import (
	"cmp"
	"iter"
	"path"
	"slices"
	"strings"

	"langspider/internal/lang"
	"langspider/internal/manifest"
)

// Repo is the input of the resolution pass.
type Repo struct {
	// Paths lists all files in the repo, including manifests, configs and assets.
	Paths []string
	// Files are the facts of the parsed files. Only these can be import targets.
	Files []lang.FileFacts
	// Manifests give external packages the names they are declared under.
	Manifests []manifest.Manifest
	// Read returns the content of a file in Paths.
	Read func(path string) ([]byte, error)
}

// Target is what an import refers to. At most one of Files, External, Asset and
// Namespace is set; the zero Target means the import could not be resolved.
type Target struct {
	Files    []string // repo files; shared between targets, do not modify
	External string   // name of a package outside the repo
	Builtin  bool     // External is part of the language's standard library or runtime
	Asset    string   // repo file that is not parsed, e.g. a stylesheet or JSON file
	// Namespace is a C# or PHP namespace in the repo. Opening it depends on no
	// file; using the types in it does, see lang.FileFacts.References.
	Namespace string
	// Ambiguous means that several files fit and Files holds the nearest one.
	Ambiguous bool
}

func (t Target) Resolved() bool {
	return len(t.Files) > 0 || t.External != "" || t.Asset != "" || t.Namespace != ""
}

// Resolver resolves the imports of one language, or of several that can import
// each other.
type Resolver interface {
	Resolve(from *lang.FileFacts, imp lang.Import) Target
}

// referenceResolver is implemented by resolvers of languages with
// FileFacts.References. The results have the kind lang.ImportReference; names
// that mean nothing known, such as types of the runtime, are left out.
type referenceResolver interface {
	ResolveReferences(from *lang.FileFacts) []ResolvedImport
}

// ResolvedImport is one import with its target.
type ResolvedImport struct {
	From     string // path of the importing file
	Language string // its language
	Import   lang.Import
	Target   Target
}

// FileEdge is the file dependency Source -> Target. Several imports between
// the same two files make one edge.
type FileEdge struct {
	Source, Target string
	// Raw, Line and Kind describe the first import in the file.
	Raw      string
	Line     int
	Kind     lang.ImportKind
	Count    int
	TypeOnly bool // all imports are type-only
	// Ambiguous means that the target is a guess for all imports.
	Ambiguous bool
}

// Imports resolves every import of every file, in file and source order.
func Imports(r Repo) []ResolvedImport {
	return newResolvers(r).imports()
}

// All resolves the imports and then the calls, which need them.
func All(r Repo) ([]ResolvedImport, CallGraph) {
	resolvers := newResolvers(r)
	imports := resolvers.imports()
	return imports, resolvers.calls(imports)
}

type resolvers struct {
	idx    *index
	golang *goResolver
	js     *jsResolver
	python *pythonResolver
	php    *phpResolver
	c      *cResolver
	csharp *csharpResolver
}

func newResolvers(r Repo) *resolvers {
	idx := newIndex(r)
	return &resolvers{
		idx: idx, golang: newGoResolver(idx), js: newJSResolver(idx), python: newPythonResolver(idx),
		php: newPHPResolver(idx), c: newCResolver(idx), csharp: newCSharpResolver(idx),
	}
}

func (r *resolvers) imports() []ResolvedImport {
	byLanguage := map[string]Resolver{
		"go": r.golang, "javascript": r.js, "typescript": r.js, "python": r.python, "php": r.php,
		"c": r.c, "cpp": r.c, "csharp": r.csharp,
	}
	var out []ResolvedImport
	for i := range r.idx.Files {
		f := &r.idx.Files[i]
		resolver := byLanguage[f.Language]
		if resolver == nil {
			continue
		}
		for _, imp := range f.Imports {
			out = append(out, ResolvedImport{From: f.Path, Language: f.Language, Import: imp, Target: resolver.Resolve(f, imp)})
		}
		if r, ok := resolver.(referenceResolver); ok {
			out = append(out, r.ResolveReferences(f)...)
		}
	}
	return out
}

// FileEdges folds resolved imports into file dependencies.
func FileEdges(imports []ResolvedImport) []FileEdge {
	type pair struct{ source, target string }
	seen := map[pair]int{}
	var edges []FileEdge
	for _, r := range imports {
		for _, target := range r.Target.Files {
			if target == r.From && namesTypes(r) {
				continue // a file that uses its own types does not import itself
			}
			key := pair{r.From, target}
			i, ok := seen[key]
			if !ok {
				seen[key] = len(edges)
				edges = append(edges, FileEdge{
					Source: r.From, Target: target,
					Raw: r.Import.Raw, Line: r.Import.Line, Kind: r.Import.Kind,
					Count: 1, TypeOnly: r.Import.TypeOnly, Ambiguous: r.Target.Ambiguous,
				})
				continue
			}
			e := &edges[i]
			e.Count++
			e.TypeOnly = e.TypeOnly && r.Import.TypeOnly
			e.Ambiguous = e.Ambiguous && r.Target.Ambiguous
			if r.Import.Line < e.Line {
				e.Raw, e.Line, e.Kind = r.Import.Raw, r.Import.Line, r.Import.Kind
			}
		}
	}
	return edges
}

// namesTypes reports whether an import refers to a type and not to a file.
func namesTypes(r ResolvedImport) bool {
	return r.Language == "csharp" || r.Language == "php" && r.Import.Kind != lang.ImportInclude
}

// index answers path questions shared by the resolvers.
type index struct {
	Repo
	paths map[string]bool // all files
	files map[string]bool // parsed files
	dirs  map[string]bool // all directories, with "."
}

func newIndex(r Repo) *index {
	idx := &index{Repo: r, paths: map[string]bool{}, files: map[string]bool{}, dirs: map[string]bool{}}
	for _, p := range r.Paths {
		idx.paths[p] = true
		for d := range ancestors(path.Dir(p)) {
			if idx.dirs[d] {
				break
			}
			idx.dirs[d] = true
		}
	}
	for _, f := range r.Files {
		idx.files[f.Path] = true
	}
	return idx
}

// ancestors iterates over dir and its parents, ending with ".", or "/" for a
// rooted path.
func ancestors(dir string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for yield(dir) {
			parent := path.Dir(dir)
			if parent == dir {
				return
			}
			dir = parent
		}
	}
}

// depth counts the directories above p.
func depth(p string) int {
	n := 0
	for d := path.Dir(p); d != "."; d = path.Dir(d) {
		n++
	}
	return n
}

// distance counts the steps from directory a to directory b.
func distance(a, b string) int {
	if a == b {
		return 0
	}
	as, bs := splitDir(a), splitDir(b)
	common := 0
	for common < len(as) && common < len(bs) && as[common] == bs[common] {
		common++
	}
	return len(as) + len(bs) - 2*common
}

func splitDir(dir string) []string {
	if dir == "." || dir == "" {
		return nil
	}
	return strings.Split(dir, "/")
}

// nearest returns the file closest to dir; of equally close ones the shortest,
// then the first by name.
func nearest(files []string, dir string) string {
	return slices.MinFunc(files, func(a, b string) int {
		return cmp.Or(
			cmp.Compare(distance(path.Dir(a), dir), distance(path.Dir(b), dir)),
			cmp.Compare(len(a), len(b)),
			strings.Compare(a, b))
	})
}

// nearestTarget is the target for an import that all the given files fit.
func nearestTarget(files []string, dir string) Target {
	switch len(files) {
	case 0:
		return Target{}
	case 1:
		return Target{Files: files}
	}
	return Target{Files: []string{nearest(files, dir)}, Ambiguous: true}
}

// words makes a set of whitespace-separated names.
func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}
