// Package resolve turns raw imports into the files or external packages they
// refer to.
package resolve

import (
	"iter"
	"path"

	"langspider/internal/lang"
)

// Repo is the input of the resolution pass.
type Repo struct {
	// Paths lists all files in the repo, including manifests, configs and assets.
	Paths []string
	// Files are the facts of the parsed files. Only these can be import targets.
	Files []lang.FileFacts
	// Read returns the content of a file in Paths.
	Read func(path string) ([]byte, error)
}

// Target is what an import refers to. At most one of Files, External and Asset
// is set; the zero Target means the import could not be resolved.
type Target struct {
	Files    []string // repo files; shared between targets, do not modify
	External string   // name of a package outside the repo
	Builtin  bool     // External is part of the language's standard library or runtime
	Asset    string   // repo file that is not parsed, e.g. a stylesheet or JSON file
}

func (t Target) Resolved() bool {
	return len(t.Files) > 0 || t.External != "" || t.Asset != ""
}

// Resolver resolves the imports of one language, or of several that can import
// each other.
type Resolver interface {
	Resolve(from *lang.FileFacts, imp lang.Import) Target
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
}

// Imports resolves every import of every file, in file and source order.
func Imports(r Repo) []ResolvedImport {
	idx := newIndex(r)
	js := newJSResolver(idx)
	resolvers := map[string]Resolver{
		"go":         newGoResolver(idx),
		"javascript": js,
		"typescript": js,
	}
	var out []ResolvedImport
	for i := range r.Files {
		f := &r.Files[i]
		resolver := resolvers[f.Language]
		if resolver == nil {
			continue
		}
		for _, imp := range f.Imports {
			out = append(out, ResolvedImport{From: f.Path, Language: f.Language, Import: imp, Target: resolver.Resolve(f, imp)})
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
			key := pair{r.From, target}
			i, ok := seen[key]
			if !ok {
				seen[key] = len(edges)
				edges = append(edges, FileEdge{
					Source: r.From, Target: target,
					Raw: r.Import.Raw, Line: r.Import.Line, Kind: r.Import.Kind,
					Count: 1, TypeOnly: r.Import.TypeOnly,
				})
				continue
			}
			e := &edges[i]
			e.Count++
			e.TypeOnly = e.TypeOnly && r.Import.TypeOnly
			if r.Import.Line < e.Line {
				e.Raw, e.Line, e.Kind = r.Import.Raw, r.Import.Line, r.Import.Kind
			}
		}
	}
	return edges
}

// index answers path questions shared by the resolvers.
type index struct {
	Repo
	paths map[string]bool // all files
	files map[string]bool // parsed files
}

func newIndex(r Repo) *index {
	idx := &index{Repo: r, paths: map[string]bool{}, files: map[string]bool{}}
	for _, p := range r.Paths {
		idx.paths[p] = true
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
