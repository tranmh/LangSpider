package api

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"langspider/internal/graph"
	"langspider/internal/ingest"
)

type fakeGraph struct {
	repo   string
	filter graph.FileFilter
}

func (f *fakeGraph) Ping(context.Context) error { return nil }

func (f *fakeGraph) ListRepos(context.Context) ([]graph.Repo, error) {
	return []graph.Repo{{ID: "a-1", Name: "a", URL: "/a", Files: 3}}, nil
}

func (f *fakeGraph) FileGraph(_ context.Context, repo string, filter graph.FileFilter) (*graph.Graph, error) {
	f.repo, f.filter = repo, filter
	switch repo {
	case "missing":
		return nil, graph.ErrNotFound
	case "broken":
		return nil, errors.New("db down")
	}
	return &graph.Graph{Nodes: []graph.Node{}, Edges: []graph.Edge{}}, nil
}

type fakeIngester struct {
	states chan ingest.Event // State returns these in turn
}

func (f fakeIngester) Start(source string) (string, error) {
	switch source {
	case "busy":
		return "busy-1", ingest.ErrBusy
	case "":
		return "", errors.New("empty repository source")
	}
	return "new-1", nil
}

func (f fakeIngester) State(id string) (ingest.Event, <-chan struct{}, bool) {
	if id != "a-1" {
		return ingest.Event{}, nil, false
	}
	changed := make(chan struct{})
	close(changed)
	return <-f.states, changed, true
}

func (f fakeIngester) Delete(_ context.Context, id string) (bool, error) {
	if id == "busy-1" {
		return false, ingest.ErrBusy
	}
	return id == "a-1", nil
}

func TestRepoRoutes(t *testing.T) {
	tests := []struct {
		method, path, body string
		code               int
		want               string
	}{
		{"GET", "/api/repos", "", 200, `[{"id":"a-1","name":"a","url":"/a","commit":"","ingestedAt":null,"files":3}]`},
		{"POST", "/api/repos", `{"source":"/x"}`, 202, `{"id":"new-1"}`},
		{"POST", "/api/repos", `{"source":"busy"}`, 409, `"id":"busy-1"`},
		{"POST", "/api/repos", `{"source":""}`, 400, `{"error":"empty repository source"}`},
		{"POST", "/api/repos", `nope`, 400, `expected a JSON body`},
		{"DELETE", "/api/repos/a-1", "", 204, ``},
		{"DELETE", "/api/repos/busy-1", "", 409, `busy`},
		{"DELETE", "/api/repos/other", "", 404, `{"error":"repo not found"}`},
		{"GET", "/api/repos/other/events", "", 404, `no ingest`},
		{"GET", "/api/repos/a-1/graph", "", 200, `{"nodes":[],"edges":[],"total":{"nodes":0,"edges":0},"truncated":false}`},
		{"GET", "/api/repos/a-1/graph?view=calls", "", 400, `unknown view`},
		{"GET", "/api/repos/a-1/graph?limit=0", "", 400, `limit`},
		{"GET", "/api/repos/a-1/graph?limit=x", "", 400, `limit`},
		{"GET", "/api/repos/missing/graph", "", 404, `{"error":"repo not found"}`},
		{"GET", "/api/repos/broken/graph", "", 500, `{"error":"db down"}`},
	}
	h := newHandler(&fakeGraph{}, fakeIngester{}, fstest.MapFS{})
	for _, tt := range tests {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body)))
		if rec.Code != tt.code || !strings.Contains(rec.Body.String(), tt.want) {
			t.Errorf("%s %s %s: got %d %s, want %d %s", tt.method, tt.path, tt.body, rec.Code, rec.Body, tt.code, tt.want)
		}
	}
}

func TestGraphFilter(t *testing.T) {
	for query, want := range map[string]graph.FileFilter{
		"": {Limit: 2000},
		"?view=files&lang=go&pathPrefix=a%2Fb&limit=5": {Language: "go", PathPrefix: "a/b", Limit: 5},
		"?limit=999999": {Limit: 10000},
	} {
		db := &fakeGraph{}
		newHandler(db, nil, fstest.MapFS{}).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/repos/r/graph"+query, nil))
		if db.repo != "r" || db.filter != want {
			t.Errorf("%q: got %q %+v, want %+v", query, db.repo, db.filter, want)
		}
	}
}

func TestCrossOriginRejected(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/repos", strings.NewReader(`{"source":"/x"}`))
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	newHandler(&fakeGraph{}, fakeIngester{}, fstest.MapFS{}).ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("got %d, want 403", rec.Code)
	}
}

func TestEvents(t *testing.T) {
	states := make(chan ingest.Event, 4)
	states <- ingest.Event{} // consumed by the existence check
	states <- ingest.Event{Phase: ingest.PhaseClone}
	states <- ingest.Event{Phase: ingest.PhaseParse, Done: 1, Total: 2}
	states <- ingest.Event{Phase: ingest.PhaseError, Error: "boom"}
	srv := httptest.NewServer(newHandler(&fakeGraph{}, fakeIngester{states}, fstest.MapFS{}))
	defer srv.Close()
	client := srv.Client()
	client.Timeout = 5 * time.Second
	resp, err := client.Get(srv.URL + "/api/repos/a-1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body) // ends after the terminal event
	if err != nil {
		t.Fatal(err)
	}
	want := `data: {"phase":"clone","done":0,"total":0}

data: {"phase":"parse","done":1,"total":2}

data: {"phase":"error","done":0,"total":0,"error":"boom"}

`
	if string(body) != want || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Errorf("got %s\n%s", resp.Header.Get("Content-Type"), body)
	}
}
