package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"langspider/internal/graph"
	"langspider/internal/ingest"
)

// GraphReader answers queries on ingested repos. *graph.Client implements it.
type GraphReader interface {
	ListRepos(ctx context.Context) ([]graph.Repo, error)
	FileGraph(ctx context.Context, repo string, filter graph.FileFilter) (*graph.Graph, error)
	Neighbors(ctx context.Context, repo string, n graph.Neighborhood) (*graph.Graph, error)
	RepoStats(ctx context.Context, repo string) (*graph.Stats, error)
}

// Ingester manages ingests. *ingest.Manager implements it.
type Ingester interface {
	Start(source string) (id string, err error)
	State(id string) (e ingest.Event, changed <-chan struct{}, ok bool)
	Delete(ctx context.Context, id string) (found bool, err error)
}

const (
	defaultNodeLimit = 2000
	maxNodeLimit     = 10000
	maxNeighborDepth = 3
	sseInterval      = 100 * time.Millisecond // minimum time between progress events
	sseKeepAlive     = 15 * time.Second
)

func handleListRepos(db GraphReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		repos, err := db.ListRepos(r.Context())
		if err != nil {
			serverError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, repos)
	}
}

func handleAddRepo(ing Ingester) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Source string `json:"source"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, `expected a JSON body {"source": "<url|path>"}`)
			return
		}
		id, err := ing.Start(body.Source)
		switch {
		case errors.Is(err, ingest.ErrBusy):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "id": id})
		case err != nil:
			writeError(w, http.StatusBadRequest, err.Error())
		default:
			writeJSON(w, http.StatusAccepted, map[string]string{"id": id})
		}
	}
}

func handleDeleteRepo(ing Ingester) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Finish the delete even if the client goes away.
		found, err := ing.Delete(context.WithoutCancel(r.Context()), r.PathValue("id"))
		switch {
		case errors.Is(err, ingest.ErrBusy):
			writeError(w, http.StatusConflict, err.Error())
		case err != nil:
			serverError(w, r, err)
		case !found:
			writeError(w, http.StatusNotFound, graph.ErrNotFound.Error())
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

// handleEvents streams the state of an ingest as unnamed server-sent events
// holding an ingest.Event. The current state is sent at once; states that
// follow each other quickly may be skipped, but never the terminal one, after
// which the stream ends. Clients must then close their EventSource, as it
// would reconnect.
func handleEvents(ing Ingester) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, _, ok := ing.State(id); !ok {
			writeError(w, http.StatusNotFound, "no ingest for this repo since the server started")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		rc := http.NewResponseController(w)
		for {
			state, changed, ok := ing.State(id)
			if !ok { // deleted meanwhile
				return
			}
			data, err := json.Marshal(state)
			if err != nil {
				log.Printf("encode event: %v", err)
				return
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
				return
			}
			if err := rc.Flush(); err != nil || state.Terminal() {
				return
			}
			if !waitForChange(r.Context(), w, rc, changed) {
				return
			}
		}
	}
}

// waitForChange returns false if the client is gone.
func waitForChange(ctx context.Context, w http.ResponseWriter, rc *http.ResponseController, changed <-chan struct{}) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(sseInterval):
	}
	for {
		select {
		case <-ctx.Done():
			return false
		case <-changed:
			return true
		case <-time.After(sseKeepAlive):
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return false
			}
			if err := rc.Flush(); err != nil {
				return false
			}
		}
	}
}

func handleGraph(db GraphReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if view := q.Get("view"); view != "" && view != "files" {
			writeError(w, http.StatusBadRequest, "unknown view: only files is supported")
			return
		}
		limit, ok := parseLimit(w, q.Get("limit"))
		if !ok {
			return
		}
		var languages []string
		if s := q.Get("lang"); s != "" {
			languages = strings.Split(s, ",")
		}
		g, err := db.FileGraph(r.Context(), r.PathValue("id"), graph.FileFilter{
			Languages: languages, PathPrefix: q.Get("pathPrefix"), Limit: limit,
		})
		writeResult(w, r, g, err)
	}
}

func handleNeighbors(db GraphReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		path, ok := graph.FilePath(q.Get("node"))
		if !ok {
			writeError(w, http.StatusBadRequest, "node must be the id of a file: file:<path>")
			return
		}
		depth := 1
		if s := q.Get("depth"); s != "" {
			var err error
			if depth, err = strconv.Atoi(s); err != nil || depth < 1 || depth > maxNeighborDepth {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("depth must be between 1 and %d", maxNeighborDepth))
				return
			}
		}
		direction := graph.Direction(cmp.Or(q.Get("direction"), string(graph.Both)))
		if direction != graph.In && direction != graph.Out && direction != graph.Both {
			writeError(w, http.StatusBadRequest, "direction must be in, out or both")
			return
		}
		limit, ok := parseLimit(w, q.Get("limit"))
		if !ok {
			return
		}
		g, err := db.Neighbors(r.Context(), r.PathValue("id"), graph.Neighborhood{
			Path: path, Depth: depth, Direction: direction, Limit: limit,
		})
		writeResult(w, r, g, err)
	}
}

func handleStats(db GraphReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, err := db.RepoStats(r.Context(), r.PathValue("id"))
		writeResult(w, r, s, err)
	}
}

// parseLimit answers the request itself and returns false if s is invalid.
func parseLimit(w http.ResponseWriter, s string) (limit int, ok bool) {
	if s == "" {
		return defaultNodeLimit, true
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		writeError(w, http.StatusBadRequest, "limit must be a positive integer")
		return 0, false
	}
	return min(n, maxNodeLimit), true
}

// writeResult answers with the outcome of a query.
func writeResult(w http.ResponseWriter, r *http.Request, v any, err error) {
	switch {
	case errors.Is(err, graph.ErrNotFound), errors.Is(err, graph.ErrNodeNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case err != nil:
		serverError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, v)
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func serverError(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return // the client is gone
	}
	log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	writeError(w, http.StatusInternalServerError, err.Error())
}
