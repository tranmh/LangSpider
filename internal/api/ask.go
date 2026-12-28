package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"langspider/internal/ask"
	"langspider/internal/graph"
)

// Asker answers questions in plain language. *ask.Service implements it.
type Asker interface {
	Providers() []ask.ProviderInfo
	Ask(ctx context.Context, r ask.Request, progress func(phase string)) (*ask.Result, error)
}

func handleProviders(asker Asker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, asker.Providers())
	}
}

// handleAsk answers with an ask.Result. A client that accepts an event stream
// gets events on the way: {"phase": …} with a phase of package ask, at last
// {"phase": "done", "result": …} or {"phase": "error", …} with the fields of an
// error. The answer ends when the client goes away.
func handleAsk(asker Asker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request ask.Request
		if !decode(w, r, &request) {
			return
		}
		if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			result, err := asker.Ask(r.Context(), request, func(string) {})
			switch {
			case r.Context().Err() != nil:
			case err != nil:
				status, body := askError(r, err)
				writeJSON(w, status, body)
			default:
				writeJSON(w, http.StatusOK, result)
			}
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		rc := http.NewResponseController(w)
		send := func(event any) {
			payload, err := json.Marshal(event)
			if err != nil {
				log.Printf("encode event: %v", err)
				return
			}
			// If the client is gone, so is the context.
			fmt.Fprintf(w, "data: %s\n\n", payload)
			rc.Flush()
		}
		result, err := asker.Ask(r.Context(), request, func(phase string) { send(map[string]string{"phase": phase}) })
		switch {
		case r.Context().Err() != nil:
		case err != nil:
			status, body := askError(r, err)
			send(struct {
				Phase  string `json:"phase"`
				Status int    `json:"status"`
				*ask.Error
			}{"error", status, body})
		default:
			send(struct {
				Phase  string      `json:"phase"`
				Result *ask.Result `json:"result"`
			}{"done", result})
		}
	}
}

var askStatus = map[string]int{
	ask.CodeInvalid: http.StatusBadRequest, ask.CodeBusy: http.StatusTooManyRequests, ask.CodeLimit: http.StatusTooManyRequests,
	ask.CodeUnavailable: http.StatusServiceUnavailable, ask.CodeTimeout: http.StatusGatewayTimeout, ask.CodeQuery: http.StatusUnprocessableEntity,
	ask.CodeLogin: http.StatusBadGateway, ask.CodeModel: http.StatusBadGateway, ask.CodeDeclined: http.StatusBadGateway, ask.CodeProvider: http.StatusBadGateway,
}

func askError(r *http.Request, err error) (status int, body *ask.Error) {
	var e *ask.Error
	switch {
	case errors.As(err, &e):
		if e.Code != ask.CodeInvalid && e.Code != ask.CodeBusy {
			log.Printf("ask: %s: %s", e.Code, e.Message)
		}
		return askStatus[e.Code], e
	case errors.Is(err, graph.ErrNotFound):
		return http.StatusNotFound, &ask.Error{Code: ask.CodeInvalid, Message: err.Error()}
	case errors.Is(err, graph.ErrUnavailable):
		return http.StatusServiceUnavailable, &ask.Error{Code: "database", Message: err.Error()}
	}
	log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	return http.StatusInternalServerError, &ask.Error{Code: "internal", Message: "Something went wrong in LangSpider. Its log says more."}
}
