package graph

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j/dbtype"

	"langspider/internal/cypher"
)

var testLimits = QueryLimits{Timeout: 5 * time.Second, Rows: 10, Bytes: 1 << 20}

// smallRepo writes a.go -> b.go -> c.ts, where run calls help and a package uses another.
func smallRepo(t *testing.T, c *Client) string {
	id := throwawayRepo(t, c)
	app, lib := PackageKey{"go", "app"}, PackageKey{"go", "lib"}
	err := c.ReplaceRepo(t.Context(), Snapshot{
		Repo:         Repo{ID: id, Name: "small"},
		Files:        []File{{Path: "a.go", Language: "go", LOC: 9, Package: app}, {Path: "b.go", Language: "go", LOC: 5, Package: app}, {Path: "c.ts", Language: "typescript", LOC: 2, Package: app}},
		Imports:      []FileImport{{Source: "a.go", Target: "b.go", Raw: "b", Line: 3, Kind: "static", Count: 1}, {Source: "b.go", Target: "c.ts", Raw: "c", Line: 4, Kind: "dynamic", Count: 2, TypeOnly: true}},
		Packages:     []Package{{PackageKey: app}, {PackageKey: lib, External: true, Version: "v1"}},
		Dependencies: []PackageDependency{{From: app, To: lib, Weight: 3, Files: 2}},
		Functions: []Function{
			{Symbol{"a.go#run@1:1", "run", "run", "function", "a.go", "app", "go", 1, 5}, "", 5, 0},
			{Symbol{"b.go#help@1:1", "help", "help", "function", "b.go", "app", "go", 1, 3}, "", 3, 0}},
		Calls: []Call{{"a.go#run@1:1", "b.go#help@1:1", 2, 3, "import", 1}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRunReadOnly(t *testing.T) {
	c := testClient(t)
	id := smallRepo(t, c)
	run := func(query string, params map[string]any, limits QueryLimits) *QueryResult {
		t.Helper()
		r, err := c.RunReadOnly(t.Context(), id, query, params, limits)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return r
	}

	r := run(`MATCH p = (:File {repo: $repo, path: $start})-[:IMPORTS*]->(:File) RETURN length(p) AS n, [p] AS paths ORDER BY n`,
		map[string]any{"start": "a.go", "repo": "ignored"}, testLimits)
	if !reflect.DeepEqual(r.Columns, []string{"n", "paths"}) || len(r.Rows) != 2 || r.Rows[1][0] != int64(2) || r.Stats.Rows != 2 || r.Stats.Truncated {
		t.Errorf("got %+v", r)
	}
	g := r.Graph
	if len(g.Nodes) != 3 || g.Nodes[0].ID != "file:a.go" || g.Nodes[1].InDegree != 1 || g.Nodes[1].OutDegree != 1 || g.Truncated {
		t.Errorf("nodes %+v", g.Nodes)
	}
	want, err := c.FileGraph(t.Context(), id, FileFilter{Limit: 9})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g.Edges, want.Edges) {
		t.Errorf("edges differ from the files view:\n got  %+v\n want %+v", g.Edges, want.Edges)
	}

	// Kinds mix, and the ends of a relationship are found even if only it is returned.
	r = run(`MATCH (r:Repo {id: $repo}), (:Function {repo: $repo})-[c:CALLS]->(), (:Package {repo: $repo})-[d:DEPENDS_ON]->(), (f:File {repo: $repo, path: 'a.go'})-[e:DEFINES]->()
		RETURN r, f, {c: c, d: d} AS links, e`, nil, testLimits)
	kinds := ""
	for _, n := range r.Graph.Nodes {
		kinds += n.ID + " "
	}
	if kinds != "file:a.go function:a.go#run@1:1 function:b.go#help@1:1 package:go:app package:go:lib " || len(r.Graph.Edges) != 3 {
		t.Errorf("mixed graph: %s, %+v", kinds, r.Graph.Edges)
	}
	for _, e := range r.Graph.Edges {
		switch e.Kind {
		case "calls":
			if e.Confidence != "import" || e.Count != 2 || e.Line != 3 || e.Candidates != 1 {
				t.Errorf("call %+v", e)
			}
		case "depends_on":
			if e.Weight != 3 || e.Files != 2 || e.Source != "package:go:app" {
				t.Errorf("dependency %+v", e)
			}
		case "defines":
		default:
			t.Errorf("edge %+v", e)
		}
	}

	// Limits
	if r = run(`UNWIND range(1, 1000000) AS x RETURN x`, nil, testLimits); len(r.Rows) != 10 || !r.Stats.Truncated {
		t.Errorf("row limit: %d rows, truncated %v", len(r.Rows), r.Stats.Truncated)
	}
	if r = run(`UNWIND range(1, 10) AS x RETURN x`, nil, testLimits); len(r.Rows) != 10 || r.Stats.Truncated {
		t.Errorf("exactly at the limit: %d rows, truncated %v", len(r.Rows), r.Stats.Truncated)
	}
	if r = run(`UNWIND range(1, 9) AS x RETURN range(1, 1000) AS list`, nil, QueryLimits{5 * time.Second, 10, 10_000}); len(r.Rows) != 2 || !r.Stats.Truncated {
		t.Errorf("size limit: %d rows, truncated %v", len(r.Rows), r.Stats.Truncated)
	}
	if r = run(`UNWIND $list AS x RETURN x LIMIT $n`, map[string]any{"list": []any{json.Number("1"), json.Number("1.5")}, "n": json.Number("2")}, testLimits); r.Rows[0][0] != int64(1) || r.Rows[1][0] != 1.5 {
		t.Errorf("params: %v", r.Rows)
	}
	start := time.Now()
	_, err = c.RunReadOnly(t.Context(), id, `UNWIND range(1, 1000000000) AS a UNWIND range(1, 1000) AS b RETURN sum(a * b)`, nil, QueryLimits{time.Second, 10, 1000})
	var q *QueryError
	if !errors.As(err, &q) || !strings.Contains(q.Message, "stopped after 1s") || time.Since(start) > 5*time.Second {
		t.Errorf("timeout: %v after %v", err, time.Since(start))
	}

	// Errors
	for _, tt := range []struct {
		query, message string
		line, column   int
	}{
		{"MATCH (n)\nRETRUN n", "Invalid input", 2, 1},
		{"RETURN x", "Variable `x` not defined", 1, 8},
		{"RETURN $missing", "missing", 0, 0},
		{"RETURN 1/0", "/ by zero", 0, 0},
		{"MATCH (n)\n SET n.x = 1", "SET is not allowed", 2, 2},
	} {
		_, err := c.RunReadOnly(t.Context(), id, tt.query, nil, testLimits)
		if !errors.As(err, &q) || !strings.Contains(q.Message, tt.message) || q.Line != tt.line || q.Column != tt.column || strings.Contains(q.Message, "\n") {
			t.Errorf("%q: got %+v (%v)", tt.query, q, err)
		}
	}
	down, err := New("bolt://127.0.0.1:1", "neo4j", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := down.RunReadOnly(t.Context(), id, "RETURN 1", nil, QueryLimits{time.Second, 1, 1000}); !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "127.0.0.1") {
		t.Errorf("without a database: %v", err)
	}
}

// Neo4j itself must refuse writes in the transactions that RunReadOnly uses, for
// when the check of the query misses something.
func TestDatabaseRefusesWrites(t *testing.T) {
	c := testClient(t)
	id := smallRepo(t, c)
	params := func() map[string]any { return map[string]any{"repo": id} }
	for _, query := range []string{
		`CREATE (n:File {repo: $repo, path: 'evil'}) RETURN n`,
		`MERGE (n:File {repo: $repo, path: 'evil'}) RETURN n`,
		`MATCH (n:File {repo: $repo}) SET n.loc = 666`,
		`MATCH (n:File {repo: $repo}) REMOVE n.loc`,
		`MATCH (n:File {repo: $repo}) DETACH DELETE n`,
		`MATCH (n:File {repo: $repo}) CALL (n) { CREATE (:File {repo: $repo, path: 'evil'}) } RETURN n`,
		`MATCH (n:File {repo: $repo}) CALL (n) { DETACH DELETE n } IN TRANSACTIONS`,
		`MATCH (n:File {repo: $repo}) FOREACH (x IN [1] | SET n.loc = 666)`,
		`CREATE INDEX evil FOR (n:Evil) ON (n.x)`,
		`CREATE CONSTRAINT evil FOR (n:Evil) REQUIRE n.x IS UNIQUE`,
		`DROP INDEX file_repo`,
		`DROP CONSTRAINT file_key`,
		`CALL apoc.create.node(['File'], {repo: $repo, path: 'evil'})`,
		`MATCH (n:File {repo: $repo}) CALL apoc.create.setProperty(n, 'loc', 666) YIELD node RETURN node`,
		`MATCH (n:File {repo: $repo}) WITH collect(n) AS ns CALL apoc.nodes.delete(ns, 10) YIELD value RETURN value`,
		`CALL apoc.cypher.doIt("CREATE (n:File {repo: '` + id + `', path: 'evil'})", {})`,
		`CALL apoc.cypher.run("CREATE (n:File {repo: '` + id + `', path: 'evil'}) RETURN n", {})`,
		`RETURN apoc.cypher.runFirstColumnSingle("CREATE (n:File {repo: '` + id + `', path: 'evil'}) RETURN n", {}) AS n`,
		`CALL db.createLabel('Evil')`,
	} {
		_, _, err := c.runInReadTransaction(t.Context(), query, params(), testLimits)
		if err == nil {
			t.Errorf("ran without error: %s", query)
			continue
		}
		t.Logf("%-60.60s  %.110s", query, strings.ReplaceAll(err.Error(), "\n", " "))
	}
	g, err := c.FileGraph(t.Context(), id, FileFilter{Limit: 9})
	if err != nil {
		t.Fatal(err)
	}
	loc := 0
	for _, n := range g.Nodes {
		loc += n.LOC
	}
	if len(g.Nodes) != 3 || len(g.Edges) != 2 || loc != 16 {
		t.Errorf("the repo has changed: %+v", g)
	}
	records, err := c.read(t.Context(), `SHOW INDEXES YIELD name WHERE name IN ['evil', 'file_repo', 'file_key'] RETURN name ORDER BY name`, nil)
	if err != nil || len(records) != 2 {
		t.Errorf("indexes have changed: %v, %v", records, err)
	}
}

// Neo4j does not take LOAD CSV for a write, so in a read transaction only the
// check of queries stops it, or else the settings in docker-compose.yml. Those
// are tested with the check bypassed, and also keep APOC from loading what could
// reach files, addresses or other queries.
func TestDatabaseCannotReachOut(t *testing.T) {
	c := testClient(t)
	const byNetwork, byFile, unknown = "cypher_ip_blocklist", "allow_csv_import_from_file_urls", "There is no procedure"
	for query, reason := range map[string]string{
		`LOAD CSV FROM 'http://127.0.0.1:7474/' AS line RETURN line`: byNetwork,
		`LOAD CSV FROM 'http://[::1]:7474/' AS line RETURN line`:     byNetwork,
		`LOAD CSV FROM 'ftp://127.0.0.1/x' AS line RETURN line`:      byNetwork,
		`LOAD CSV FROM 'file:///etc/passwd' AS line RETURN line`:     byFile,
		`CALL apoc.load.json('http://127.0.0.1:7474/')`:              unknown,
		`CALL apoc.load.xml('file:///etc/passwd')`:                   unknown,
		`CALL apoc.import.csv([], [], {})`:                           unknown,
		`CALL apoc.export.csv.all('x', {})`:                          unknown,
		`CALL apoc.cypher.run('RETURN 1', {})`:                       unknown,
		`CALL apoc.periodic.iterate('RETURN 1', 'RETURN 1', {})`:     unknown,
	} {
		if _, _, err := c.runInReadTransaction(t.Context(), query, nil, testLimits); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s\n got %v, want %s. Is the database set up like in docker-compose.yml?", query, err, reason)
		}
		if _, err := c.RunReadOnly(t.Context(), "", query, nil, testLimits); err == nil || !strings.Contains(err.Error(), "allowed") {
			t.Errorf("%s passes the check: %v", query, err)
		}
	}
}

func TestJSONValue(t *testing.T) {
	day := time.Date(2026, 3, 4, 5, 6, 7, 80_000_000, time.UTC)
	file := dbtype.Node{ElementId: "1", Labels: []string{"File"}, Props: map[string]any{"path": "a.go", "loc": int64(3), "at": day}}
	call := dbtype.Node{ElementId: "2", Labels: []string{"Function"}, Props: map[string]any{"id": "a.go#f@1:1"}}
	for _, tt := range []struct {
		value any
		want  string
	}{
		{nil, `null`}, {true, `true`}, {int64(42), `42`}, {int64(1) << 60, `"1152921504606846976"`}, {1.5, `1.5`}, {math.NaN(), `"NaN"`}, {math.Inf(-1), `"-Inf"`},
		{[]any{int64(1), "a", []any{}}, `[1,"a",[]]`},
		{day, `"2026-03-04T05:06:07.08Z"`}, {dbtype.Date(day), `"2026-03-04"`}, {dbtype.LocalDateTime(day), `"2026-03-04T05:06:07.08"`}, {dbtype.LocalTime(day), `"05:06:07.08"`},
		{dbtype.Duration{Months: 14, Days: 3, Seconds: 65}, `"P1Y2M3DT1M5S"`},
		{file, `{"_node":"file:a.go","labels":["File"],"props":{"at":"2026-03-04T05:06:07.08Z","loc":3,"path":"a.go"}}`},
		{dbtype.Node{Labels: []string{"Package"}, Props: map[string]any{"language": "go", "name": "x/y"}}, `{"_node":"package:go:x/y","labels":["Package"],"props":{"language":"go","name":"x/y"}}`},
		{dbtype.Node{Labels: []string{"Repo"}, Props: map[string]any{"id": "r"}}, `{"_node":"","labels":["Repo"],"props":{"id":"r"}}`},
		{dbtype.Relationship{Type: "CALLS", Props: map[string]any{"count": int64(2)}}, `{"_rel":"CALLS","props":{"count":2}}`},
		{dbtype.Path{Nodes: []dbtype.Node{file, call}, Relationships: []dbtype.Relationship{{Type: "DEFINES", StartElementId: "2", EndElementId: "1"}}},
			`{"_path":[{"_node":"file:a.go","labels":["File"],"props":{"at":"2026-03-04T05:06:07.08Z","loc":3,"path":"a.go"}},{"_rel":"DEFINES","props":{},"reversed":true},{"_node":"function:a.go#f@1:1","labels":["Function"],"props":{"id":"a.go#f@1:1"}}]}`},
	} {
		got, err := json.Marshal(jsonValue(tt.value))
		if err != nil || string(got) != tt.want {
			t.Errorf("%#v\n got  %s, %v\n want %s", tt.value, got, err, tt.want)
		}
	}
}

func TestReadSchema(t *testing.T) {
	c := testClient(t)
	smallRepo(t, c)
	s, err := c.ReadSchema(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range s.Relationships {
		if r.Name == "CALLS" {
			if !reflect.DeepEqual(r.Patterns, [][2]string{{"Function", "Function"}}) || len(r.Properties) != 4 || r.Properties[0] != (SchemaProperty{"candidates", "Long"}) {
				t.Errorf("CALLS: %+v", r)
			}
			return
		}
	}
	t.Errorf("no CALLS in %+v", s)
}

// Every procedure that the check lets through must be one that Neo4j calls read-only.
func TestAllowedProceduresOnlyRead(t *testing.T) {
	c := testClient(t)
	records, err := c.read(t.Context(), `SHOW PROCEDURES YIELD name, mode RETURN name, mode ORDER BY name`, nil)
	if err != nil {
		t.Fatal(err)
	}
	allowed := 0
	for _, rec := range records {
		name, mode := get[string](rec, "name"), get[string](rec, "mode")
		if _, err := cypher.CheckReadOnly("CALL " + name + "()"); err != nil {
			continue
		}
		allowed++
		if mode != "READ" && mode != "DEFAULT" { // DEFAULT: does not touch the graph, or only reads it
			t.Errorf("%s is allowed and has mode %s", name, mode)
		}
	}
	if allowed < 20 {
		t.Errorf("only %d of %d procedures are allowed", allowed, len(records))
	}
	t.Logf("%d of %d procedures are allowed", allowed, len(records))
}
