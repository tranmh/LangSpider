package api

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"langspider/internal/graph"
)

// fakeQueries answers every query with what it was given.
type fakeQueries struct {
	fakeDB
	repo, query string
	params      map[string]any
	limits      graph.QueryLimits
	schemaReads int
	failure     error
}

func (f *fakeQueries) RunReadOnly(_ context.Context, repo, query string, params map[string]any, limits graph.QueryLimits) (*graph.QueryResult, error) {
	f.repo, f.query, f.params, f.limits = repo, query, params, limits
	if f.failure != nil {
		return nil, f.failure
	}
	return &graph.QueryResult{Columns: []string{"n"}, Rows: [][]any{{int64(1)}}, Graph: &graph.Graph{Nodes: []graph.Node{}, Edges: []graph.Edge{}}, Stats: graph.QueryStats{Rows: 1, MS: 2}}, nil
}

func (f *fakeQueries) ReadSchema(context.Context) (*graph.Schema, error) {
	f.schemaReads++
	return &graph.Schema{Nodes: []graph.SchemaEntry{{Name: "File", Properties: []graph.SchemaProperty{{Name: "loc", Type: "Long"}}}},
		Relationships: []graph.SchemaRelationship{{SchemaEntry: graph.SchemaEntry{Name: "IMPORTS", Properties: []graph.SchemaProperty{}}, Patterns: [][2]string{{"File", "File"}}}}}, nil
}

func (f *fakeQueries) ReadLinks(_ context.Context, repo string, filter graph.LinkFilter) (*graph.Links, error) {
	switch repo {
	case "missing":
		return nil, graph.ErrNotFound
	case "broken":
		return nil, errors.New("db down")
	}
	a, b := graph.Node{ID: "file:a.go", Kind: "file", Path: "a.go", Label: "a.go", Language: "go", OutDegree: 1}, graph.Node{ID: "file:b.go", Kind: "file", Path: "b.go", Label: "b.go", Language: "go", InDegree: 1}
	return &graph.Links{Nodes: []graph.Node{a, b}, Index: map[string]int32{a.ID: 0, b.ID: 1}, Edges: [][2]int32{{0, 1}}}, nil
}

func (f *fakeQueries) Subgraph(_ context.Context, _ string, ids []string, _ string) (*graph.Graph, error) {
	g := &graph.Graph{Edges: []graph.Edge{}}
	for _, id := range ids {
		g.Nodes = append(g.Nodes, graph.Node{ID: id})
	}
	return g, nil
}

func TestQueries(t *testing.T) {
	db := &fakeQueries{}
	handler := newHandler(db, nil, nil, fstest.MapFS{}, graph.QueryLimits{Rows: 7})
	for _, tt := range []struct {
		name, method, path, body string
		failure                  error
		code                     int
		want                     string // the start of the body
	}{
		{"cypher", "POST", "/api/cypher", `{"query":"RETURN $x","params":{"x":1},"repo":"r"}`, nil, 200, `{"columns":["n"],"rows":[[1]],"graph":{"nodes":[],"edges":[],"total":{"nodes":0,"edges":0},"truncated":false},"stats":{"rows":1,"truncated":false,"ms":2}}`},
		{"error with position", "POST", "/api/cypher", `{"query":"x"}`, &graph.QueryError{Message: "bad", Code: "Neo.X", Line: 2, Column: 3}, 400, `{"error":"bad","code":"Neo.X","line":2,"column":3}`},
		{"database down", "POST", "/api/cypher", `{"query":"x"}`, graph.ErrUnavailable, 503, `{"error":"Neo4j is not reachable"}`},
		{"not json", "POST", "/api/cypher", `RETURN 1`, nil, 400, `{"error":"the body must be a JSON object`},
		{"too large", "POST", "/api/cypher", `{"query":"` + strings.Repeat("x", 300<<10) + `"}`, nil, 400, `{"error":"the body must be a JSON object of at most 256 kB`},
		{"only post", "GET", "/api/cypher", ``, nil, 404, `{"error":"not found"}`},
		{"schema", "GET", "/api/cypher/schema", ``, nil, 200, `{"nodes":[{"name":"File","properties":[{"name":"loc","type":"Long"}]}],"relationships":[{"name":"IMPORTS","properties":[],"patterns":[["File","File"]]}]}`},
		{"schema again", "GET", "/api/cypher/schema", ``, nil, 200, `{"nodes":`},
		{"catalogue", "GET", "/api/queries", ``, nil, 200, `{"questions":[{"id":"dependencies","title":"What does it depend on?"`},
		{"question", "POST", "/api/queries/dependencies", `{"repo":"r","params":{"on":"files","node":"file:a.go","depth":2}}`, nil, 200,
			`{"summary":"a.go needs 1 file within 2 steps. The farthest is 1 step away, and the broadest level is 1 with 1 file.","columns":["level","file"],"rows":[[1,{"_node":"file:b.go","labels":["File"],"props":{"language":"go","path":"b.go"}}]],"totalRows":1,"charts":[{"title":"Breadth by level","ordered":true,"axis":"level","unit":"files","bars":[{"label":"1","value":1}]}],"graph":{"nodes":[{"id":"file:a.go"`},
		{"unknown question", "POST", "/api/queries/nope", `{"repo":"r"}`, nil, 404, `{"error":"unknown question"}`},
		{"no repo", "POST", "/api/queries/fan", `{}`, nil, 400, `{"error":"repo is missing"}`},
		{"unknown repo", "POST", "/api/queries/fan", `{"repo":"missing"}`, nil, 404, `{"error":"repo not found"}`},
		{"unknown node", "POST", "/api/queries/dependencies", `{"repo":"r","params":{"node":"file:c.go"}}`, nil, 404, `{"error":"node not found"}`},
		{"invalid parameter", "POST", "/api/queries/dependencies", `{"repo":"r","params":{"node":"file:a.go","depth":99}}`, nil, 400, `{"error":"depth must be a whole number from 0 to 50"}`},
		{"database error", "POST", "/api/queries/fan", `{"repo":"broken"}`, nil, 500, `{"error":"db down"}`},
	} {
		db.failure = tt.failure
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body)))
		if got := rec.Body.String(); rec.Code != tt.code || !strings.HasPrefix(got, tt.want) {
			t.Errorf("%s: got %d %.600s\nwant %d %s", tt.name, rec.Code, got, tt.code, tt.want)
		}
	}
	if db.schemaReads != 1 {
		t.Errorf("the schema was read %d times", db.schemaReads)
	}
	db.failure = nil
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/cypher", strings.NewReader(`{"query":"RETURN $x","params":{"x":1},"repo":"r"}`)))
	if db.repo != "r" || db.query != "RETURN $x" || len(db.params) != 1 || db.limits.Rows != 7 {
		t.Errorf("passed on %+v", db)
	}
	// Another website cannot use the console through the browser of the user.
	r := httptest.NewRequest("POST", "/api/cypher", strings.NewReader(`{"query":"RETURN 1"}`))
	r.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	if handler.ServeHTTP(rec, r); rec.Code != 403 {
		t.Errorf("cross-origin query: %d", rec.Code)
	}
}

func TestCheckHost(t *testing.T) {
	for _, tt := range []struct {
		addr, extra, host string
		ok                bool
	}{
		{"127.0.0.1:8080", "", "localhost:8080", true},
		{"127.0.0.1:8080", "", "127.0.0.1:8080", true},
		{"127.0.0.1:8080", "", "[::1]:8080", true},
		{"127.0.0.1:8080", "", "[::1]", true},
		{"127.0.0.1:8080", "", "LocalHost", true},
		{"127.0.0.1:8080", "", "localhost:5173", true}, // Vite passes the host on
		{"127.0.0.1:8080", "", "evil.example:8080", false},
		{"127.0.0.1:8080", "", "evil.example", false},
		{"127.0.0.1:8080", "", "localhost.evil.example:8080", false},
		{"127.0.0.1:8080", "", "127.0.0.1.nip.io:8080", false},
		{"127.0.0.1:8080", "", "localhost:evil", false},
		{"127.0.0.1:8080", "", "[localhost]:8080", true}, // no browser sends this
		{"127.0.0.1:8080", "", "[evil.example]", false},
		{"127.0.0.1:8080", "", "", false},
		{"127.0.0.1:8080", "", "192.168.1.5:8080", false},
		{"127.0.0.1:8080", "spider.test", "spider.test", true},
		{":8080", "", "192.168.1.5:8080", false},
		{":8080", "", ":8080", false},
		{"0.0.0.0:8080", "", "0.0.0.0:8080", false},
		{"0.0.0.0:8080", "192.168.1.5, Spider.Test:8080", "192.168.1.5:8080", true},
		{"0.0.0.0:8080", "192.168.1.5, Spider.Test:8080", "spider.test:9000", true},
		{"0.0.0.0:8080", "192.168.1.5", "other.test", false},
		{"0.0.0.0:8080", "", "localhost:8080", true},
		{"192.168.1.5:8080", "", "192.168.1.5:8080", true},
		{"[fe80::1]:8080", "", "[fe80::1]:8080", true},
	} {
		var extra []string
		if tt.extra != "" {
			extra = strings.Split(tt.extra, ", ")
		}
		handler := NewHandler(&fakeQueries{}, nil, Options{Addr: tt.addr, AllowedHosts: extra})
		for _, path := range []string{"/api/health", "/"} {
			r := httptest.NewRequest("GET", path, nil)
			r.Host = tt.host
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, r)
			if refused := rec.Code == 403; refused == tt.ok {
				t.Errorf("%s + %q: host %q on %s got %d", tt.addr, tt.extra, tt.host, path, rec.Code)
			}
		}
	}
}
