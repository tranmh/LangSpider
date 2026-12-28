package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"langspider/internal/graph"
	"langspider/internal/ingest"
)

// GraphReader answers queries on ingested repos. *graph.Client implements it.
type GraphReader interface {
	ListRepos(ctx context.Context) ([]graph.Repo, error)
	FileGraph(ctx context.Context, repo string, filter graph.FileFilter) (*graph.Graph, error)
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
		limit := defaultNodeLimit
		if s := q.Get("limit"); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 {
				writeError(w, http.StatusBadRequest, "limit must be a positive integer")
				return
			}
			limit = min(n, maxNodeLimit)
		}
		g, err := db.FileGraph(r.Context(), r.PathValue("id"), graph.FileFilter{
			Language: q.Get("lang"), PathPrefix: q.Get("pathPrefix"), Limit: limit,
		})
		switch {
		case errors.Is(err, graph.ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		case err != nil:
			serverError(w, r, err)
		default:
			writeJSON(w, http.StatusOK, g)
		}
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
