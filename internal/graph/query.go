package graph

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j/dbtype"

	"langspider/internal/cypher"
)

// QueryLimits bound what a query may cost.
type QueryLimits struct {
	Timeout time.Duration // enforced by Neo4j
	Rows    int
	Bytes   int // of the rows as JSON
}

// DefaultQueryLimits suit a person at a console.
var DefaultQueryLimits = QueryLimits{Timeout: 10 * time.Second, Rows: 1000, Bytes: 8 << 20}

const (
	maxResultNodes = 5000 // in QueryResult.Graph
	queryFetchSize = 100
)

// QueryResult is the outcome of a query that a user wrote. Rows hold values that
// encode to JSON: see jsonValue.
type QueryResult struct {
	Columns []string `json:"columns"`
	Rows    [][]any  `json:"rows"`
	// Graph holds all nodes and relationships of one repo that are anywhere in
	// the rows. It is truncated if there were too many, or some of other repos.
	Graph *Graph     `json:"graph"`
	Stats QueryStats `json:"stats"`
}

type QueryStats struct {
	Rows      int   `json:"rows"`
	Truncated bool  `json:"truncated"` // there were more rows
	MS        int64 `json:"ms"`
}

// QueryError says what is wrong with a query, in words for its author. Line and
// Column start at 1 and are zero if there is no position.
type QueryError struct {
	Message string
	Code    string // of Neo4j; empty if the query did not reach it
	Line    int
	Column  int
}

func (e *QueryError) Error() string { return e.Message }

// ErrUnavailable is returned when Neo4j cannot be reached.
var ErrUnavailable = errors.New("Neo4j is not reachable")

// RunReadOnly runs a query that nobody vouches for: one that a user typed or a
// language model wrote. It is the only way to do so. The query is checked by
// package cypher and then runs in a read transaction, in which Neo4j refuses all
// writes. $repo is bound to the repo, whose nodes Graph shows; without a repo it
// is that of the first node. What is wrong with the query is a *QueryError.
func (c *Client) RunReadOnly(ctx context.Context, repo, query string, params map[string]any, limits QueryLimits) (*QueryResult, error) {
	clean, err := cypher.CheckReadOnly(query)
	if err != nil {
		var refused *cypher.Error
		if errors.As(err, &refused) {
			return nil, &QueryError{Message: refused.Message, Line: refused.Line, Column: refused.Column}
		}
		return nil, err
	}
	bound := make(map[string]any, len(params)+1)
	for name, v := range params {
		bound[name] = paramValue(v)
	}
	if repo != "" {
		bound["repo"] = repo
	}
	start := time.Now()
	result, found, err := c.runInReadTransaction(ctx, clean, bound, limits)
	if err != nil {
		return nil, queryError(err, limits)
	}
	result.Stats = QueryStats{Rows: len(result.Rows), Truncated: result.Stats.Truncated, MS: time.Since(start).Milliseconds()}
	result.Graph, err = c.resultGraph(ctx, repo, found)
	return result, err
}

// runInReadTransaction runs a query as it is and collects its result up to the
// limits.
func (c *Client) runInReadTransaction(ctx context.Context, query string, params map[string]any, limits QueryLimits) (*QueryResult, *entities, error) {
	// Neo4j ends the transaction; this is for when it does not answer.
	ctx, cancel := context.WithTimeout(ctx, limits.Timeout+5*time.Second)
	defer cancel()
	session := c.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead, FetchSize: queryFetchSize})
	defer session.Close(context.WithoutCancel(ctx))
	tx, err := session.BeginTransaction(ctx, neo4j.WithTxTimeout(limits.Timeout))
	if err != nil {
		return nil, nil, err
	}
	defer tx.Close(context.WithoutCancel(ctx)) // rolls back
	records, err := tx.Run(ctx, query, params)
	if err != nil {
		return nil, nil, err
	}
	result := &QueryResult{Rows: [][]any{}}
	if result.Columns, err = records.Keys(); err != nil {
		return nil, nil, err
	}
	if result.Columns == nil {
		result.Columns = []string{}
	}
	found := newEntities()
	size := 0
	for records.Next(ctx) {
		values := records.Record().Values
		row := make([]any, len(values))
		for i, v := range values {
			row[i] = jsonValue(v)
		}
		data, err := json.Marshal(row)
		if err != nil {
			return nil, nil, fmt.Errorf("encode row: %w", err)
		}
		if size += len(data); len(result.Rows) == limits.Rows || size > limits.Bytes {
			result.Stats.Truncated = true
			return result, found, found.complete(ctx, c)
		}
		for _, v := range values {
			found.collect(v)
		}
		result.Rows = append(result.Rows, row)
	}
	if err := records.Err(); err != nil {
		return nil, nil, err
	}
	return result, found, found.complete(ctx, c)
}

// paramValue turns the numbers of a JSON body, which must be decoded with
// UseNumber, into integers where possible: LIMIT takes nothing else.
func paramValue(v any) any {
	switch v := v.(type) {
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
		f, _ := v.Float64()
		return f
	case []any:
		for i := range v {
			v[i] = paramValue(v[i])
		}
	case map[string]any:
		for key := range v {
			v[key] = paramValue(v[key])
		}
	}
	return v
}

var (
	errorPosition = regexp.MustCompile(`\(line (\d+), column (\d+) \(offset: \d+\)\)`)
	failedCall    = regexp.MustCompile("^Failed to invoke (?:procedure|function) `([^`]+)`: Caused by: (?:[\\w.$]+(?:Exception|Error): )?")
)

// queryError puts an error of Neo4j in a form that the author of the query can
// use. Everything else is logged and not shown, as it may name hosts and users.
func queryError(err error, limits QueryLimits) error {
	var e *neo4j.Neo4jError
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &e) && strings.Contains(e.Code, "TransactionTimedOut"):
		code := ""
		if e != nil {
			code = e.Code
		}
		return &QueryError{Message: fmt.Sprintf("The query was stopped after %v. Give it a LIMIT, a shorter path or a more exact start.", limits.Timeout), Code: code}
	case e == nil, strings.HasPrefix(e.Code, "Neo.ClientError.Security."):
		log.Printf("run query: %v", err)
		return ErrUnavailable
	}
	q := &QueryError{Message: e.Msg, Code: e.Code}
	if at := errorPosition.FindStringSubmatchIndex(e.Msg); at != nil {
		q.Line, _ = strconv.Atoi(e.Msg[at[2]:at[3]])
		q.Column, _ = strconv.Atoi(e.Msg[at[4]:at[5]])
		q.Message = e.Msg[:at[0]] // the query and a marker follow
	}
	q.Message = strings.TrimSpace(failedCall.ReplaceAllString(q.Message, "$1: "))
	return q
}

const maxExactInteger = 1<<53 - 1 // in JavaScript

// jsonValue converts a value of Neo4j so that it can be encoded as JSON:
//
//	node          {"_node": <node id or "">, "labels": [...], "props": {...}}
//	relationship  {"_rel": <type>, "props": {...}}
//	path          {"_path": [node, relationship, node, ...]}, each relationship
//	              with "reversed": true if it points to the node before it
//	dates, times  strings in ISO 8601
//	integers      numbers, or strings where JavaScript would round them
func jsonValue(v any) any {
	switch v := v.(type) {
	case int64:
		if v > maxExactInteger || v < -maxExactInteger {
			return strconv.FormatInt(v, 10)
		}
		return v
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Sprint(v)
		}
		return v
	case nil, bool, string, []byte:
		return v
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = jsonValue(v[i])
		}
		return out
	case map[string]any:
		return jsonMap(v)
	case dbtype.Node:
		return NodeValue{nodeIDOf(v), v.Labels, jsonMap(v.Props)}
	case dbtype.Relationship:
		return relationshipValue(v, false)
	case dbtype.Path:
		steps := []any{}
		for i, n := range v.Nodes {
			if i > 0 && i <= len(v.Relationships) {
				r := v.Relationships[i-1]
				steps = append(steps, relationshipValue(r, r.EndElementId != n.ElementId))
			}
			steps = append(steps, jsonValue(n))
		}
		return map[string]any{"_path": steps}
	case time.Time:
		return v.Format(time.RFC3339Nano)
	case fmt.Stringer: // the other times, durations and points
		return v.String()
	default:
		return fmt.Sprint(v)
	}
}

func jsonMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for key, v := range m {
		out[key] = jsonValue(v)
	}
	return out
}

// NodeValue is a node in a table cell.
type NodeValue struct {
	ID     string         `json:"_node"` // a Node.ID; empty for a Repo
	Labels []string       `json:"labels"`
	Props  map[string]any `json:"props"`
}

func relationshipValue(r dbtype.Relationship, reversed bool) map[string]any {
	out := map[string]any{"_rel": r.Type, "props": jsonMap(r.Props)}
	if reversed {
		out["reversed"] = true
	}
	return out
}

// Value returns the node as a cell, like the one of a query that returns it but
// with only the properties that identify it.
func (n *Node) Value() NodeValue {
	v := NodeValue{ID: n.ID, Labels: []string{nodeKinds[n.Kind].label}, Props: map[string]any{"language": n.Language}}
	switch n.Kind {
	case kindFile:
		v.Props["path"] = n.Path
	case kindPackage:
		v.Props["name"], v.Props["kind"], v.Props["builtin"] = n.Label, "internal", n.Builtin
		if n.External {
			v.Props["kind"] = "external"
		}
	default:
		v.Props["name"], v.Props["qualifiedName"], v.Props["file"] = n.Label, n.QualifiedName, n.File
		v.Props["kind"], v.Props["startLine"] = n.FunctionKind+n.TypeKind, n.StartLine
	}
	return v
}

// nodeIDOf returns the Node.ID of a node, or nothing if it is of no known kind.
func nodeIDOf(n dbtype.Node) string {
	prop := func(name string) string {
		s, _ := n.Props[name].(string)
		return s
	}
	for _, label := range n.Labels {
		switch label {
		case fileKind.label:
			return fileNodeID(prop("path"))
		case packageKind.label:
			return packageNodeID(prop("language"), prop("name"))
		case functionKind.label:
			return kindFunction + ":" + prop("id")
		case typeKind.label:
			return kindType + ":" + prop("id")
		}
	}
	return ""
}

// entities are the nodes and relationships in a result, by element id.
type entities struct {
	nodes         map[string]dbtype.Node
	order         []string // of the nodes
	relationships map[string]dbtype.Relationship
	relOrder      []string
}

func newEntities() *entities {
	return &entities{nodes: map[string]dbtype.Node{}, relationships: map[string]dbtype.Relationship{}}
}

func (e *entities) collect(v any) {
	switch v := v.(type) {
	case dbtype.Node:
		if _, ok := e.nodes[v.ElementId]; !ok {
			e.nodes[v.ElementId] = v
			e.order = append(e.order, v.ElementId)
		}
	case dbtype.Relationship:
		if _, ok := e.relationships[v.ElementId]; !ok {
			e.relationships[v.ElementId] = v
			e.relOrder = append(e.relOrder, v.ElementId)
		}
	case dbtype.Path:
		for _, n := range v.Nodes {
			e.collect(n)
		}
		for _, r := range v.Relationships {
			e.collect(r)
		}
	case []any:
		for _, item := range v {
			e.collect(item)
		}
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(v)) {
			e.collect(v[key])
		}
	}
}

// complete adds the ends of relationships that were returned without them.
func (e *entities) complete(ctx context.Context, c *Client) error {
	missing := []string{}
	for _, id := range e.relOrder {
		r := e.relationships[id]
		for _, end := range []string{r.StartElementId, r.EndElementId} {
			if _, ok := e.nodes[end]; !ok {
				missing = append(missing, end)
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	records, err := c.read(ctx, `UNWIND $ids AS id MATCH (n) WHERE elementId(n) = id RETURN DISTINCT n`, map[string]any{"ids": missing})
	for _, rec := range records {
		e.collect(get[dbtype.Node](rec, "n"))
	}
	return err
}

func (c *Client) resultGraph(ctx context.Context, repo string, found *entities) (*Graph, error) {
	g := &Graph{Nodes: []Node{}, Edges: []Edge{}}
	ids := []string{}
	shown := map[string]string{} // node ids by element id
	for _, element := range found.order {
		n := found.nodes[element]
		id := nodeIDOf(n)
		if id == "" {
			continue
		}
		g.Total.Nodes++
		own, _ := n.Props["repo"].(string)
		if repo = cmp.Or(repo, own); own != repo || len(ids) == maxResultNodes {
			g.Truncated = true
			continue
		}
		ids = append(ids, id)
		shown[element] = id
	}
	var err error
	if g.Nodes, err = c.NodesByID(ctx, repo, ids, ""); err != nil {
		return nil, err
	}
	for _, element := range found.relOrder {
		r := found.relationships[element]
		source, target := shown[r.StartElementId], shown[r.EndElementId]
		if source != "" && target != "" {
			g.Edges = append(g.Edges, edgeOf(r, source, target))
		}
	}
	g.Total.Edges = len(g.Edges)
	return g, nil
}

// edgeOf converts any relationship; those that no view shows have only a kind.
func edgeOf(r dbtype.Relationship, source, target string) Edge {
	number := func(name string) int {
		n, _ := r.Props[name].(int64)
		return int(n)
	}
	text := func(name string) string {
		s, _ := r.Props[name].(string)
		return s
	}
	flag := func(name string) bool {
		b, _ := r.Props[name].(bool)
		return b
	}
	kind := strings.ToLower(r.Type)
	e := Edge{ID: kind + ":" + source + "->" + target, Source: source, Target: target, Kind: kind,
		Count: number("count"), Line: number("line"), Raw: text("raw"), TypeOnly: flag("typeOnly"), Ambiguous: flag("ambiguous"),
		Weight: number("weight"), Files: number("files"), Confidence: text("confidence"), Candidates: number("candidates")}
	if r.Type == fileKind.edge {
		e.ImportKind = text("kind")
	}
	return e
}

// NodesByID returns those of the nodes that exist, in the same order, whatever
// their kinds. The degrees of functions count calls of at least minConfidence.
func (c *Client) NodesByID(ctx context.Context, repo string, ids []string, minConfidence string) ([]Node, error) {
	keys := map[string][]string{}
	for _, id := range ids {
		if kind, key, ok := parseNodeID(id); ok {
			keys[kind.label] = append(keys[kind.label], key)
		}
	}
	byID := make(map[string]Node, len(ids))
	for _, kind := range nodeKinds {
		if len(keys[kind.label]) == 0 {
			continue
		}
		nodes, err := kind.nodes(ctx, c, kind.key+` IN $keys`, map[string]any{
			"repo": repo, "keys": keys[kind.label], "limit": len(ids), "confidences": confidences(minConfidence),
		})
		if err != nil {
			return nil, err
		}
		for _, n := range nodes {
			byID[n.ID] = n
		}
	}
	nodes := make([]Node, 0, len(ids))
	for _, id := range ids {
		if n, ok := byID[id]; ok {
			nodes = append(nodes, n)
			delete(byID, id) // the ids may have duplicates
		}
	}
	return nodes, nil
}

// Subgraph returns nodes of one kind and all edges among them.
func (c *Client) Subgraph(ctx context.Context, repo string, ids []string, minConfidence string) (*Graph, error) {
	g := &Graph{Nodes: []Node{}, Edges: []Edge{}}
	if len(ids) == 0 {
		return g, nil
	}
	var err error
	if g.Nodes, err = c.NodesByID(ctx, repo, ids, minConfidence); err != nil {
		return nil, err
	}
	kind, _, _ := parseNodeID(ids[0])
	if g.Edges, err = kind.edges(ctx, c, g.Nodes, map[string]any{"repo": repo, "confidences": confidences(minConfidence)}); err != nil {
		return nil, err
	}
	g.Total = Total{len(g.Nodes), len(g.Edges)}
	return g, nil
}

// Schema describes what is in the database, for people who write queries.
type Schema struct {
	Nodes         []SchemaEntry        `json:"nodes"`
	Relationships []SchemaRelationship `json:"relationships"`
}

type SchemaEntry struct {
	Name       string           `json:"name"`
	Properties []SchemaProperty `json:"properties"`
}

type SchemaProperty struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type SchemaRelationship struct {
	SchemaEntry
	Patterns [][2]string `json:"patterns"` // the labels it goes from and to
}

// ReadSchema looks at the whole database, which takes a moment.
func (c *Client) ReadSchema(ctx context.Context) (*Schema, error) {
	s := &Schema{Nodes: []SchemaEntry{}, Relationships: []SchemaRelationship{}}
	nodes, err := c.read(ctx, `
		CALL db.schema.nodeTypeProperties() YIELD nodeLabels, propertyName, propertyTypes
		WITH nodeLabels[0] AS name, propertyName, propertyTypes[0] AS type ORDER BY name, propertyName
		RETURN name, [p IN collect({name: propertyName, type: type}) WHERE p.name IS NOT NULL] AS properties ORDER BY name`, nil)
	if err != nil {
		return nil, fmt.Errorf("read schema of nodes: %w", err)
	}
	for _, rec := range nodes {
		s.Nodes = append(s.Nodes, schemaEntry(rec))
	}
	relationships, err := c.read(ctx, `
		CALL db.schema.relTypeProperties() YIELD relType, propertyName, propertyTypes
		WITH substring(relType, 2, size(relType) - 3) AS name, propertyName, propertyTypes[0] AS type ORDER BY name, propertyName
		RETURN name, [p IN collect({name: propertyName, type: type}) WHERE p.name IS NOT NULL] AS properties ORDER BY name`, nil)
	if err != nil {
		return nil, fmt.Errorf("read schema of relationships: %w", err)
	}
	patterns, err := c.read(ctx, `
		MATCH (a)-[r]->(b)
		WITH DISTINCT type(r) AS name, labels(a)[0] AS source, labels(b)[0] AS target
		RETURN name, source, target ORDER BY name, source, target`, nil)
	if err != nil {
		return nil, fmt.Errorf("read schema of relationships: %w", err)
	}
	for _, rec := range relationships {
		r := SchemaRelationship{SchemaEntry: schemaEntry(rec), Patterns: [][2]string{}}
		for _, p := range patterns {
			if get[string](p, "name") == r.Name {
				r.Patterns = append(r.Patterns, [2]string{get[string](p, "source"), get[string](p, "target")})
			}
		}
		s.Relationships = append(s.Relationships, r)
	}
	return s, nil
}

func schemaEntry(rec *neo4j.Record) SchemaEntry {
	e := SchemaEntry{Name: get[string](rec, "name"), Properties: []SchemaProperty{}}
	for _, p := range get[[]any](rec, "properties") {
		m, _ := p.(map[string]any)
		name, _ := m["name"].(string)
		t, _ := m["type"].(string)
		e.Properties = append(e.Properties, SchemaProperty{name, t})
	}
	return e
}
