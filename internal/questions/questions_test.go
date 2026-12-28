package questions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"langspider/internal/graph"
)

// The functions of the test repo and what they call:
//
//	main -> load -> parse -> next -> parse (a cycle of two), next -> next
//	main -> save -> parse,  save -> log
//	old -> log (nothing calls old),  TestX -> load
//	helper (C++) is called by log (C), only by a guess
var functions = []struct {
	name, file, language string
	lines                int
}{
	{"main", "main.c", "c", 10}, {"load", "io.c", "c", 20}, {"save", "io.c", "c", 5}, {"parse", "parse.c", "c", 100},
	{"next", "parse.c", "c", 8}, {"log", "log.c", "c", 3}, {"old", "log.c", "c", 7}, {"TestX", "tests/io.c", "c", 4}, {"helper", "x.cpp", "cpp", 2},
}

var calls = [][3]string{
	{"main", "load", "exact"}, {"load", "parse", "exact"}, {"parse", "next", "exact"}, {"next", "parse", "import"}, {"next", "next", "exact"},
	{"main", "save", "exact"}, {"save", "parse", "import"}, {"save", "log", "exact"}, {"old", "log", "exact"}, {"TestX", "load", "exact"}, {"log", "helper", "name"},
}

func id(name string) string {
	for _, f := range functions {
		if f.name == name {
			return "function:" + f.file + "#" + name + "@1:1"
		}
	}
	panic(name)
}

// testRepo writes the repo to the development Neo4j or skips the test.
func testRepo(t *testing.T) (*graph.Client, string) {
	t.Helper()
	db, err := graph.New(cmp.Or(os.Getenv("NEO4J_URI"), "bolt://localhost:7687"),
		cmp.Or(os.Getenv("NEO4J_USER"), "neo4j"), cmp.Or(os.Getenv("NEO4J_PASSWORD"), "langspider-dev"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(context.Background()) })
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := db.Ping(ctx); err != nil {
		t.Skipf("neo4j not reachable: %v", err)
	}
	if err := db.EnsureSchema(t.Context()); err != nil {
		t.Fatal(err)
	}
	repo := fmt.Sprintf("test-q-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		if _, err := db.DeleteRepo(context.Background(), repo); err != nil {
			t.Error(err)
		}
	})
	s := graph.Snapshot{Repo: graph.Repo{ID: repo, Name: "questions"}}
	app, lib, js := graph.PackageKey{Language: "c", Name: "app"}, graph.PackageKey{Language: "c", Name: "it's"}, graph.PackageKey{Language: "javascript", Name: "left-pad"}
	s.Packages = []graph.Package{{PackageKey: app}, {PackageKey: lib, External: true}, {PackageKey: js, External: true}, {PackageKey: graph.PackageKey{Language: "c", Name: "stdio.h"}, External: true, Builtin: true}}
	s.Dependencies = []graph.PackageDependency{{From: app, To: lib, Weight: 1, Files: 1}}
	s.Uses = []graph.PackageUse{{Path: "io.c", Package: lib, Count: 2}}
	s.Declarations = []graph.PackageDeclaration{{Package: js, Version: "1.0", Scope: "runtime", Manifest: "package.json"}}
	seen := map[string]bool{}
	for _, f := range functions {
		if !seen[f.file] {
			seen[f.file] = true
			s.Files = append(s.Files, graph.File{Path: f.file, Language: f.language, LOC: f.lines, Package: app})
		}
		s.Functions = append(s.Functions, graph.Function{Symbol: graph.Symbol{ID: strings.TrimPrefix(id(f.name), "function:"), Name: f.name, QualifiedName: f.name, Kind: "function",
			File: f.file, Package: "app", Language: f.language, StartLine: 1, EndLine: f.lines}, LOC: f.lines})
	}
	s.Files = append(s.Files, graph.File{Path: "unused.h", Language: "c", LOC: 1, Package: app})
	s.Imports = []graph.FileImport{{Source: "main.c", Target: "io.c", Raw: "io.c", Line: 1, Kind: "static", Count: 1}, {Source: "io.c", Target: "x.cpp", Raw: "x", Line: 1, Kind: "static", Count: 1}}
	for _, c := range calls {
		s.Calls = append(s.Calls, graph.Call{Caller: strings.TrimPrefix(id(c[0]), "function:"), Callee: strings.TrimPrefix(id(c[1]), "function:"), Count: 1, Line: 1, Confidence: c[2], Candidates: 1})
	}
	if err := db.ReplaceRepo(t.Context(), s, nil); err != nil {
		t.Fatal(err)
	}
	return db, repo
}

// text writes a row with nodes by their names.
func text(v any) string {
	switch v := v.(type) {
	case graph.NodeValue:
		name, _ := v.Props["name"].(string)
		return cmp.Or(name, fmt.Sprint(v.Props["path"]))
	case []any:
		var parts []string
		for _, item := range v {
			parts = append(parts, text(item))
		}
		return strings.Join(parts, ">")
	case map[string]any:
		return text(v["_path"])
	case nil:
		return "-"
	}
	return fmt.Sprint(v)
}

func rows(r [][]any) []string {
	out := []string{}
	for _, row := range r {
		var cells []string
		for _, c := range row {
			cells = append(cells, text(c))
		}
		out = append(out, strings.Join(cells, " "))
	}
	return out
}

func TestAnswers(t *testing.T) {
	db, repo := testRepo(t)
	type params = map[string]any
	for _, tt := range []struct {
		id      string
		params  params
		rows    []string
		summary string // a part of it
		graph   [2]int // nodes and edges
		path    int    // edges to emphasise
	}{
		{"dependencies", params{"on": "calls", "node": id("main"), "depth": 2}, []string{"1 load io.c", "1 save io.c", "2 parse parse.c", "2 log log.c"},
			"main needs 4 functions within 2 steps. The farthest is 2 steps away, and the broadest level is 1 with 2 functions", [2]int{5, 5}, 0},
		{"dependencies", params{"on": "calls", "node": id("main"), "depth": 0, "confidence": "exact"}, []string{"1 load io.c", "1 save io.c", "2 parse parse.c", "2 log log.c", "3 next parse.c"},
			"main needs 5 functions.", [2]int{6, 6}, 0},
		{"dependencies", params{"on": "calls", "node": id("helper")}, []string{}, "helper needs no other function", [2]int{1, 0}, 0},
		{"dependencies", params{"on": "packages", "node": "package:c:app"}, []string{"1 it's"}, "app needs 1 package", [2]int{2, 1}, 0},
		{"dependencies", params{"on": "packages", "node": "package:c:app", "external": false}, []string{}, "app needs no other package", [2]int{1, 0}, 0},
		{"dependents", params{"on": "packages", "node": "package:c:it's", "external": false}, []string{"1 app"}, "it's is needed by 1 package", [2]int{2, 1}, 0},
		{"dependents", params{"on": "calls", "node": id("parse"), "depth": 0}, []string{"1 load io.c", "1 save io.c", "1 next parse.c", "2 main main.c", "2 TestX tests/io.c"},
			"parse is needed by 5 functions", [2]int{6, 8}, 0},
		{"dependents", params{"node": "file:x.cpp"}, []string{"1 io.c", "2 main.c"}, "x.cpp is needed by 2 files", [2]int{3, 2}, 0},
		{"longest-chain", params{"on": "calls"}, []string{"0 main -", "1 load -", "2 parse in a cycle group of 2"}, "2 steps deep. The longest chain leads from main to parse.", [2]int{3, 2}, 2},
		{"longest-chain", params{"on": "calls", "confidence": "name", "chains": 2}, []string{"1 0 main -", "1 1 save -", "1 2 log -", "1 3 helper -", "2 0 old -", "2 1 log -", "2 2 helper -"},
			"3 steps deep", [2]int{5, 4}, 4},
		{"longest-chain", params{"on": "packages"}, []string{}, "No package depends on another", [2]int{}, 0},
		{"fan", params{"on": "calls", "limit": 2}, []string{"parse 3 1", "load 2 1"}, "parse is on top: 3 functions depend on it, and it depends on 1 function.", [2]int{2, 1}, 0},
		{"fan", params{"on": "packages", "by": "both", "external": true}, []string{"app 0 1 1.00", "it's 1 0 0.00"}, "app is on top", [2]int{2, 1}, 0},
		{"cycles", params{"on": "calls"}, []string{"1 2 next>parse>next"}, "1 cycle group with 2 functions.", [2]int{2, 3}, 2},
		{"cycles", params{"on": "calls", "confidence": "exact"}, []string{"1 1 next>next"}, "no cycles of several functions, but 1 function", [2]int{1, 1}, 1},
		{"cycles", params{"on": "calls", "confidence": "exact", "self": false}, []string{}, "no cycles of several functions, but 1 function", [2]int{}, 0},
		{"cycles", params{"on": "files"}, []string{}, "no cycles: the files form layers", [2]int{}, 0},
		{"shortest-path", params{"on": "calls", "from": id("main"), "to": id("next")}, nil, "main depends on next in 3 steps, by 2 paths of this length.", [2]int{5, 5}, 5},
		{"shortest-path", params{"on": "calls", "from": id("main"), "to": id("next"), "paths": 1}, nil, "by more than 1 path of this length.", [2]int{4, 3}, 3},
		{"shortest-path", params{"on": "calls", "from": id("main"), "to": id("next"), "confidence": "exact"}, []string{"1 0 main", "1 1 load", "1 2 parse", "1 3 next"}, "by a single path.", [2]int{4, 3}, 3},
		{"shortest-path", params{"on": "calls", "from": id("next"), "to": id("main")}, []string{}, "next does not depend on main", [2]int{}, 0},
		{"common", params{"on": "calls", "a": id("load"), "b": id("save")}, []string{"parse 1 1"}, "load and save both need 1 function directly.", [2]int{3, 2}, 0},
		{"common", params{"on": "calls", "a": id("load"), "b": id("save"), "depth": 0}, []string{"parse 1 1", "next 2 2"}, "both need 2 functions.", [2]int{4, 3}, 0},
		{"common", params{"on": "calls", "a": id("load"), "b": id("save"), "direction": "dependents"}, []string{"main 1 1"}, "load and save are both needed by 1 function directly.", [2]int{3, 2}, 0},
		{"orphans", params{"on": "calls"}, []string{"old 7 1 log.c:1"}, "1 function that nothing calls, with 7 lines. 2 more", [2]int{1, 0}, 0},
		{"orphans", params{"on": "files"}, []string{"unused.h 1 0"}, "1 file that nothing imports", [2]int{1, 0}, 0},
		{"orphans", params{"on": "files", "what": "isolated", "tests": true}, []string{"parse.c 100 0", "tests/io.c 4 0", "log.c 3 0", "unused.h 1 0"}, "4 files without any link", [2]int{4, 0}, 0},
		{"entry-points", params{}, []string{"main 5 3 2 main.c:1", "old 1 1 1 log.c:1"}, "2 functions call others and are not called. main reaches the most: 5 functions, or 56% of all.", [2]int{5, 4}, 0},
		{"external-packages", params{}, []string{"it's 1 2 - - undeclared -", "left-pad 0 0 1.0 runtime unused package.json"}, "2 external packages: 1 declared but not imported, 1 imported but not declared.", [2]int{3, 1}, 0},
		{"external-packages", params{"status": "unused"}, []string{"left-pad 0 0 1.0 runtime unused package.json"}, "2 external packages", [2]int{1, 0}, 0},
		{"cross-language", params{"on": "calls", "confidence": "name"}, []string{"log helper C → C++"}, "1 of 11 calls cross", [2]int{2, 1}, 0},
		{"cross-language", params{"related": false}, []string{}, "0 of 2 imports", [2]int{}, 0},
		{"hotspots", params{"on": "calls", "limit": 2}, []string{"parse 100 3 300", "load 20 2 40"}, "parse comes first, with 100 lines and a fan-in of 3.", [2]int{2, 1}, 0},
	} {
		r, err := Run(t.Context(), db, tt.id, repo, tt.params)
		if err != nil {
			t.Errorf("%s %v: %v", tt.id, tt.params, err)
			continue
		}
		got := rows(r.Rows)
		if tt.rows != nil && !reflect.DeepEqual(got, tt.rows) || !strings.Contains(r.Summary, tt.summary) {
			t.Errorf("%s %v\n got  %q\n want %q\n %s", tt.id, tt.params, got, tt.rows, r.Summary)
		}
		size := [2]int{}
		if r.Graph != nil {
			size = [2]int{len(r.Graph.Nodes), len(r.Graph.Edges)}
			for _, n := range r.Graph.Nodes {
				if group, ok := r.Highlight.GroupOf[n.ID]; len(r.Highlight.Groups) > 0 && (!ok || group >= len(r.Highlight.Groups)) {
					t.Errorf("%s %v: %s is in no group", tt.id, tt.params, n.ID)
				}
			}
		}
		if size != tt.graph || len(r.Highlight.Path) != tt.path {
			t.Errorf("%s %v: graph %v with a path of %d, want %v and %d", tt.id, tt.params, size, len(r.Highlight.Path), tt.graph, tt.path)
		}
		for _, row := range r.Rows {
			if len(row) != len(r.Columns) {
				t.Errorf("%s %v: %d cells for the columns %v", tt.id, tt.params, len(row), r.Columns)
			}
		}

		// The Cypher runs in the console, and where it is equivalent finds the same.
		c, err := db.RunReadOnly(t.Context(), repo, r.Cypher, nil, graph.DefaultQueryLimits)
		if err != nil {
			t.Errorf("%s %v: %v\n%s", tt.id, tt.params, err, r.Cypher)
			continue
		}
		width := map[string]int{"dependencies": 2, "dependents": 2, "fan": 4, "common": 3, "hotspots": 4}[tt.id]
		if tt.id == "shortest-path" && len(c.Rows) == 0 != (len(r.Rows) == 0) {
			t.Errorf("%s %v: the Cypher finds %d paths", tt.id, tt.params, len(c.Rows))
		}
		if width == 0 {
			continue
		}
		first := func(all [][]any) []string {
			cut := make([][]any, len(all))
			for i, row := range all {
				cut[i] = row[:min(width, len(row))]
			}
			out := rows(cut)
			for i := range out {
				out[i] = strings.TrimSuffix(strings.TrimSuffix(out[i], ".00"), ".0")
			}
			slices.Sort(out)
			return out
		}
		if a, b := first(r.Rows), first(c.Rows); !slices.Equal(a, b) {
			t.Errorf("%s %v: the Cypher finds\n %q, want\n %q\n%s", tt.id, tt.params, b, a, r.Cypher)
		}
	}
	if _, err := Run(t.Context(), db, "dependencies", repo, params{"node": "file:nope.c"}); !errors.Is(err, graph.ErrNodeNotFound) {
		t.Errorf("missing node: %v", err)
	}
	if _, err := Run(t.Context(), db, "shortest-path", repo, params{"from": "file:nope.c", "to": "file:main.c"}); !errors.Is(err, graph.ErrNodeNotFound) {
		t.Errorf("missing node of a path: %v", err)
	}
	// A function that moved since the question was saved
	old := strings.Replace(id("save"), "@1:1", "@7:2", 1)
	r, err := Run(t.Context(), db, "shortest-path", repo, params{"on": "calls", "from": id("main"), "to": old})
	if err != nil || len(r.Rows) != 2 || !reflect.DeepEqual(r.Moved, map[string]string{"to": id("save")}) {
		t.Errorf("moved function: %+v, %v", r, err)
	}
	if _, err := Run(t.Context(), db, "dependents", repo, params{"on": "calls", "node": "function:io.c#gone@1:1"}); !errors.Is(err, graph.ErrNodeNotFound) {
		t.Errorf("missing function: %v", err)
	}
	if _, err := Run(t.Context(), db, "fan", repo+"x", nil); !errors.Is(err, graph.ErrNotFound) {
		t.Errorf("missing repo: %v", err)
	}
}

func TestProfile(t *testing.T) {
	db, repo := testRepo(t)
	r, err := Run(t.Context(), db, "profile", repo, map[string]any{"on": "calls"})
	if err != nil {
		t.Fatal(err)
	}
	// next and parse are in a cycle: layer 0 with log and helper; then load, save and old; then main and TestX.
	if want := []Bar{{"0", 4}, {"1", 3}, {"2", 2}}; !reflect.DeepEqual(r.Charts[0].Bars, want) {
		t.Errorf("layers %v, want %v", r.Charts[0].Bars, want)
	}
	want := []string{"functions 9 -", "links 9 -", "depth: the highest layer 2 main", "breadth: most in one layer 4 -", "average fan-in and fan-out 1.00 -",
		"highest fan-in 3 parse", "highest fan-out 2 main", "density: share of all possible links 0.125000 -", "in cycles 2 -", "without any link 1 -"}
	got := rows(r.Rows)
	got[6] = strings.Replace(got[6], "save", "main", 1) // both have two
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if _, err := db.RunReadOnly(t.Context(), repo, r.Cypher, nil, graph.DefaultQueryLimits); err != nil {
		t.Errorf("%v\n%s", err, r.Cypher)
	}
}

func TestParams(t *testing.T) {
	for _, tt := range []struct {
		id      string
		params  map[string]any
		message string
	}{
		{"dependencies", map[string]any{}, "Start: choose a file"},
		{"dependencies", map[string]any{"on": "calls"}, "Start: choose a function"},
		{"dependencies", map[string]any{"node": "function:a#b@1:1"}, "node must be the id of a file"},
		{"dependencies", map[string]any{"node": "nonsense"}, "node must be the id of a file"},
		{"dependencies", map[string]any{"node": "file:a", "depth": 51}, "depth must be a whole number from 0 to 50"},
		{"dependencies", map[string]any{"node": "file:a", "depth": 1.5}, "depth must be"},
		{"dependencies", map[string]any{"node": "file:a", "depth": "3"}, "depth must be"},
		{"dependencies", map[string]any{"node": "file:a", "on": "types"}, "on must be one of files, packages, calls"},
		{"dependencies", map[string]any{"node": "file:a", "nodes": 1}, `no parameter "nodes"`},
		{"fan", map[string]any{"external": "yes", "on": "packages"}, "external must be true or false"},
		{"orphans", map[string]any{"on": "packages"}, "on must be one of files, calls"},
		{"shortest-path", map[string]any{"from": "file:a", "to": "file:a"}, "From and To must differ"},
	} {
		_, err := Run(t.Context(), nil, tt.id, "repo", tt.params)
		var invalid *ParamError
		if !errors.As(err, &invalid) || !strings.Contains(err.Error(), tt.message) {
			t.Errorf("%s %v: got %v, want %q", tt.id, tt.params, err, tt.message)
		}
	}
	if _, err := Run(t.Context(), nil, "nope", "repo", nil); !errors.Is(err, ErrUnknown) {
		t.Errorf("unknown question: %v", err)
	}
	// A parameter for another graph is ignored.
	values, err := catalogue[0].parse(map[string]any{"node": "file:a", "confidence": "exact"})
	if err != nil || values["confidence"] != "import" || values["depth"] != 3 || values["on"] != "files" {
		t.Errorf("defaults %v, %v", values, err)
	}
}

func TestCatalogue(t *testing.T) {
	seen := map[string]bool{}
	for _, q := range Catalogue() {
		if seen[q.ID] || q.Title == "" || q.Description == "" || q.Group == "" || q.run == nil {
			t.Errorf("incomplete or repeated: %+v", q)
		}
		seen[q.ID] = true
		for i, p := range q.Params {
			if p.Name == "on" && i != 0 {
				t.Errorf("%s: the graph must be the first parameter", q.ID)
			}
			if p.Type == "node" {
				continue
			}
			if v, err := p.parse(p.Default, q.Views[0]); err != nil || v != p.Default {
				t.Errorf("%s: the default of %s is invalid: %v", q.ID, p.Name, err)
			}
		}
	}
}

func TestIsTest(t *testing.T) {
	for path, want := range map[string]bool{
		"a_test.go": true, "tests/a.c": true, "src/__tests__/x.ts": true, "a.spec.tsx": true, "pkg/test_x.py": true, "src/UserTest.php": true, "x/Foo.Tests/A.cs": true,
		"src/latest.go": false, "src/contest/a.ts": false, "src/Latest.cs": false, "attest.py": false, "protest/a.py": false,
	} {
		if got := isTest(&graph.Node{Kind: "file", Path: path}); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}
