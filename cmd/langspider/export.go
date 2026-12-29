package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"langspider/internal/graph"
	"langspider/internal/ingest"
	"langspider/internal/repo"
)

// exportFormat names the layout of the file that export writes, so that readers can check it.
const exportFormat = "langspider-export/1"

// exportFile is what `langspider export` writes: the snapshot that ingest would store in Neo4j, as JSON,
// together with the summary that ingest prints.
type exportFile struct {
	Format   string          `json:"format"`
	Source   repo.Source     `json:"source"`
	Summary  *ingest.Summary `json:"summary"`
	Snapshot graph.Snapshot  `json:"snapshot"`
}

// jsonStore is an ingest.Store that keeps the snapshot in memory instead of writing it to Neo4j.
type jsonStore struct{ snap *graph.Snapshot }

func (s *jsonStore) ReplaceRepo(_ context.Context, snap graph.Snapshot, progress func(done, total int)) error {
	s.snap = &snap
	progress(snap.Rows(), snap.Rows())
	return nil
}

func (s *jsonStore) DeleteRepo(context.Context, string) (bool, error) { return false, nil }

// runExport analyses a source like ingest, but writes its graphs to a JSON file and needs no database.
func runExport(cfg config, source, out string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	src, err := repo.ParseSource(source)
	if err != nil {
		return err
	}
	store := &jsonStore{}
	summary, err := ingest.Run(ctx, store, cfg.dataDir, src, progressPrinter(os.Stderr))
	if err != nil {
		return err
	}
	if store.snap == nil {
		return fmt.Errorf("the analysis wrote no graph")
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil && filepath.Dir(out) != "." {
		return err
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", " ")
	if err := enc.Encode(exportFile{Format: exportFormat, Source: src, Summary: summary, Snapshot: *store.snap}); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	printSummary(os.Stdout, src, summary)
	fmt.Fprintf(os.Stdout, "written       %s\n", out)
	return nil
}
