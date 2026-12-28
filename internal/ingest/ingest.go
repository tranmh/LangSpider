// Package ingest runs the pipeline from a repo source to its graph in Neo4j.
package ingest

import (
	"context"
	"fmt"
	"slices"
	"time"

	"langspider/internal/extract"
	"langspider/internal/graph"
	"langspider/internal/lang"
	"langspider/internal/manifest"
	"langspider/internal/packages"
	"langspider/internal/repo"
	"langspider/internal/resolve"
)

// Store persists graphs. *graph.Client implements it.
type Store interface {
	ReplaceRepo(ctx context.Context, s graph.Snapshot, progress func(done, total int)) error
	DeleteRepo(ctx context.Context, id string) (bool, error)
}

type Phase string

const (
	PhaseClone   Phase = "clone" // also opening a local directory
	PhaseList    Phase = "list"
	PhaseParse   Phase = "parse"
	PhaseResolve Phase = "resolve"
	PhaseWrite   Phase = "write"
	PhaseDone    Phase = "done"
	PhaseError   Phase = "error"
)

// Event is the state of an ingest. Done and Total count files while parsing
// and rows while writing, and are zero in the other phases.
type Event struct {
	Phase   Phase    `json:"phase"`
	Done    int      `json:"done"`
	Total   int      `json:"total"`
	Error   string   `json:"error,omitempty"`   // with PhaseError
	Summary *Summary `json:"summary,omitempty"` // with PhaseDone
}

// Terminal reports whether no more events follow.
func (e Event) Terminal() bool { return e.Phase == PhaseDone || e.Phase == PhaseError }

type Summary struct {
	Files       map[string]int `json:"files"` // by language
	ImportEdges int            `json:"importEdges"`

	// Imports counts import statements; it is the sum of the four below.
	// Internal ones include usings of a namespace that the repo declares.
	Imports         int `json:"imports"`
	InternalImports int `json:"internalImports"`
	AssetImports    int `json:"assetImports"` // of repo files that are not source code
	ExternalImports int `json:"externalImports"`
	Unresolved      int `json:"unresolved"`

	// References counts the types that C# and PHP files use by name, apart from
	// the imports, and that were found.
	References int `json:"references"`

	Packages         int `json:"packages"`         // of the repo itself
	ExternalPackages int `json:"externalPackages"` // imported or declared, without builtin ones
	PackageEdges     int `json:"packageEdges"`

	Functions int `json:"functions"`
	Types     int `json:"types"`
	// CallSites counts calls in the source, CallEdges those between two functions.
	CallSites graph.CallCounts     `json:"callSites"`
	CallEdges graph.CallEdgeCounts `json:"callEdges"`

	Manifests   int   `json:"manifests"`
	ParseErrors int   `json:"parseErrors"` // source files and manifests
	DurationMS  int64 `json:"durationMs"`

	// The first few problems, located by path.
	ParseErrorSamples []string `json:"parseErrorSamples,omitempty"`
	UnresolvedSamples []string `json:"unresolvedSamples,omitempty"`
}

const maxSamples = 10

// Run ingests a source, replacing its previous graph. report is called with
// every state up to but not including the terminal one, from this goroutine.
func Run(ctx context.Context, store Store, dataDir string, src repo.Source, report func(Event)) (*Summary, error) {
	start := time.Now()
	report(Event{Phase: PhaseClone})
	checkout, err := repo.Open(ctx, src, dataDir)
	if err != nil {
		return nil, err
	}
	defer checkout.Close()

	report(Event{Phase: PhaseList})
	paths, err := checkout.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	var sources []string
	for _, p := range paths {
		if lang.ForPath(p) != nil {
			sources = append(sources, p)
		}
	}

	report(Event{Phase: PhaseParse, Total: len(sources)})
	files, err := extract.Files(ctx, sources, checkout.ReadFile, func(done, total int) {
		report(Event{Phase: PhaseParse, Done: done, Total: total})
	})
	if err != nil {
		return nil, err
	}

	report(Event{Phase: PhaseResolve})
	manifests := manifest.Parse(paths, checkout.ReadFile)
	imports, calls := resolve.All(resolve.Repo{Paths: paths, Files: files, Manifests: manifests, Read: checkout.ReadFile})
	edges := resolve.FileEdges(imports)
	pkgs := packages.Build(paths, files, imports, manifests, checkout.ReadFile)

	snapshot := newSnapshot(files, edges, pkgs, calls)
	snapshot.Repo = graph.Repo{ID: src.ID, Name: src.Name, URL: src.Location, Commit: checkout.Commit}
	report(Event{Phase: PhaseWrite, Total: snapshot.Rows()})
	if err := store.ReplaceRepo(ctx, snapshot, func(done, total int) {
		report(Event{Phase: PhaseWrite, Done: done, Total: total})
	}); err != nil {
		return nil, err
	}

	summary := summarize(files, imports)
	summary.addCalls(calls)
	summary.ImportEdges = len(edges)
	summary.Manifests = len(manifests)
	summary.PackageEdges = len(pkgs.Dependencies)
	for _, p := range pkgs.Packages {
		if !p.External {
			summary.Packages++
		} else if !p.Builtin {
			summary.ExternalPackages++
		}
	}
	for _, m := range manifests {
		if m.Err != "" {
			summary.addParseError(m.Path, m.Err)
		}
	}
	summary.DurationMS = time.Since(start).Milliseconds()
	return summary, nil
}

func newSnapshot(files []lang.FileFacts, edges []resolve.FileEdge, pkgs packages.Graph, calls resolve.CallGraph) graph.Snapshot {
	key := func(k packages.Key) graph.PackageKey { return graph.PackageKey(k) }
	var s graph.Snapshot
	counts := make(map[string]resolve.CallCounts, len(calls.Stats))
	for _, c := range calls.Stats {
		counts[c.Path] = c.CallCounts
	}
	for _, f := range files {
		s.Files = append(s.Files, graph.File{Path: f.Path, Language: f.Language, LOC: f.LOC, Package: key(pkgs.OfFile[f.Path]),
			Calls: graph.CallCounts(counts[f.Path])})
	}
	for _, e := range edges {
		s.Imports = append(s.Imports, graph.FileImport{
			Source: e.Source, Target: e.Target, Raw: e.Raw, Line: e.Line,
			Kind: string(e.Kind), Count: e.Count, TypeOnly: e.TypeOnly, Ambiguous: e.Ambiguous,
		})
	}
	for _, p := range pkgs.Packages {
		s.Packages = append(s.Packages, graph.Package{
			PackageKey: key(p.Key), External: p.External, Builtin: p.Builtin, Version: p.Version, Files: p.Files, LOC: p.LOC,
		})
	}
	for _, u := range pkgs.Uses {
		s.Uses = append(s.Uses, graph.PackageUse{Path: u.Path, Package: key(u.Package), Count: u.Count})
	}
	for _, d := range pkgs.Dependencies {
		s.Dependencies = append(s.Dependencies, graph.PackageDependency{From: key(d.From), To: key(d.To), Weight: d.Weight, Files: d.Files})
	}
	for _, d := range pkgs.Declarations {
		s.Declarations = append(s.Declarations, graph.PackageDeclaration{
			Package: key(d.Package), Version: d.Version, Scope: d.Scope, Manifest: d.Manifest,
		})
	}
	symbol := func(id string, f *lang.FileFacts, d *lang.Definition) graph.Symbol {
		return graph.Symbol{ID: id, Name: d.Name, QualifiedName: resolve.FullName(f, d), Kind: string(d.Kind), File: f.Path,
			Package: pkgs.OfFile[f.Path].Name, Language: f.Language, StartLine: d.StartLine, EndLine: d.EndLine}
	}
	for _, t := range calls.Types {
		s.Types = append(s.Types, graph.Type{Symbol: symbol(t.ID, t.File, t.Definition)})
	}
	for _, f := range calls.Functions {
		s.Functions = append(s.Functions, graph.Function{Symbol: symbol(f.ID, f.File, f.Definition), Type: f.Type, LOC: f.LOC, ExternalCalls: f.External})
	}
	for _, i := range calls.Inherits {
		s.Inheritances = append(s.Inheritances, graph.Inheritance(i))
	}
	for _, e := range calls.Edges {
		s.Calls = append(s.Calls, graph.Call{Caller: e.Caller, Callee: e.Callee, Count: e.Count, Line: e.Line,
			Confidence: string(e.Confidence), Candidates: e.Candidates})
	}
	return s
}

func (s *Summary) addCalls(calls resolve.CallGraph) {
	s.Functions, s.Types = len(calls.Functions), len(calls.Types)
	var sites resolve.CallCounts
	for _, c := range calls.Stats {
		sites.Add(c.CallCounts)
	}
	s.CallSites = graph.CallCounts(sites)
	for _, e := range calls.Edges {
		switch e.Confidence {
		case resolve.Exact:
			s.CallEdges.Exact++
		case resolve.ViaImport:
			s.CallEdges.Import++
		case resolve.ByName:
			s.CallEdges.Name++
		}
	}
}

func (s *Summary) addParseError(path, err string) {
	s.ParseErrors++
	if len(s.ParseErrorSamples) < maxSamples {
		s.ParseErrorSamples = append(s.ParseErrorSamples, path+": "+err)
	}
}

func summarize(files []lang.FileFacts, imports []resolve.ResolvedImport) *Summary {
	s := &Summary{Files: map[string]int{}}
	for _, f := range files {
		s.Files[f.Language]++
		if f.Err != "" {
			s.addParseError(f.Path, f.Err)
		}
	}
	for _, r := range imports {
		if r.Import.Kind == lang.ImportReference {
			s.References++
			continue
		}
		s.Imports++
		switch t := r.Target; {
		case len(t.Files) > 0 || t.Namespace != "":
			s.InternalImports++
		case t.External != "":
			s.ExternalImports++
		case t.Asset != "":
			s.AssetImports++
		default:
			s.Unresolved++
			sample := fmt.Sprintf("%s:%d: %s", r.From, r.Import.Line, r.Import.Raw)
			if len(s.UnresolvedSamples) < maxSamples && !slices.Contains(s.UnresolvedSamples, sample) {
				s.UnresolvedSamples = append(s.UnresolvedSamples, sample)
			}
		}
	}
	return s
}
