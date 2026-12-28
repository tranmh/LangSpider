package graph

import (
	"context"
	"fmt"
	"slices"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

// confidenceLevels orders the values of CALLS.confidence, surest first; see
// resolve.Confidence.
var confidenceLevels = []string{"exact", "import", "name"}

// ValidConfidence reports whether s is a confidence of calls.
func ValidConfidence(s string) bool { return slices.Contains(confidenceLevels, s) }

// confidences returns the values that are at least as sure as min, all if it is
// empty.
func confidences(min string) []string {
	if i := slices.Index(confidenceLevels, min); i >= 0 {
		return confidenceLevels[:i+1]
	}
	return confidenceLevels
}

// CallFilter selects functions. Empty fields match everything.
type CallFilter struct {
	Languages  []string // any of these
	PathPrefix string
	File       string // path
	// Package is the name of an internal package, and PackageLanguages those of
	// its ecosystem.
	Package          string
	PackageLanguages []string
	MinConfidence    string // least confidence of the calls
	Limit            int    // maximum number of nodes
}

// callFilter is formatted with the name of the function variable.
const callFilter = `(size($languages) = 0 OR %[1]s.language IN $languages) AND %[1]s.file STARTS WITH $prefix
	AND ($file = '' OR %[1]s.file = $file)
	AND ($package = '' OR %[1]s.package = $package AND (size($packageLanguages) = 0 OR %[1]s.language IN $packageLanguages))`

// CallGraph returns the call graph. If more functions match than the limit
// allows, those with the highest degree are kept.
func (c *Client) CallGraph(ctx context.Context, repo string, filter CallFilter) (*Graph, error) {
	params := map[string]any{
		"repo": repo, "languages": filter.Languages, "prefix": filter.PathPrefix, "file": filter.File,
		"package": filter.Package, "packageLanguages": filter.PackageLanguages,
		"confidences": confidences(filter.MinConfidence), "limit": filter.Limit,
	}
	for _, list := range []string{"languages", "packageLanguages"} {
		if params[list].([]string) == nil {
			params[list] = []string{} // size(null) is null
		}
	}
	from, to := fmt.Sprintf(callFilter, "n"), fmt.Sprintf(callFilter, "m")
	totals, err := c.read(ctx, `
		MATCH (r:Repo {id: $repo})
		RETURN
			COUNT { MATCH (n:Function {repo: $repo}) WHERE `+from+` } AS nodes,
			COUNT { MATCH (n:Function {repo: $repo})-[e:CALLS]->(m:Function)
				WHERE e.confidence IN $confidences AND `+from+` AND `+to+` } AS edges`, params)
	if err != nil {
		return nil, fmt.Errorf("count call graph: %w", err)
	}
	if len(totals) == 0 {
		return nil, ErrNotFound
	}
	g := &Graph{Total: Total{Nodes: int(get[int64](totals[0], "nodes")), Edges: int(get[int64](totals[0], "edges"))}}
	if g.Nodes, err = functionKind.nodes(ctx, c, from, params); err != nil {
		return nil, err
	}
	g.Truncated = len(g.Nodes) < g.Total.Nodes
	g.Edges, err = functionKind.edges(ctx, c, g.Nodes, params)
	return g, err
}

// functionDegrees extends a query for functions n; the calls that count are
// those in $confidences.
const functionDegrees = `
	WITH *, COUNT { (n)<-[e:CALLS]-() WHERE e.confidence IN $confidences } AS inDegree,
	     COUNT { (n)-[e:CALLS]->() WHERE e.confidence IN $confidences } AS outDegree`

const symbolColumns = `
	n.id AS id, n.name AS name, n.qualifiedName AS qualifiedName, n.kind AS kind, n.file AS file, n.package AS package,
	n.language AS language, n.startLine AS startLine, n.endLine AS endLine`

const functionColumns = symbolColumns + `, n.type AS type, n.loc AS loc, n.externalCalls AS externalCalls, inDegree, outDegree`

func functionNodes(ctx context.Context, c *Client, where string, params map[string]any) ([]Node, error) {
	return c.functions(ctx, `MATCH (n:Function {repo: $repo}) WHERE `+where+functionDegrees+`
		ORDER BY inDegree + outDegree DESC, n.id
		LIMIT $limit
		RETURN `+functionColumns, params)
}

func (c *Client) functions(ctx context.Context, query string, params map[string]any) ([]Node, error) {
	records, err := c.read(ctx, query, params)
	if err != nil {
		return nil, fmt.Errorf("read functions: %w", err)
	}
	nodes := make([]Node, 0, len(records))
	for _, rec := range records {
		nodes = append(nodes, functionNode(rec))
	}
	return nodes, nil
}

func functionNode(rec *neo4j.Record) Node {
	n := symbolNode(rec, kindFunction)
	n.FunctionKind = get[string](rec, "kind")
	n.LOC = int(get[int64](rec, "loc"))
	n.ExternalCalls = int(get[int64](rec, "externalCalls"))
	if t := get[string](rec, "type"); t != "" {
		n.Type = kindType + ":" + t
	}
	return n
}

func symbolNode(rec *neo4j.Record, kind string) Node {
	file := get[string](rec, "file")
	return Node{
		ID: kind + ":" + get[string](rec, "id"), Label: get[string](rec, "name"), Kind: kind,
		Language: get[string](rec, "language"), Path: file, File: file, Package: get[string](rec, "package"),
		QualifiedName: get[string](rec, "qualifiedName"),
		StartLine:     int(get[int64](rec, "startLine")), EndLine: int(get[int64](rec, "endLine")),
		InDegree: int(get[int64](rec, "inDegree")), OutDegree: int(get[int64](rec, "outDegree")),
	}
}

func typeNodes(ctx context.Context, c *Client, where string, params map[string]any) ([]Node, error) {
	return c.types(ctx, `MATCH (n:Type {repo: $repo}) WHERE `+where, `
		ORDER BY inDegree + outDegree DESC, n.id LIMIT $limit`, params)
}

// types reads the types n of a query.
func (c *Client) types(ctx context.Context, match, order string, params map[string]any) ([]Node, error) {
	records, err := c.read(ctx, match+`
		WITH DISTINCT n, COUNT { (n)<-[:EXTENDS|IMPLEMENTS]-() } AS inDegree, COUNT { (n)-[:EXTENDS|IMPLEMENTS]->() } AS outDegree
		`+order+`
		RETURN `+symbolColumns+`, inDegree, outDegree`, params)
	if err != nil {
		return nil, fmt.Errorf("read types: %w", err)
	}
	nodes := make([]Node, 0, len(records))
	for _, rec := range records {
		n := symbolNode(rec, kindType)
		n.TypeKind = get[string](rec, "kind")
		n.LOC = n.EndLine - n.StartLine + 1
		nodes = append(nodes, n)
	}
	return nodes, nil
}

// keysOf returns the node ids without their kind.
func keysOf(nodes []Node) []string {
	keys := make([]string, len(nodes))
	for i, n := range nodes {
		keys[i] = n.ID[len(n.Kind)+1:]
	}
	return keys
}

func callsAmong(ctx context.Context, c *Client, nodes []Node, params map[string]any) ([]Edge, error) {
	records, err := c.read(ctx, `
		UNWIND $ids AS id
		MATCH (a:Function {repo: $repo, id: id})-[e:CALLS]->(b:Function)
		WHERE e.confidence IN $confidences AND b.id IN $ids
		RETURN a.id AS source, b.id AS target, e.count AS count, e.line AS line, e.confidence AS confidence, e.candidates AS candidates
		ORDER BY source, target`, map[string]any{"repo": params["repo"], "confidences": params["confidences"], "ids": keysOf(nodes)})
	if err != nil {
		return nil, fmt.Errorf("read calls: %w", err)
	}
	edges := make([]Edge, 0, len(records))
	for _, rec := range records {
		source, target := kindFunction+":"+get[string](rec, "source"), kindFunction+":"+get[string](rec, "target")
		edges = append(edges, Edge{
			ID: "calls:" + source + "->" + target, Source: source, Target: target, Kind: "calls",
			Count: int(get[int64](rec, "count")), Line: int(get[int64](rec, "line")),
			Confidence: get[string](rec, "confidence"), Candidates: int(get[int64](rec, "candidates")),
		})
	}
	return edges, nil
}

func inheritanceAmong(ctx context.Context, c *Client, nodes []Node, params map[string]any) ([]Edge, error) {
	records, err := c.read(ctx, `
		UNWIND $ids AS id
		MATCH (a:Type {repo: $repo, id: id})-[e:EXTENDS|IMPLEMENTS]->(b:Type)
		WHERE b.id IN $ids
		RETURN a.id AS source, b.id AS target, toLower(type(e)) AS kind
		ORDER BY source, target`, map[string]any{"repo": params["repo"], "ids": keysOf(nodes)})
	if err != nil {
		return nil, fmt.Errorf("read base types: %w", err)
	}
	edges := make([]Edge, 0, len(records))
	for _, rec := range records {
		source, target, kind := kindType+":"+get[string](rec, "source"), kindType+":"+get[string](rec, "target"), get[string](rec, "kind")
		edges = append(edges, Edge{ID: kind + ":" + source + "->" + target, Source: source, Target: target, Kind: kind})
	}
	return edges, nil
}

// fileSymbols adds what the file $key defines and calls.
func (c *Client) fileSymbols(ctx context.Context, params map[string]any, d *Details) (err error) {
	const defined = `MATCH (:File {repo: $repo, path: $key})-[:DEFINES]->`
	if d.Functions, err = c.functions(ctx, defined+`(n:Function)`+functionDegrees+`
		ORDER BY n.startLine, n.id
		RETURN `+functionColumns, params); err != nil {
		return err
	}
	if d.Types, err = c.types(ctx, defined+`(n:Type)`, `ORDER BY n.startLine, n.id`, params); err != nil {
		return err
	}
	counts, err := c.read(ctx, `MATCH (f:File {repo: $repo, path: $key}) RETURN `+callCounts, params)
	if err != nil {
		return fmt.Errorf("read calls of file: %w", err)
	}
	d.Calls = readCallCounts(counts)
	return nil
}

func (c *Client) functionDetails(ctx context.Context, params map[string]any, d *Details) error {
	params["calls"] = maxDetailCalls
	for _, side := range []struct {
		pattern string
		calls   *[]CalledNode
	}{
		{`<-[call:CALLS]-(n:Function)`, &d.Callers},
		{`-[call:CALLS]->(n:Function)`, &d.Callees},
	} {
		records, err := c.read(ctx, `
			MATCH (f:Function {repo: $repo, id: $key})`+side.pattern+functionDegrees+`
			ORDER BY CASE call.confidence WHEN 'exact' THEN 0 WHEN 'import' THEN 1 ELSE 2 END, call.count DESC, n.name, n.id
			LIMIT $calls
			RETURN `+functionColumns+`, call.count AS count, call.line AS line, call.confidence AS confidence, call.candidates AS candidates`, params)
		if err != nil {
			return fmt.Errorf("read calls of function: %w", err)
		}
		for _, rec := range records {
			*side.calls = append(*side.calls, CalledNode{
				Node: functionNode(rec), Count: int(get[int64](rec, "count")), Line: int(get[int64](rec, "line")),
				Confidence: get[string](rec, "confidence"), Candidates: int(get[int64](rec, "candidates")),
			})
		}
	}
	// The details consider calls of any confidence, and so do these degrees.
	d.TotalCallers, d.TotalCallees = d.Node.InDegree, d.Node.OutDegree
	types, err := c.types(ctx, `MATCH (n:Type)-[:HAS_METHOD]->(:Function {repo: $repo, id: $key})`, ``, params)
	if len(types) > 0 {
		d.Type = &types[0]
	}
	return err
}

func (c *Client) typeDetails(ctx context.Context, params map[string]any, d *Details) (err error) {
	const t = `MATCH (:Type {repo: $repo, id: $key})`
	if d.Functions, err = c.functions(ctx, t+`-[:HAS_METHOD]->(n:Function)`+functionDegrees+`
		ORDER BY n.file, n.startLine, n.id
		RETURN `+functionColumns, params); err != nil {
		return err
	}
	if d.Bases, err = c.types(ctx, t+`-[:EXTENDS|IMPLEMENTS]->(n:Type)`, `ORDER BY n.name, n.id`, params); err != nil {
		return err
	}
	d.Subtypes, err = c.types(ctx, t+`<-[:EXTENDS|IMPLEMENTS]-(n:Type)`, `ORDER BY n.name, n.id`, params)
	return err
}

// callCounts sums up the call sites of files f.
const callCounts = `sum(f.callsExact) AS exact, sum(f.callsImport) AS import, sum(f.callsName) AS name,
	sum(f.callsExternal) AS external, sum(f.callsUnresolved) AS unresolved`

func readCallCounts(records []*neo4j.Record) *CallCounts {
	if len(records) == 0 {
		return &CallCounts{}
	}
	n := func(key string) int { return int(get[int64](records[0], key)) }
	return &CallCounts{n("exact"), n("import"), n("name"), n("external"), n("unresolved")}
}

// CallEdgeCounts counts the CALLS relationships of a repo by confidence.
type CallEdgeCounts struct {
	Exact  int `json:"exact"`
	Import int `json:"import"`
	Name   int `json:"name"`
}

// callStats fills in the call part of s.
func (c *Client) callStats(ctx context.Context, repo string, s *Stats) error {
	params := map[string]any{"repo": repo}
	records, err := c.read(ctx, `
		RETURN COUNT { (:Function {repo: $repo}) } AS functions, COUNT { (:Type {repo: $repo}) } AS types,
		       COLLECT {
		           MATCH (:Function {repo: $repo})-[e:CALLS]->()
		           WITH e.confidence AS confidence, count(*) AS n
		           RETURN {confidence: confidence, n: n}
		       } AS edges`, params)
	if err != nil {
		return fmt.Errorf("read function stats: %w", err)
	}
	s.Functions, s.Types = int(get[int64](records[0], "functions")), int(get[int64](records[0], "types"))
	for _, item := range get[[]any](records[0], "edges") {
		m, _ := item.(map[string]any)
		n, _ := m["n"].(int64)
		switch m["confidence"] {
		case "exact":
			s.CallEdges.Exact = int(n)
		case "import":
			s.CallEdges.Import = int(n)
		case "name":
			s.CallEdges.Name = int(n)
		}
	}
	counts, err := c.read(ctx, `MATCH (f:File {repo: $repo}) RETURN `+callCounts, params)
	if err != nil {
		return fmt.Errorf("read call stats: %w", err)
	}
	s.CallSites = *readCallCounts(counts)
	return nil
}

// Search finds nodes of a kind ("file", "package", "function" or "type") whose
// name contains the text, ignoring case: first those with this very name, then
// those that start with it, those that contain it, and those that have it
// elsewhere, in the path or the qualified name. Among equals, short names and
// then well connected nodes come first.
func (c *Client) Search(ctx context.Context, repo, kind, text string, limit int) ([]Node, error) {
	k, ok := nodeKinds[kind]
	if !ok {
		return nil, fmt.Errorf("unknown kind %q", kind)
	}
	params := map[string]any{"repo": repo, "text": text, "limit": limit, "confidences": confidences("")}
	records, err := c.read(ctx, `
		OPTIONAL MATCH (r:Repo {id: $repo})
		WITH r, toLower($text) AS text
		OPTIONAL MATCH (n:`+k.label+` {repo: r.id}) WHERE toLower(`+k.text+`) CONTAINS text
		WITH r, n, text, toLower(`+k.title+`) AS title
		WITH r, n, CASE WHEN title = text THEN 0 WHEN title STARTS WITH text THEN 1 WHEN title CONTAINS text THEN 2 ELSE 3 END AS rank, title
		ORDER BY rank, size(title), COUNT { (n)--() } DESC, `+k.key+`
		LIMIT $limit
		RETURN r IS NOT NULL AS found, `+k.key+` AS key`, params)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	keys := []string{}
	for _, rec := range records {
		if !get[bool](rec, "found") {
			return nil, ErrNotFound
		}
		if key := get[string](rec, "key"); key != "" {
			keys = append(keys, key)
		}
	}
	params["keys"] = keys
	nodes, err := k.nodes(ctx, c, k.key+` IN $keys`, params)
	if err != nil {
		return nil, err
	}
	position := make(map[string]int, len(keys))
	for i, key := range keys {
		position[kind+":"+key] = i
	}
	slices.SortFunc(nodes, func(a, b Node) int { return position[a.ID] - position[b.ID] })
	return nodes, nil
}

// Kinds of nodes that Search knows.
var nodeKinds = map[string]nodeKind{
	kindFile: fileKind, kindPackage: packageKind, kindFunction: functionKind, kindType: typeKind,
}

// ValidKind reports whether there are nodes of a kind.
func ValidKind(kind string) bool {
	_, ok := nodeKinds[kind]
	return ok
}
