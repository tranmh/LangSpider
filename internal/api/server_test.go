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

type fakeDB struct {
	GraphReader
	QueryRunner
	err error
}

func (f fakeDB) Ping(context.Context) error { return f.err }

func TestHandler(t *testing.T) {
	built := fstest.MapFS{
		"index.html":    {Data: []byte("<html>app</html>")},
		"assets/app.js": {Data: []byte("js")},
	}
	unbuilt := fstest.MapFS{".gitkeep": {}}
	down := fakeDB{err: errors.New("refused")}

	tests := []struct {
		name string
		db   fakeDB
		ui   fstest.MapFS
		path string
		code int
		body string
	}{
		{"health ok", fakeDB{}, built, "/api/health", 200, `{"status":"ok","neo4j":{"connected":true}}`},
		{"health degraded", down, built, "/api/health", 200, `{"status":"degraded","neo4j":{"connected":false,"error":"refused"}}`},
		{"unknown api route", fakeDB{}, built, "/api/nope", 404, `{"error":"not found"}`},
		{"index", fakeDB{}, built, "/", 200, "<html>app</html>"},
		{"asset", fakeDB{}, built, "/assets/app.js", 200, "js"},
		{"missing asset", fakeDB{}, built, "/assets/old.js", 404, "404 page not found"},
		{"client-side route", fakeDB{}, built, "/repos/1/src/main.go", 200, "<html>app</html>"},
		{"frontend not built", fakeDB{}, unbuilt, "/", 404, "frontend not built; run `make build`"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			newHandler(tt.db, nil, nil, tt.ui, graph.DefaultQueryLimits).ServeHTTP(rec, httptest.NewRequest("GET", tt.path, nil))
			if got := strings.TrimSpace(rec.Body.String()); rec.Code != tt.code || got != tt.body {
				t.Errorf("got %d %q, want %d %q", rec.Code, got, tt.code, tt.body)
			}
		})
	}
}
