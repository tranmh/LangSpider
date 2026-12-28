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
	Imports         int `json:"imports"`
	InternalImports int `json:"internalImports"`
	AssetImports    int `json:"assetImports"` // of repo files that are not source code
	ExternalImports int `json:"externalImports"`
	Unresolved      int `json:"unresolved"`

	ExternalPackages int   `json:"externalPackages"` // distinct
	ParseErrors      int   `json:"parseErrors"`      // files
	DurationMS       int64 `json:"durationMs"`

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
	imports := resolve.Imports(resolve.Repo{Paths: paths, Files: files, Read: checkout.ReadFile})
	edges := resolve.FileEdges(imports)

	snapshot := graph.Snapshot{
		Repo: graph.Repo{ID: src.ID, Name: src.Name, URL: src.Location, Commit: checkout.Commit},
	}
	for _, f := range files {
		snapshot.Files = append(snapshot.Files, graph.File{Path: f.Path, Language: f.Language, LOC: f.LOC})
	}
	for _, e := range edges {
		snapshot.Imports = append(snapshot.Imports, graph.FileImport{
			Source: e.Source, Target: e.Target, Raw: e.Raw, Line: e.Line,
			Kind: string(e.Kind), Count: e.Count, TypeOnly: e.TypeOnly,
		})
	}
	report(Event{Phase: PhaseWrite, Total: len(snapshot.Files) + len(snapshot.Imports)})
	if err := store.ReplaceRepo(ctx, snapshot, func(done, total int) {
		report(Event{Phase: PhaseWrite, Done: done, Total: total})
	}); err != nil {
		return nil, err
	}

	summary := summarize(files, imports)
	summary.ImportEdges = len(edges)
	summary.DurationMS = time.Since(start).Milliseconds()
	return summary, nil
}

func summarize(files []lang.FileFacts, imports []resolve.ResolvedImport) *Summary {
	s := &Summary{Files: map[string]int{}, Imports: len(imports)}
	for _, f := range files {
		s.Files[f.Language]++
		if f.Err != "" {
			s.ParseErrors++
			if len(s.ParseErrorSamples) < maxSamples {
				s.ParseErrorSamples = append(s.ParseErrorSamples, f.Path+": "+f.Err)
			}
		}
	}
	type pkg struct{ language, name string }
	packages := map[pkg]bool{}
	for _, r := range imports {
		switch t := r.Target; {
		case len(t.Files) > 0:
			s.InternalImports++
		case t.External != "":
			s.ExternalImports++
			packages[pkg{r.Language, t.External}] = true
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
	s.ExternalPackages = len(packages)
	return s
}
