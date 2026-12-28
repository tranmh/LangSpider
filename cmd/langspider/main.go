// Command langspider extracts code dependency graphs from git repos into Neo4j
// and serves a web UI to explore them.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"langspider/internal/api"
	"langspider/internal/graph"
)

const usage = `usage:
  langspider serve              run the HTTP API and web UI
  langspider ingest <url|path>  analyse a git repo and store its graphs
`

type config struct {
	neo4jURI, neo4jUser, neo4jPassword string
	addr                               string
}

func loadConfig() config {
	return config{
		neo4jURI:      cmp.Or(os.Getenv("NEO4J_URI"), "bolt://localhost:7687"),
		neo4jUser:     cmp.Or(os.Getenv("NEO4J_USER"), "neo4j"),
		neo4jPassword: cmp.Or(os.Getenv("NEO4J_PASSWORD"), "langspider-dev"),
		addr:          cmp.Or(os.Getenv("LANGSPIDER_ADDR"), "127.0.0.1:8080"),
	}
}

func main() {
	args := os.Args[1:]
	var err error
	switch {
	case len(args) == 1 && args[0] == "serve":
		err = serve(loadConfig())
	case len(args) == 2 && args[0] == "ingest":
		err = errors.New("ingest: not implemented")
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "langspider:", err)
		os.Exit(1)
	}
}

func serve(cfg config) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := graph.New(cfg.neo4jURI, cfg.neo4jUser, cfg.neo4jPassword)
	if err != nil {
		return err
	}
	defer db.Close(context.Background())

	go ensureSchema(ctx, db)

	srv := &http.Server{
		Addr:              cfg.addr,
		Handler:           api.NewHandler(db),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Printf("listening on %s", cfg.addr)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// ensureSchema retries until it succeeds, so the server can start before Neo4j.
func ensureSchema(ctx context.Context, db *graph.Client) {
	for {
		err := db.EnsureSchema(ctx)
		if err == nil {
			log.Print("neo4j schema ready")
			return
		}
		if ctx.Err() != nil {
			return
		}
		log.Printf("%v (retrying)", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}
