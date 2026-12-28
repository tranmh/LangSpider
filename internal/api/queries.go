package api

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"langspider/internal/graph"
	"langspider/internal/questions"
)

// QueryRunner answers questions and runs queries of users. *graph.Client
// implements it.
type QueryRunner interface {
	questions.DB
	ReadSchema(ctx context.Context) (*graph.Schema, error)
}

const schemaMaxAge = 5 * time.Minute

func handleCatalogue(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"questions": questions.Catalogue()})
}

func handleQuestion(db questions.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Repo   string         `json:"repo"`
			Params map[string]any `json:"params"`
		}
		if !decode(w, r, &body) {
			return
		}
		if body.Repo == "" {
			writeError(w, http.StatusBadRequest, "repo is missing")
			return
		}
		result, err := questions.Run(r.Context(), db, r.PathValue("id"), body.Repo, body.Params)
		var invalid *questions.ParamError
		switch {
		case errors.Is(err, questions.ErrUnknown):
			writeError(w, http.StatusNotFound, err.Error())
		case errors.As(err, &invalid):
			writeError(w, http.StatusBadRequest, err.Error())
		default:
			writeQueryResult(w, r, result, err)
		}
	}
}

func handleCypher(db QueryRunner, limits graph.QueryLimits) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Query  string         `json:"query"`
			Params map[string]any `json:"params"`
			Repo   string         `json:"repo"`
		}
		if !decode(w, r, &body) {
			return
		}
		result, err := db.RunReadOnly(r.Context(), body.Repo, body.Query, body.Params, limits)
		writeQueryResult(w, r, result, err)
	}
}

// writeQueryResult is like writeResult, but tells the author of a query what is
// wrong with it.
func writeQueryResult(w http.ResponseWriter, r *http.Request, v any, err error) {
	var wrong *graph.QueryError
	switch {
	case errors.As(err, &wrong):
		writeJSON(w, http.StatusBadRequest, struct {
			Error  string `json:"error"`
			Code   string `json:"code,omitempty"`
			Line   int    `json:"line,omitempty"`
			Column int    `json:"column,omitempty"`
		}{wrong.Message, wrong.Code, wrong.Line, wrong.Column})
	case errors.Is(err, graph.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	default:
		writeResult(w, r, v, err)
	}
}

// handleSchema remembers the answer for a while, as it takes a look at the whole
// database.
func handleSchema(db QueryRunner) http.HandlerFunc {
	var (
		mu     sync.Mutex
		schema *graph.Schema
		read   time.Time
	)
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if schema == nil || time.Since(read) > schemaMaxAge {
			fresh, err := db.ReadSchema(r.Context())
			if err != nil {
				serverError(w, r, err)
				return
			}
			schema, read = fresh, time.Now()
		}
		writeJSON(w, http.StatusOK, schema)
	}
}
