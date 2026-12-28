package graph

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"
)

// testClient connects to the development Neo4j or skips the test.
func testClient(t *testing.T) *Client {
	t.Helper()
	c, err := New(
		cmp.Or(os.Getenv("NEO4J_URI"), "bolt://localhost:7687"),
		cmp.Or(os.Getenv("NEO4J_USER"), "neo4j"),
		cmp.Or(os.Getenv("NEO4J_PASSWORD"), "langspider-dev"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := c.Ping(ctx); err != nil {
		t.Skipf("neo4j not reachable: %v", err)
	}
	if err := c.EnsureSchema(t.Context()); err != nil {
		t.Fatal(err)
	}
	return c
}

func throwawayRepo(t *testing.T, c *Client) string {
	id := fmt.Sprintf("test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		if _, err := c.DeleteRepo(context.Background(), id); err != nil {
			t.Errorf("clean up: %v", err)
		}
	})
	return id
}

func TestReplaceAndRead(t *testing.T) {
	c := testClient(t)
	ctx := t.Context()
	id := throwawayRepo(t, c)
	snapshot := Snapshot{
		Repo: Repo{ID: id, Name: "test", URL: "/test", Commit: "abc"},
		Files: []File{
			{Path: "a/hub.go", Language: "go", LOC: 10}, {Path: "a/one.go", Language: "go", LOC: 1}, {Path: "a/two.go", Language: "go", LOC: 2},
			{Path: "b/x.ts", Language: "typescript", LOC: 3}, {Path: "b/lonely.ts", Language: "typescript", LOC: 4},
		},
		Imports: []FileImport{
			{Source: "a/one.go", Target: "a/hub.go", Raw: "m/a", Line: 3, Kind: "static", Count: 2},
			{Source: "a/two.go", Target: "a/hub.go", Raw: "m/a", Line: 4, Kind: "static", Count: 1},
			{Source: "b/x.ts", Target: "a/hub.go", Raw: "../a/hub", Line: 1, Kind: "dynamic", Count: 1, TypeOnly: true, Ambiguous: true},
			{Source: "a/hub.go", Target: "a/one.go", Raw: "m/b", Line: 5, Kind: "static", Count: 1},
		},
	}
	// The second write must replace the first, not add to it.
	for range 2 {
		var last, total int
		if err := c.ReplaceRepo(ctx, snapshot, func(d, n int) { last, total = d, n }); err != nil {
			t.Fatal(err)
		}
		if last != 9 || total != 9 {
			t.Errorf("progress ended at %d/%d, want 9/9", last, total)
		}
	}

	repos, err := c.ListRepos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(repos, func(r Repo) bool { return r.ID == id })
	if i < 0 || repos[i].Files != 5 || repos[i].Commit != "abc" || repos[i].IngestedAt == nil || time.Since(*repos[i].IngestedAt) > time.Minute {
		t.Errorf("list: %+v", repos)
	}

	g, err := c.FileGraph(ctx, id, FileFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if g.Total != (Total{5, 4}) || len(g.Nodes) != 5 || len(g.Edges) != 4 || g.Truncated {
		t.Errorf("full graph: %+v", g)
	}
	wantNode := Node{ID: "file:a/hub.go", Label: "hub.go", Kind: "file", Language: "go", Path: "a/hub.go", LOC: 10, InDegree: 3, OutDegree: 1}
	if g.Nodes[0] != wantNode {
		t.Errorf("got  %+v\nwant %+v", g.Nodes[0], wantNode)
	}
	wantEdge := Edge{ID: "imports:file:b/x.ts->file:a/hub.go", Source: "file:b/x.ts", Target: "file:a/hub.go", Kind: "imports",
		Count: 1, Raw: "../a/hub", Line: 1, ImportKind: "dynamic", TypeOnly: true, Ambiguous: true}
	if !slices.Contains(g.Edges, wantEdge) {
		t.Errorf("missing %+v in %+v", wantEdge, g.Edges)
	}

	for _, tt := range []struct {
		filter    FileFilter
		nodes     []string
		edges     int
		total     Total
		truncated bool
	}{
		{FileFilter{Limit: 2}, []string{"a/hub.go", "a/one.go"}, 2, Total{5, 4}, true},
		{FileFilter{Languages: []string{"typescript"}, Limit: 9}, []string{"b/x.ts", "b/lonely.ts"}, 0, Total{2, 0}, false},
		{FileFilter{Languages: []string{"typescript", "go"}, Limit: 9}, []string{"a/hub.go", "a/one.go", "a/two.go", "b/x.ts", "b/lonely.ts"}, 4, Total{5, 4}, false},
		{FileFilter{PathPrefix: "a/", Limit: 9}, []string{"a/hub.go", "a/one.go", "a/two.go"}, 3, Total{3, 3}, false},
		{FileFilter{PathPrefix: "' OR true //", Limit: 9}, nil, 0, Total{}, false},
	} {
		g, err := c.FileGraph(ctx, id, tt.filter)
		if err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, n := range g.Nodes {
			paths = append(paths, n.Path)
		}
		if !reflect.DeepEqual(paths, tt.nodes) || len(g.Edges) != tt.edges || g.Total != tt.total || g.Truncated != tt.truncated {
			t.Errorf("%+v: got %v, %d edges, %+v, truncated %v", tt.filter, paths, len(g.Edges), g.Total, g.Truncated)
		}
	}

	for _, tt := range []struct {
		n         Neighborhood
		nodes     []string
		edges     int
		total     Total
		truncated bool
	}{
		{Neighborhood{"file:b/x.ts", 1, Out, 9, ""}, []string{"b/x.ts", "a/hub.go"}, 1, Total{2, 1}, false},
		{Neighborhood{"file:b/x.ts", 1, In, 9, ""}, []string{"b/x.ts"}, 0, Total{1, 0}, false},
		{Neighborhood{"file:b/x.ts", 3, Out, 9, ""}, []string{"b/x.ts", "a/hub.go", "a/one.go"}, 3, Total{3, 3}, false},
		{Neighborhood{"file:b/x.ts", 2, Both, 9, ""}, []string{"b/x.ts", "a/hub.go", "a/one.go", "a/two.go"}, 4, Total{4, 4}, false},
		{Neighborhood{"file:b/x.ts", 2, Both, 3, ""}, []string{"b/x.ts", "a/hub.go", "a/one.go"}, 3, Total{4, 3}, true},
	} {
		g, err := c.Neighbors(ctx, id, tt.n)
		if err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, n := range g.Nodes {
			paths = append(paths, n.Path)
		}
		if !reflect.DeepEqual(paths, tt.nodes) || len(g.Edges) != tt.edges || g.Total != tt.total || g.Truncated != tt.truncated {
			t.Errorf("%+v: got %v, %d edges, %+v, truncated %v", tt.n, paths, len(g.Edges), g.Total, g.Truncated)
		}
	}
	if _, err := c.Neighbors(ctx, id, Neighborhood{"file:nope.go", 1, Both, 9, ""}); !errors.Is(err, ErrNodeNotFound) {
		t.Errorf("neighbors of a missing file: %v", err)
	}

	stats, err := c.RepoStats(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	wantStats := &Stats{Files: 5, LOC: 20, ImportEdges: 4,
		Languages:   []LanguageStats{{"go", 3, 13}, {"typescript", 2, 7}},
		Directories: []DirectoryStats{{"a", 3, 4}, {"b", 2, 0}},
		Packages:    PackageStats{Languages: []PackageLanguageStats{}}, Dependencies: []DeclaredDependency{}}
	if !reflect.DeepEqual(stats, wantStats) {
		t.Errorf("stats: got %+v, want %+v", stats, wantStats)
	}

	if found, err := c.DeleteRepo(ctx, id); !found || err != nil {
		t.Errorf("delete: %v, %v", found, err)
	}
	if found, err := c.DeleteRepo(ctx, id); found || err != nil {
		t.Errorf("second delete: %v, %v", found, err)
	}
	if _, err := c.FileGraph(ctx, id, FileFilter{Limit: 1}); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted repo: %v", err)
	}
	if _, err := c.RepoStats(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("stats of a deleted repo: %v", err)
	}
	left, err := c.read(ctx, `MATCH (n:File|Function|Type|Package {repo: $repo}) RETURN n`, map[string]any{"repo": id})
	if err != nil || len(left) > 0 {
		t.Errorf("%d files left, %v", len(left), err)
	}
}

// More rows than fit in one batch, for both writing and deleting.
func TestReplaceInBatches(t *testing.T) {
	c := testClient(t)
	id := throwawayRepo(t, c)
	s := Snapshot{Repo: Repo{ID: id}}
	for i := range writeBatch + 10 {
		s.Files = append(s.Files, File{Path: fmt.Sprintf("%d.go", i), Language: "go"})
		s.Imports = append(s.Imports, FileImport{Source: fmt.Sprintf("%d.go", i), Target: "0.go", Kind: "static", Count: 1})
	}
	for range 2 {
		if err := c.ReplaceRepo(t.Context(), s, nil); err != nil {
			t.Fatal(err)
		}
	}
	g, err := c.FileGraph(t.Context(), id, FileFilter{Limit: 1})
	if want := (Total{writeBatch + 10, writeBatch + 10}); err != nil || g.Total != want {
		t.Errorf("got %+v, %v, want %+v", g.Total, err, want)
	}
}
