package graph

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestCurrentID(t *testing.T) {
	c := testClient(t)
	repo := throwawayRepo(t, c)
	s := Snapshot{Repo: Repo{ID: repo}, Files: []File{{Path: "a.cc", Language: "cpp"}}}
	for _, id := range []string{"a.cc#one@5:1", "a.cc#two@6:1", "a.cc#two@9:1", "a.cc#operator@x@7:1"} {
		s.Functions = append(s.Functions, Function{Symbol: Symbol{ID: id, Name: id, QualifiedName: id, Kind: "function", File: "a.cc", Language: "cpp"}})
	}
	if err := c.ReplaceRepo(t.Context(), s, nil); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		"function:a.cc#one@5:1":        "function:a.cc#one@5:1",
		"function:a.cc#one@1:1":        "function:a.cc#one@5:1",
		"function:a.cc#two@9:1":        "function:a.cc#two@9:1",
		"function:a.cc#two@8:1":        "", // either of two
		"function:a.cc#operator@1:1":   "", // operator@x is another name
		"function:a.cc#operator@x@1:1": "function:a.cc#operator@x@7:1",
		"function:b.cc#one@5:1":        "",
		"type:a.cc#T":                  "type:a.cc#T", // has no position
	} {
		got, err := c.CurrentID(t.Context(), repo, id)
		if got != want || (want == "") != errors.Is(err, ErrNodeNotFound) {
			t.Errorf("%s: got %q, %v, want %q", id, got, err, want)
		}
	}
}

func TestCalls(t *testing.T) {
	c := testClient(t)
	ctx := t.Context()
	id := throwawayRepo(t, c)
	lib, app := PackageKey{"javascript", "lib"}, PackageKey{"go", "lib"} // the same name in two ecosystems
	symbol := func(id, name, kind string, line int) Symbol {
		file, qualified, _ := strings.Cut(id, "#")
		qualified, _, _ = strings.Cut(qualified, "@")
		language := map[string]string{"a.ts": "typescript", "lib/b.js": "javascript", "c.go": "go"}[file]
		return Symbol{id, name, qualified, kind, file, "lib", language, line, line + 2}
	}
	const (
		run, stop, base    = "a.ts#T.run@2:3", "a.ts#T.stop@6:3", "lib/b.js#B.stop@3:1"
		help, module, main = "lib/b.js#help@9:1", "a.ts#<module>@1:1", "c.go#Main@1:1"
	)
	snapshot := Snapshot{
		Repo: Repo{ID: id},
		Files: []File{
			{"a.ts", "typescript", 20, lib, CallCounts{1, 2, 3, 4, 5}}, {"lib/b.js", "javascript", 20, lib, CallCounts{1, 0, 0, 1, 0}}, {"c.go", "go", 5, app, CallCounts{}},
		},
		Packages: []Package{{PackageKey: lib}, {PackageKey: app}},
		Types:    []Type{{symbol("a.ts#T", "T", "class", 1)}, {symbol("lib/b.js#B", "B", "class", 2)}, {symbol("a.ts#I", "I", "interface", 15)}},
		Functions: []Function{
			{symbol(run, "run", "method", 2), "a.ts#T", 3, 4}, {symbol(stop, "stop", "method", 6), "a.ts#T", 3, 0},
			{symbol(base, "stop", "method", 3), "lib/b.js#B", 3, 1}, {symbol(help, "help", "function", 9), "", 3, 0},
			{symbol(module, "<module>", "module", 1), "", 5, 0}, {symbol(main, "Main", "function", 1), "", 3, 0},
		},
		Inheritances: []Inheritance{{"a.ts#T", "lib/b.js#B", false}, {"a.ts#T", "a.ts#I", true}},
		Calls: []Call{
			{run, stop, 2, 3, "exact", 1}, {stop, base, 1, 7, "import", 1}, {base, help, 1, 4, "name", 2},
			{module, run, 1, 1, "import", 1}, {run, run, 1, 4, "exact", 1},
		},
	}
	for range 2 { // replacing must not add up
		done := 0
		if err := c.ReplaceRepo(ctx, snapshot, func(d, _ int) { done = d }); err != nil {
			t.Fatal(err)
		}
		if want := 3 + 2 + 3 + 6 + 2 + 5; done != want {
			t.Errorf("%d rows, want %d", done, want)
		}
	}

	names := func(nodes []Node) string {
		var out []string
		for _, n := range nodes {
			out = append(out, n.QualifiedName)
		}
		return strings.Join(out, " ")
	}
	for _, tt := range []struct {
		filter    CallFilter
		nodes     string
		edges     int
		total     Total
		truncated bool
	}{
		{CallFilter{MinConfidence: "import", Limit: 9}, "T.run T.stop <module> B.stop Main help", 4, Total{6, 4}, false},
		{CallFilter{Limit: 9}, "T.run T.stop B.stop <module> help Main", 5, Total{6, 5}, false},
		{CallFilter{MinConfidence: "exact", Limit: 2}, "T.run T.stop", 2, Total{6, 2}, true},
		{CallFilter{Languages: []string{"javascript", "go"}, Limit: 9}, "B.stop help Main", 1, Total{3, 1}, false},
		{CallFilter{PathPrefix: "lib/", Limit: 9}, "B.stop help", 1, Total{2, 1}, false},
		{CallFilter{File: "a.ts", Limit: 9}, "T.run T.stop <module>", 3, Total{3, 3}, false},
		{CallFilter{Package: "lib", PackageLanguages: []string{"go"}, Limit: 9}, "Main", 0, Total{1, 0}, false},
		{CallFilter{Package: "lib", Limit: 1}, "T.run", 1, Total{6, 5}, true},
		{CallFilter{File: "' OR true //", Limit: 9}, "", 0, Total{}, false},
	} {
		g, err := c.CallGraph(ctx, id, tt.filter)
		if err != nil {
			t.Fatal(err)
		}
		if names(g.Nodes) != tt.nodes || len(g.Edges) != tt.edges || g.Total != tt.total || g.Truncated != tt.truncated {
			t.Errorf("%+v: got %s, %d edges, %+v, truncated %v", tt.filter, names(g.Nodes), len(g.Edges), g.Total, g.Truncated)
		}
	}
	if _, err := c.CallGraph(ctx, id+"x", CallFilter{Limit: 1}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing repo: %v", err)
	}

	g, err := c.CallGraph(ctx, id, CallFilter{MinConfidence: "import", File: "a.ts", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	wantNode := Node{ID: "function:" + run, Label: "run", Kind: "function", Language: "typescript", Path: "a.ts", LOC: 3, InDegree: 2, OutDegree: 2,
		Package: "lib", QualifiedName: "T.run", FunctionKind: "method", File: "a.ts", StartLine: 2, EndLine: 4, Type: "type:a.ts#T", ExternalCalls: 4}
	if g.Nodes[0] != wantNode {
		t.Errorf("node\n got  %+v\n want %+v", g.Nodes[0], wantNode)
	}
	wantEdge := Edge{ID: "calls:function:" + run + "->function:" + run, Source: "function:" + run, Target: "function:" + run, Kind: "calls",
		Count: 1, Line: 4, Confidence: "exact", Candidates: 1}
	if !slices.Contains(g.Edges, wantEdge) {
		t.Errorf("edges %+v, want %+v", g.Edges, wantEdge)
	}

	for _, tt := range []struct {
		n     Neighborhood
		nodes string
		edges int
	}{
		{Neighborhood{"function:" + run, 5, Out, 9, "import"}, "T.run T.stop B.stop", 3},
		{Neighborhood{"function:" + run, 5, Out, 9, "name"}, "T.run T.stop B.stop help", 4},
		{Neighborhood{"function:" + run, 5, Out, 9, "exact"}, "T.run T.stop", 2},
		{Neighborhood{"function:" + base, 2, In, 9, "import"}, "B.stop T.stop T.run", 3},
		{Neighborhood{"function:" + stop, 2, Both, 9, "name"}, "T.stop T.run B.stop <module> help", 5},
		{Neighborhood{"function:" + help, 1, Both, 9, "name"}, "help B.stop", 1},
		{Neighborhood{"type:a.ts#T", 1, Both, 9, ""}, "T I B", 2},
	} {
		g, err := c.Neighbors(ctx, id, tt.n)
		if err != nil {
			t.Fatal(err)
		}
		if names(g.Nodes) != tt.nodes || len(g.Edges) != tt.edges {
			t.Errorf("%+v: got %s, %d edges", tt.n, names(g.Nodes), len(g.Edges))
		}
	}

	calls := func(nodes []CalledNode) string {
		var out []string
		for _, n := range nodes {
			out = append(out, fmt.Sprintf("%s:%d x%d %s/%d", n.QualifiedName, n.Line, n.Count, n.Confidence, n.Candidates))
		}
		return strings.Join(out, ", ")
	}
	d, err := c.NodeDetails(ctx, id, "function:"+run)
	if err != nil {
		t.Fatal(err)
	}
	if got := calls(d.Callers); got != "T.run:4 x1 exact/1, <module>:1 x1 import/1" || d.TotalCallers != 2 {
		t.Errorf("callers %s of %d", got, d.TotalCallers)
	}
	if got := calls(d.Callees); got != "T.stop:3 x2 exact/1, T.run:4 x1 exact/1" || d.TotalCallees != 2 {
		t.Errorf("callees %s of %d", got, d.TotalCallees)
	}
	if d.Type == nil || d.Type.ID != "type:a.ts#T" || d.Type.TypeKind != "class" || d.Node != wantNode {
		t.Errorf("details %+v", d)
	}
	if d, err = c.NodeDetails(ctx, id, "type:a.ts#T"); err != nil || names(d.Functions) != "T.run T.stop" || names(d.Bases) != "B I" || names(d.Subtypes) != "" {
		t.Errorf("type: %+v, %v", d, err)
	}
	if d, err = c.NodeDetails(ctx, id, "type:lib/b.js#B"); err != nil || names(d.Subtypes) != "T" {
		t.Errorf("base type: %+v, %v", d, err)
	}
	if d, err = c.NodeDetails(ctx, id, "file:a.ts"); err != nil || names(d.Functions) != "<module> T.run T.stop" || names(d.Types) != "T I" || *d.Calls != (CallCounts{1, 2, 3, 4, 5}) {
		t.Errorf("file: %+v, %v", d, err)
	}
	if d, err = c.NodeDetails(ctx, id, "package:javascript:lib"); err != nil || *d.Calls != (CallCounts{2, 2, 3, 5, 5}) {
		t.Errorf("package: %+v, %v", d, err)
	}

	// Ids from before the code moved. There is no other T.stop in a.ts, though one elsewhere.
	for _, old := range []string{"a.ts#T.stop@99:1", "a.ts#T.stop@6:4"} {
		g, err := c.Neighbors(ctx, id, Neighborhood{"function:" + old, 1, Out, 9, "import"})
		if err != nil || names(g.Nodes) != "T.stop B.stop" || g.Nodes[0].ID != "function:"+stop {
			t.Errorf("neighbors of %s: %+v, %v", old, g, err)
		}
		if d, err := c.NodeDetails(ctx, id, "function:"+old); err != nil || d.Node.ID != "function:"+stop || len(d.Callees) != 1 {
			t.Errorf("details of %s: %+v, %v", old, d, err)
		}
	}
	for _, old := range []string{"a.ts#stop@6:3", "a.ts#T.st@6:3", "b.ts#T.stop@6:3"} {
		if _, err := c.Neighbors(ctx, id, Neighborhood{"function:" + old, 1, Both, 9, ""}); !errors.Is(err, ErrNodeNotFound) {
			t.Errorf("neighbors of %s: %v", old, err)
		}
	}

	stats, err := c.RepoStats(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Functions != 6 || stats.Types != 3 || stats.CallEdges != (CallEdgeCounts{2, 2, 1}) || stats.CallSites != (CallCounts{2, 2, 3, 5, 5}) {
		t.Errorf("stats %+v", stats)
	}

	for _, tt := range []struct {
		kind, text string
		limit      int
		want       []string
	}{
		{"function", "STOP", 9, []string{stop, base}},
		{"function", "t.", 9, []string{run, stop}},
		{"function", "o", 1, []string{stop}},
		{"function", "nope", 9, nil},
		{"type", "t", 9, []string{"a.ts#T"}},
		{"file", "b", 9, []string{"lib/b.js"}},
		{"package", "lib", 9, []string{"javascript:lib", "go:lib"}},
	} {
		nodes, err := c.Search(ctx, id, tt.kind, tt.text, tt.limit)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, n := range nodes {
			got = append(got, strings.TrimPrefix(n.ID, tt.kind+":"))
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("search for %s %q: got %q, want %q", tt.kind, tt.text, got, tt.want)
		}
	}
	if _, err := c.Search(ctx, id+"x", "function", "a", 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("search in a missing repo: %v", err)
	}

	if _, err := c.DeleteRepo(ctx, id); err != nil {
		t.Fatal(err)
	}
	if left, err := c.read(ctx, `MATCH (n:Function|Type {repo: $repo}) RETURN n`, map[string]any{"repo": id}); err != nil || len(left) > 0 {
		t.Errorf("%d functions and types left, %v", len(left), err)
	}
}
