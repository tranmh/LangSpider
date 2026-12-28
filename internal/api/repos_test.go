package api

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"reflect"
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
	pkgs   graph.PackageFilter
	hood   graph.Neighborhood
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

func (f *fakeGraph) Neighbors(_ context.Context, repo string, n graph.Neighborhood) (*graph.Graph, error) {
	f.repo, f.hood = repo, n
	if n.Node == "file:missing.go" {
		return nil, graph.ErrNodeNotFound
	}
	return &graph.Graph{Nodes: []graph.Node{}, Edges: []graph.Edge{}}, nil
}

func (f *fakeGraph) PackageGraph(_ context.Context, repo string, filter graph.PackageFilter) (*graph.Graph, error) {
	f.repo, f.pkgs = repo, filter
	return &graph.Graph{Nodes: []graph.Node{{ID: "package:go:a", Kind: "package", External: true, Files: 2}},
		Edges: []graph.Edge{{ID: "e", Kind: "depends_on", Weight: 3, Files: 1}}}, nil
}

func (f *fakeGraph) NodeDetails(_ context.Context, _, node string) (*graph.Details, error) {
	if node == "file:missing.go" {
		return nil, graph.ErrNodeNotFound
	}
	return &graph.Details{ImportedBy: 7}, nil
}

func (f *fakeGraph) RepoStats(_ context.Context, repo string) (*graph.Stats, error) {
	if repo == "missing" {
		return nil, graph.ErrNotFound
	}
	return &graph.Stats{Files: 1, LOC: 9, ImportEdges: 2, Languages: []graph.LanguageStats{{Name: "go", Files: 1, LOC: 9}},
		Directories:  []graph.DirectoryStats{{Path: "a", Files: 1, ImportedBy: 2}},
		Packages:     graph.PackageStats{PackageCounts: graph.PackageCounts{Internal: 1}, Languages: []graph.PackageLanguageStats{}},
		Dependencies: []graph.DeclaredDependency{{ID: "package:go:x", Name: "x", Language: "go", Version: "v1", Scope: "runtime", Manifest: "go.mod", Used: true}}}, nil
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
		{"GET", "/api/repos/a-1/graph?view=packages", "", 200, `"kind":"package","language":"","path":"","loc":0,"inDegree":0,"outDegree":0,"external":true,"files":2}`},
		{"GET", "/api/repos/a-1/graph?view=packages", "", 200, `"kind":"depends_on","weight":3,"files":1}]`},
		{"GET", "/api/repos/a-1/graph?view=packages&external=1", "", 400, `external must be`},
		{"GET", "/api/repos/a-1/graph?view=packages&builtin=no", "", 400, `builtin must be`},
		{"GET", "/api/repos/a-1/graph?limit=0", "", 400, `limit`},
		{"GET", "/api/repos/a-1/graph?limit=x", "", 400, `limit`},
		{"GET", "/api/repos/missing/graph", "", 404, `{"error":"repo not found"}`},
		{"GET", "/api/repos/broken/graph", "", 500, `{"error":"db down"}`},
		{"GET", "/api/repos/a-1/neighbors?node=file:a.go", "", 200, `{"nodes":[],"edges":[],"total":{"nodes":0,"edges":0},"truncated":false}`},
		{"GET", "/api/repos/a-1/neighbors", "", 400, `node must be`},
		{"GET", "/api/repos/a-1/neighbors?node=file:", "", 400, `node must be`},
		{"GET", "/api/repos/a-1/neighbors?node=function:a.go", "", 400, `node must be`},
		{"GET", "/api/repos/a-1/neighbors?node=package:go", "", 400, `node must be`},
		{"GET", "/api/repos/a-1/neighbors?node=package:go:", "", 400, `node must be`},
		{"GET", "/api/repos/a-1/neighbors?node=package:go:a.b/c", "", 200, `{"nodes":[]`},
		{"GET", "/api/repos/a-1/details?node=package:go:a.b/c", "", 200, `{"importedBy":7}`},
		{"GET", "/api/repos/a-1/details", "", 400, `node must be`},
		{"GET", "/api/repos/a-1/details?node=file:missing.go", "", 404, `node not found`},
		{"GET", "/api/repos/a-1/neighbors?node=file:a.go&depth=4", "", 400, `depth must be`},
		{"GET", "/api/repos/a-1/neighbors?node=file:a.go&depth=0", "", 400, `depth must be`},
		{"GET", "/api/repos/a-1/neighbors?node=file:a.go&direction=up", "", 400, `direction must be`},
		{"GET", "/api/repos/a-1/neighbors?node=file:a.go&limit=-1", "", 400, `limit`},
		{"GET", "/api/repos/a-1/neighbors?node=file:missing.go", "", 404, `{"error":"node not found"}`},
		{"GET", "/api/repos/a-1/stats", "", 200, `{"files":1,"loc":9,"importEdges":2,"languages":[{"name":"go","files":1,"loc":9}],"directories":[{"path":"a","files":1,"importedBy":2}],` +
			`"packages":{"internal":1,"external":0,"builtin":0,"dependencies":0,"languages":[]},` +
			`"dependencies":[{"id":"package:go:x","name":"x","language":"go","version":"v1","scope":"runtime","manifest":"go.mod","used":true}]}`},
		{"GET", "/api/repos/missing/stats", "", 404, `{"error":"repo not found"}`},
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
		"?view=files&lang=go&pathPrefix=a%2Fb&limit=5": {Languages: []string{"go"}, PathPrefix: "a/b", Limit: 5},
		"?limit=999999":   {Limit: 10000},
		"?lang=go,python": {Languages: []string{"go", "python"}, Limit: 2000},
	} {
		db := &fakeGraph{}
		newHandler(db, nil, fstest.MapFS{}).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/repos/r/graph"+query, nil))
		if db.repo != "r" || !reflect.DeepEqual(db.filter, want) {
			t.Errorf("%q: got %q %+v, want %+v", query, db.repo, db.filter, want)
		}
	}
}

func TestPackageFilter(t *testing.T) {
	for query, want := range map[string]graph.PackageFilter{
		"":                              {External: true, Limit: 2000},
		"&external=false&builtin=true":  {Builtin: true, Limit: 2000},
		"&lang=typescript,javascript,c": {External: true, Languages: []string{"javascript", "c"}, Limit: 2000},
		"&limit=3&pathPrefix=ignored":   {External: true, Limit: 3},
	} {
		db := &fakeGraph{}
		newHandler(db, nil, fstest.MapFS{}).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/repos/r/graph?view=packages"+query, nil))
		if db.repo != "r" || !reflect.DeepEqual(db.pkgs, want) {
			t.Errorf("%q: got %q %+v, want %+v", query, db.repo, db.pkgs, want)
		}
	}
}

func TestNeighborParams(t *testing.T) {
	for query, want := range map[string]graph.Neighborhood{
		"node=file:a%2Fb.go":                                {Node: "file:a/b.go", Depth: 1, Direction: graph.Both, Limit: 2000},
		"node=file:a:b.go&depth=3&direction=in&limit=7":     {Node: "file:a:b.go", Depth: 3, Direction: graph.In, Limit: 7},
		"node=package:go:a%2Fb":                             {Node: "package:go:a/b", Depth: 1, Direction: graph.Both, Limit: 2000},
		"node=file:a.go&depth=2&direction=out&limit=999999": {Node: "file:a.go", Depth: 2, Direction: graph.Out, Limit: 10000},
	} {
		db := &fakeGraph{}
		newHandler(db, nil, fstest.MapFS{}).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/repos/r/neighbors?"+query, nil))
		if db.repo != "r" || db.hood != want {
			t.Errorf("%q: got %q %+v, want %+v", query, db.repo, db.hood, want)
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
