// Package api serves the HTTP API and the embedded web UI.
package api

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"

	"langspider/internal/graph"
)

// dist holds the built frontend. Only .gitkeep is committed, so the Go build
// works before the frontend has been built; "all:" is needed to embed dotfiles.
//
//go:embed all:dist
var dist embed.FS

// Pinger reports database connectivity.
type Pinger interface {
	Ping(ctx context.Context) error
}

// DB is what the API needs from the database.
type DB interface {
	Pinger
	GraphReader
	QueryRunner
}

// Options configure the handler.
type Options struct {
	Addr string // that the server listens on
	// AllowedHosts are names in addition to those that follow from Addr under
	// which the server may be addressed.
	AllowedHosts []string
	QueryLimits  graph.QueryLimits // of the Cypher console
	Asker        Asker             // answers questions in plain language
}

// NewHandler returns the handler for the API and the UI.
func NewHandler(db DB, ing Ingester, options Options) http.Handler {
	ui, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // the path is a compile-time constant
	}
	return checkHost(options, newHandler(db, ing, options.Asker, ui, options.QueryLimits))
}

func newHandler(db DB, ing Ingester, asker Asker, ui fs.FS, limits graph.QueryLimits) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", handleHealth(db))
	mux.HandleFunc("GET /api/repos", handleListRepos(db))
	mux.HandleFunc("POST /api/repos", handleAddRepo(ing))
	mux.HandleFunc("DELETE /api/repos/{id}", handleDeleteRepo(ing))
	mux.HandleFunc("GET /api/repos/{id}/events", handleEvents(ing))
	mux.HandleFunc("GET /api/repos/{id}/graph", handleGraph(db))
	mux.HandleFunc("GET /api/repos/{id}/neighbors", handleNeighbors(db))
	mux.HandleFunc("GET /api/repos/{id}/details", handleDetails(db))
	mux.HandleFunc("GET /api/repos/{id}/search", handleSearch(db))
	mux.HandleFunc("GET /api/repos/{id}/stats", handleStats(db))
	mux.HandleFunc("GET /api/queries", handleCatalogue)
	mux.HandleFunc("POST /api/queries/{id}", handleQuestion(db))
	mux.HandleFunc("POST /api/cypher", handleCypher(db, limits))
	mux.HandleFunc("GET /api/cypher/schema", handleSchema(db))
	mux.HandleFunc("GET /api/ask/providers", handleProviders(asker))
	mux.HandleFunc("POST /api/ask", handleAsk(asker))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	mux.HandleFunc("/", handleUI(ui))
	// There is no login, so keep other websites from starting ingests of local
	// paths through the user's browser.
	return http.NewCrossOriginProtection().Handler(mux)
}

type neo4jHealth struct {
	Connected bool   `json:"connected"`
	Error     string `json:"error,omitempty"`
}

type health struct {
	Status string      `json:"status"` // "ok" or "degraded"
	Neo4j  neo4jHealth `json:"neo4j"`
}

// handleHealth always answers 200: the server itself is up, and the body says
// whether Neo4j is.
func handleHealth(db Pinger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		h := health{Status: "ok", Neo4j: neo4jHealth{Connected: true}}
		if err := db.Ping(ctx); err != nil {
			h = health{Status: "degraded", Neo4j: neo4jHealth{Error: err.Error()}}
		}
		writeJSON(w, http.StatusOK, h)
	}
}

// handleUI serves static files and falls back to index.html for client-side
// routes. Missing build assets are a 404 rather than HTML.
func handleUI(ui fs.FS) http.HandlerFunc {
	files := http.FileServerFS(ui)
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if info, err := fs.Stat(ui, name); err == nil && !info.IsDir() {
			if strings.HasPrefix(name, "assets/") { // their names have a hash of the content
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			files.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
		index, err := fs.ReadFile(ui, "index.html")
		if err != nil {
			http.Error(w, "frontend not built; run `make build`", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write response: %v", err)
	}
}
