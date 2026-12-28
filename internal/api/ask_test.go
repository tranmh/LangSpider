package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"langspider/internal/ask"
	"langspider/internal/graph"
)

type fakeAsker struct {
	request ask.Request
	result  *ask.Result
	err     error
}

func (f *fakeAsker) Providers() []ask.ProviderInfo {
	return []ask.ProviderInfo{{ID: "a", Label: "A", Available: true, Default: true}, {ID: "b", Label: "B", Reason: "no key", Hint: "set it", Model: "m"}}
}

func (f *fakeAsker) Ask(ctx context.Context, r ask.Request, progress func(string)) (*ask.Result, error) {
	f.request = r
	progress(ask.PhaseThinking)
	progress(ask.PhaseQuerying)
	return f.result, f.err
}

func TestAsk(t *testing.T) {
	table := &ask.Result{Title: "T", Kind: "number", Cypher: "RETURN 1", QueryResult: &graph.QueryResult{Columns: []string{"n"}, Rows: [][]any{{1}}, Graph: &graph.Graph{Nodes: []graph.Node{}, Edges: []graph.Edge{}}, Stats: graph.QueryStats{Rows: 1}},
		Attempts: 1, Provider: "a", Model: "m", MS: 5, Usage: ask.Usage{InputTokens: 2, OutputTokens: 1}}
	const tableJSON = `{"title":"T","kind":"number","cypher":"RETURN 1","columns":["n"],"rows":[[1]],"graph":{"nodes":[],"edges":[],"total":{"nodes":0,"edges":0},"truncated":false},"stats":{"rows":1,"truncated":false,"ms":0},"attempts":1,"provider":"a","model":"m","ms":5,"usage":{"inputTokens":2,"outputTokens":1}}`
	clarify := &ask.Result{Clarify: "Which?", Attempts: 1, Provider: "a", Model: "m"}
	const phases = "data: {\"phase\":\"thinking\"}\n\ndata: {\"phase\":\"querying\"}\n\n"
	limit := &ask.Error{Code: ask.CodeLimit, Message: "limit", Hint: "wait"}
	for _, tt := range []struct {
		name, body string
		stream     bool
		result     *ask.Result
		err        error
		code       int
		want       string
	}{
		{"table", `{"repo":"r","question":"q"}`, false, table, nil, 200, tableJSON},
		{"clarify", `{"repo":"r","question":"q"}`, false, clarify, nil, 200, `{"clarify":"Which?","attempts":1,"provider":"a","model":"m","ms":0,"usage":{"inputTokens":0,"outputTokens":0}}`},
		{"limit", `{}`, false, nil, limit, 429, `{"code":"limit","error":"limit","hint":"wait"}`},
		{"invalid", `{}`, false, nil, &ask.Error{Code: ask.CodeInvalid, Message: "repo is missing"}, 400, `{"code":"invalid","error":"repo is missing"}`},
		{"no query", `{}`, false, nil, &ask.Error{Code: ask.CodeQuery, Message: "x", Cypher: "y", Attempts: 2}, 422, `{"code":"query","error":"x","cypher":"y","attempts":2}`},
		{"no such repo", `{}`, false, nil, graph.ErrNotFound, 404, `{"code":"invalid","error":"repo not found"}`},
		{"no database", `{}`, false, nil, graph.ErrUnavailable, 503, `{"code":"database","error":"Neo4j is not reachable"}`},
		{"unexpected", `{}`, false, nil, errors.New("secret path"), 500, `{"code":"internal","error":"Something went wrong in LangSpider. Its log says more."}`},
		{"not json", `x`, false, nil, nil, 400, `{"error":"the body must be`},
		{"stream", `{"repo":"r","question":"q"}`, true, table, nil, 200, phases + `data: {"phase":"done","result":` + tableJSON + "}\n\n"},
		{"stream with error", `{}`, true, nil, limit, 200, phases + `data: {"phase":"error","status":429,"code":"limit","error":"limit","hint":"wait"}` + "\n\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			handler := newHandler(&fakeQueries{}, nil, &fakeAsker{result: tt.result, err: tt.err}, fstest.MapFS{}, graph.QueryLimits{})
			req := httptest.NewRequest("POST", "/api/ask", strings.NewReader(tt.body))
			if tt.stream {
				req.Header.Set("Accept", "text/event-stream")
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if got := w.Body.String(); w.Code != tt.code || !strings.HasPrefix(got, tt.want) {
				t.Errorf("%d %s\nwant %d %s", w.Code, got, tt.code, tt.want)
			}
		})
	}
}

func TestAskRequest(t *testing.T) {
	asker := &fakeAsker{result: &ask.Result{}}
	handler := newHandler(&fakeQueries{}, nil, asker, fstest.MapFS{}, graph.QueryLimits{})
	body := `{"repo":"r","question":"q","provider":"a","history":[{"question":"p","cypher":"c","result":"s"}],"context":{"view":"calls","selected":"file:x"},"summarise":false}`
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/ask", strings.NewReader(body)))
	r := asker.request
	if r.Repo != "r" || r.Question != "q" || r.Provider != "a" || len(r.History) != 1 || r.History[0] != (ask.Turn{Question: "p", Cypher: "c", Result: "s"}) ||
		r.Context != (ask.Context{View: "calls", Selected: "file:x"}) || r.Summarise == nil || *r.Summarise {
		t.Errorf("got %+v", r)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/ask/providers", nil))
	if want := `[{"id":"a","label":"A","available":true,"model":"","default":true},{"id":"b","label":"B","available":false,"reason":"no key","hint":"set it","model":"m","default":false}]` + "\n"; w.Body.String() != want {
		t.Errorf("providers:\n got  %s want %s", w.Body, want)
	}
}

// The answer of a built-in question, and a question back, as the page reads them.
func TestAskShapes(t *testing.T) {
	for _, tt := range []struct {
		result ask.Result
		want   string
	}{
		{ask.Result{Builtin: &ask.Builtin{ID: "profile", Title: "Depth", Params: map[string]any{"on": "files"}}, Attempts: 1, Model: "m"},
			`{"builtin":{"id":"profile","title":"Depth","params":{"on":"files"}},"attempts":1,"provider":"","model":"m","ms":0,"usage":{"inputTokens":0,"outputTokens":0}}`},
		{ask.Result{Clarify: "Which?", Candidates: []ask.Candidate{{ID: "file:a/x.h", Label: "a/x.h", Question: "Who includes a/x.h?"}}, Attempts: 1},
			`{"clarify":"Which?","candidates":[{"id":"file:a/x.h","label":"a/x.h","question":"Who includes a/x.h?"}],"attempts":1,"provider":"","model":"","ms":0,"usage":{"inputTokens":0,"outputTokens":0}}`},
	} {
		got, err := json.Marshal(tt.result)
		if err != nil || string(got) != tt.want {
			t.Errorf("got  %s, %v\nwant %s", got, err, tt.want)
		}
	}
}
