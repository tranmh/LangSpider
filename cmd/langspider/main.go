// Command langspider extracts code dependency graphs from git repos into Neo4j
// and serves a web UI to explore them.
package main

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"langspider/internal/api"
	"langspider/internal/ask"
	"langspider/internal/graph"
	"langspider/internal/ingest"
)

const usage = `usage:
  langspider serve              run the HTTP API and web UI
  langspider ingest <url|path>  analyse a git repo and store its graphs

environment:
  NEO4J_URI, NEO4J_USER, NEO4J_PASSWORD
  LANGSPIDER_ADDR           address to listen on (127.0.0.1:8080)
  LANGSPIDER_ALLOWED_HOSTS  host names under which browsers may reach the server,
                            separated by commas; needed if it listens elsewhere
  LANGSPIDER_QUERY_TIMEOUT  longest time for a query of the Cypher console (10s)
  LANGSPIDER_ASK_PROVIDER   who answers questions in plain language by default:
                            claude-cli (default), which runs the installed claude
                            command, or anthropic-api
  LANGSPIDER_ASK_MODEL      model for both; by default the one of the claude
                            command, or claude-sonnet-5-6 with the API
  LANGSPIDER_ASK_TIMEOUT    longest time for an answer of the model (120s)
  ANTHROPIC_API_KEY         key for anthropic-api
  LANGSPIDER_DATA           directory for clones of remote repos
`

type config struct {
	neo4jURI, neo4jUser, neo4jPassword string
	addr                               string
	dataDir                            string // holds clones of remote repos
	allowedHosts                       []string
	queryTimeout                       time.Duration // of the Cypher console
	askProvider, askModel              string
	askTimeout                         time.Duration
	anthropicKey                       string
}

func loadConfig() (config, error) {
	dataDir := os.Getenv("LANGSPIDER_DATA")
	if dataDir == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return config{}, fmt.Errorf("%w; set LANGSPIDER_DATA", err)
		}
		dataDir = filepath.Join(cache, "langspider")
	}
	timeout, err := time.ParseDuration(cmp.Or(os.Getenv("LANGSPIDER_QUERY_TIMEOUT"), graph.DefaultQueryLimits.Timeout.String()))
	if err != nil || timeout < time.Second {
		return config{}, fmt.Errorf("LANGSPIDER_QUERY_TIMEOUT must be a duration of at least a second, like 30s")
	}
	askTimeout, err := time.ParseDuration(cmp.Or(os.Getenv("LANGSPIDER_ASK_TIMEOUT"), "120s"))
	if err != nil || askTimeout < time.Second {
		return config{}, fmt.Errorf("LANGSPIDER_ASK_TIMEOUT must be a duration of at least a second, like 120s")
	}
	return config{
		neo4jURI:      cmp.Or(os.Getenv("NEO4J_URI"), "bolt://localhost:7687"),
		neo4jUser:     cmp.Or(os.Getenv("NEO4J_USER"), "neo4j"),
		neo4jPassword: cmp.Or(os.Getenv("NEO4J_PASSWORD"), "langspider-dev"),
		addr:          cmp.Or(os.Getenv("LANGSPIDER_ADDR"), "127.0.0.1:8080"),
		dataDir:       dataDir,
		allowedHosts:  strings.FieldsFunc(os.Getenv("LANGSPIDER_ALLOWED_HOSTS"), func(r rune) bool { return r == ',' || r == ' ' }),
		queryTimeout:  timeout,
		askProvider:   cmp.Or(os.Getenv("LANGSPIDER_ASK_PROVIDER"), "claude-cli"),
		askModel:      os.Getenv("LANGSPIDER_ASK_MODEL"),
		askTimeout:    askTimeout,
		anthropicKey:  os.Getenv("ANTHROPIC_API_KEY"),
	}, nil
}

func main() {
	args := os.Args[1:]
	var run func(config) error
	switch {
	case len(args) == 1 && args[0] == "serve":
		run = serve
	case len(args) == 2 && args[0] == "ingest":
		run = func(cfg config) error { return runIngest(cfg, args[1]) }
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cfg, err := loadConfig()
	if err == nil {
		err = run(cfg)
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

	ingests := ingest.NewManager(ctx, db, cfg.dataDir)
	defer ingests.Wait() // before db is closed
	defer stop()

	limits := graph.DefaultQueryLimits
	limits.Timeout = cfg.queryTimeout
	asker, err := ask.NewService(db, limits, cfg.askProvider,
		ask.NewClaudeCLI(cfg.askModel, cfg.askTimeout), ask.NewAnthropicAPI(cfg.anthropicKey, cfg.askModel, cfg.askTimeout))
	if err != nil {
		return fmt.Errorf("LANGSPIDER_ASK_PROVIDER: %w", err)
	}
	srv := &http.Server{
		Addr:              cfg.addr,
		Handler:           api.NewHandler(db, ingests, api.Options{Addr: cfg.addr, AllowedHosts: cfg.allowedHosts, QueryLimits: limits, Asker: asker}),
		ReadHeaderTimeout: 10 * time.Second,
		// Ends event streams on shutdown, which would otherwise wait for them.
		BaseContext: func(net.Listener) context.Context { return ctx },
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
