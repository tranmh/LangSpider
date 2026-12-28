package graph

import (
	"context"
	"errors"
	"fmt"
	pathpkg "path"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

// ErrNotFound is returned when a repo does not exist.
var ErrNotFound = errors.New("repo not found")

// Graph is a node-link view of (part of) a repo.
type Graph struct {
	Nodes     []Node `json:"nodes"`
	Edges     []Edge `json:"edges"`
	Total     Total  `json:"total"`
	Truncated bool   `json:"truncated"` // nodes were dropped because of the limit
}

// Total counts everything that matches the filter, ignoring the limit.
type Total struct {
	Nodes int `json:"nodes"`
	Edges int `json:"edges"`
}

type Node struct {
	// ID is "<kind>:<key>", for files "file:<path>". It is stable across ingests.
	ID       string `json:"id"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	Language string `json:"language"`
	Path     string `json:"path"`
	LOC      int    `json:"loc"`
	// Degrees count all edges in the repo, not only those in this view.
	InDegree  int `json:"inDegree"`
	OutDegree int `json:"outDegree"`
}

type Edge struct {
	ID         string `json:"id"`
	Source     string `json:"source"`
	Target     string `json:"target"`
	Kind       string `json:"kind"`
	Count      int    `json:"count"`
	Raw        string `json:"raw"`
	Line       int    `json:"line"`
	ImportKind string `json:"importKind"` // static, dynamic, require or reexport
	TypeOnly   bool   `json:"typeOnly"`
}

// FileFilter selects files. Empty fields match everything.
type FileFilter struct {
	Language   string
	PathPrefix string
	Limit      int // maximum number of nodes
}

// ListRepos returns all repos ordered by name.
func (c *Client) ListRepos(ctx context.Context) ([]Repo, error) {
	records, err := c.read(ctx, `
		MATCH (r:Repo)
		RETURN r.id AS id, r.name AS name, r.url AS url, r.commit AS commit,
		       r.ingestedAt AS ingestedAt, COUNT { (r)-[:CONTAINS]->(:File) } AS files
		ORDER BY toLower(name), id`, nil)
	if err != nil {
		return nil, fmt.Errorf("list repos: %w", err)
	}
	repos := make([]Repo, 0, len(records))
	for _, rec := range records {
		r := Repo{
			ID: get[string](rec, "id"), Name: get[string](rec, "name"), URL: get[string](rec, "url"),
			Commit: get[string](rec, "commit"), Files: int(get[int64](rec, "files")),
		}
		if t := get[time.Time](rec, "ingestedAt"); !t.IsZero() {
			r.IngestedAt = &t
		}
		repos = append(repos, r)
	}
	return repos, nil
}

const fileFilter = `($language = '' OR f.language = $language) AND f.path STARTS WITH $prefix`

// FileGraph returns the file dependency graph. If more files match than the
// limit allows, those with the highest degree are kept.
func (c *Client) FileGraph(ctx context.Context, repo string, filter FileFilter) (*Graph, error) {
	params := map[string]any{
		"repo": repo, "language": filter.Language, "prefix": filter.PathPrefix, "limit": filter.Limit,
	}
	totals, err := c.read(ctx, `
		MATCH (r:Repo {id: $repo})
		RETURN
			COUNT { MATCH (f:File {repo: $repo}) WHERE `+fileFilter+` } AS nodes,
			COUNT {
				MATCH (f:File {repo: $repo})-[:IMPORTS]->(g:File)
				WHERE `+fileFilter+` AND ($language = '' OR g.language = $language) AND g.path STARTS WITH $prefix
			} AS edges`, params)
	if err != nil {
		return nil, fmt.Errorf("count file graph: %w", err)
	}
	if len(totals) == 0 {
		return nil, ErrNotFound
	}
	g := &Graph{Total: Total{Nodes: int(get[int64](totals[0], "nodes")), Edges: int(get[int64](totals[0], "edges"))}}

	records, err := c.read(ctx, `
		MATCH (f:File {repo: $repo}) WHERE `+fileFilter+`
		WITH f, COUNT { (f)<-[:IMPORTS]-() } AS inDegree, COUNT { (f)-[:IMPORTS]->() } AS outDegree
		ORDER BY inDegree + outDegree DESC, f.path
		LIMIT $limit
		RETURN f.path AS path, f.language AS language, f.loc AS loc, inDegree, outDegree`, params)
	if err != nil {
		return nil, fmt.Errorf("read files: %w", err)
	}
	g.Nodes = make([]Node, 0, len(records))
	paths := make([]string, 0, len(records))
	for _, rec := range records {
		path := get[string](rec, "path")
		paths = append(paths, path)
		g.Nodes = append(g.Nodes, Node{
			ID: fileNodeID(path), Label: pathpkg.Base(path), Kind: "file",
			Language: get[string](rec, "language"), Path: path, LOC: int(get[int64](rec, "loc")),
			InDegree: int(get[int64](rec, "inDegree")), OutDegree: int(get[int64](rec, "outDegree")),
		})
	}
	g.Truncated = len(g.Nodes) < g.Total.Nodes

	records, err = c.read(ctx, `
		MATCH (a:File {repo: $repo})-[e:IMPORTS]->(b:File)
		WHERE a.path IN $paths AND b.path IN $paths
		RETURN a.path AS source, b.path AS target, e.raw AS raw, e.line AS line,
		       e.kind AS kind, e.count AS count, e.typeOnly AS typeOnly
		ORDER BY source, target`, map[string]any{"repo": repo, "paths": paths})
	if err != nil {
		return nil, fmt.Errorf("read imports: %w", err)
	}
	g.Edges = make([]Edge, 0, len(records))
	for _, rec := range records {
		source, target := fileNodeID(get[string](rec, "source")), fileNodeID(get[string](rec, "target"))
		g.Edges = append(g.Edges, Edge{
			ID: "imports:" + source + "->" + target, Source: source, Target: target, Kind: "imports",
			Count: int(get[int64](rec, "count")), Raw: get[string](rec, "raw"), Line: int(get[int64](rec, "line")),
			ImportKind: get[string](rec, "kind"), TypeOnly: get[bool](rec, "typeOnly"),
		})
	}
	return g, nil
}

func fileNodeID(path string) string { return "file:" + path }

func (c *Client) read(ctx context.Context, query string, params map[string]any) ([]*neo4j.Record, error) {
	result, err := neo4j.ExecuteQuery(ctx, c.driver, query, params, neo4j.EagerResultTransformer,
		neo4j.ExecuteQueryWithReadersRouting())
	if err != nil {
		return nil, err
	}
	return result.Records, nil
}

// get returns a column, or the zero value if it is null.
func get[T any](rec *neo4j.Record, key string) T {
	v, _ := rec.Get(key)
	t, _ := v.(T)
	return t
}
