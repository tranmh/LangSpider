package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"langspider/internal/graph"
	"langspider/internal/ingest"
	"langspider/internal/repo"
)

func runIngest(cfg config, source string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	src, err := repo.ParseSource(source)
	if err != nil {
		return err
	}
	db, err := graph.New(cfg.neo4jURI, cfg.neo4jUser, cfg.neo4jPassword)
	if err != nil {
		return err
	}
	defer db.Close(context.Background())
	if err := db.EnsureSchema(ctx); err != nil {
		return err
	}
	summary, err := ingest.Run(ctx, db, cfg.dataDir, src, progressPrinter(os.Stderr))
	if err != nil {
		return err
	}
	printSummary(os.Stdout, src, summary)
	return nil
}

// progressPrinter prints each new phase, and progress within one every second.
func progressPrinter(w io.Writer) func(ingest.Event) {
	var phase ingest.Phase
	var last time.Time
	return func(e ingest.Event) {
		if e.Phase == phase && time.Since(last) < time.Second {
			return
		}
		phase, last = e.Phase, time.Now()
		if e.Total > 0 {
			fmt.Fprintf(w, "%s %d/%d\n", e.Phase, e.Done, e.Total)
		} else {
			fmt.Fprintln(w, e.Phase)
		}
	}
}

func printSummary(w io.Writer, src repo.Source, s *ingest.Summary) {
	fmt.Fprintf(w, "repo          %s (%s)\n", src.ID, src.Location)
	fmt.Fprint(w, "files        ")
	for _, language := range slices.Sorted(maps.Keys(s.Files)) {
		fmt.Fprintf(w, " %s=%d", language, s.Files[language])
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "import edges  %d\n", s.ImportEdges)
	fmt.Fprintf(w, "imports       %d: %d internal, %d external, %d assets, %d unresolved\n",
		s.Imports, s.InternalImports, s.ExternalImports, s.AssetImports, s.Unresolved)
	printSamples(w, s.UnresolvedSamples, s.Unresolved)
	if s.References > 0 {
		fmt.Fprintf(w, "type uses     %d\n", s.References)
	}
	fmt.Fprintf(w, "packages      %d internal, %d external, %d dependencies, %d manifests\n",
		s.Packages, s.ExternalPackages, s.PackageEdges, s.Manifests)
	fmt.Fprintf(w, "functions     %d, %d types\n", s.Functions, s.Types)
	c := s.CallSites
	fmt.Fprintf(w, "calls         %d: %d exact, %d by import, %d by name, %d external, %d unresolved\n",
		c.Exact+c.Import+c.Name+c.External+c.Unresolved, c.Exact, c.Import, c.Name, c.External, c.Unresolved)
	fmt.Fprintf(w, "call edges    %d exact, %d by import, %d by name\n", s.CallEdges.Exact, s.CallEdges.Import, s.CallEdges.Name)
	fmt.Fprintf(w, "parse errors  %d\n", s.ParseErrors)
	printSamples(w, s.ParseErrorSamples, s.ParseErrors)
	fmt.Fprintf(w, "duration      %.1fs\n", float64(s.DurationMS)/1000)
}

func printSamples(w io.Writer, samples []string, total int) {
	for _, s := range samples {
		fmt.Fprintf(w, "    %s\n", s)
	}
	if n := total - len(samples); n > 0 && len(samples) > 0 {
		fmt.Fprintf(w, "    and %d more\n", n)
	}
}
