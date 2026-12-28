package graph

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	pathpkg "path"
	"slices"
	"strings"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

var (
	// ErrNotFound is returned when a repo does not exist.
	ErrNotFound = errors.New("repo not found")
	// ErrNodeNotFound is returned when a node does not exist in the repo.
	ErrNodeNotFound = errors.New("node not found")
)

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
	// ID is "<kind>:<key>": "file:<path>" or "package:<language>:<name>". It is
	// stable across ingests.
	ID       string `json:"id"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`     // file or package
	Language string `json:"language"` // for packages the ecosystem, see lang.Ecosystem
	Path     string `json:"path"`     // of a file; empty for packages, whose full name is Label
	LOC      int    `json:"loc"`
	// Degrees count all edges in the repo, not only those in this view.
	InDegree  int `json:"inDegree"`
	OutDegree int `json:"outDegree"`

	Package string `json:"package,omitempty"` // of a file: the name of its internal package

	// Only for packages.
	External bool   `json:"external,omitempty"`
	Builtin  bool   `json:"builtin,omitempty"` // standard library or platform; implies External
	Version  string `json:"version,omitempty"` // as declared in manifests
	Files    int    `json:"files,omitempty"`
}

// Edge is an import between files (Kind "imports") or a dependency between
// packages (Kind "depends_on"); each uses its own fields.
type Edge struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Target string `json:"target"`
	Kind   string `json:"kind"`

	Count      int    `json:"count,omitempty"`
	Raw        string `json:"raw,omitempty"`
	Line       int    `json:"line,omitempty"`
	ImportKind string `json:"importKind,omitempty"` // a lang.ImportKind
	TypeOnly   bool   `json:"typeOnly,omitempty"`
	Ambiguous  bool   `json:"ambiguous,omitempty"` // Target is the most likely of several files

	Weight int `json:"weight,omitempty"` // number of imports
	Files  int `json:"files,omitempty"`  // distinct importing files
}

// FileFilter selects files. Empty fields match everything.
type FileFilter struct {
	Languages  []string // any of these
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

const fileFilter = `(size($languages) = 0 OR n.language IN $languages) AND n.path STARTS WITH $prefix`

// FileGraph returns the file dependency graph. If more files match than the
// limit allows, those with the highest degree are kept.
func (c *Client) FileGraph(ctx context.Context, repo string, filter FileFilter) (*Graph, error) {
	params := map[string]any{
		"repo": repo, "languages": filter.Languages, "prefix": filter.PathPrefix, "limit": filter.Limit,
	}
	if filter.Languages == nil {
		params["languages"] = []string{} // size(null) is null
	}
	totals, err := c.read(ctx, `
		MATCH (r:Repo {id: $repo})
		RETURN
			COUNT { MATCH (n:File {repo: $repo}) WHERE `+fileFilter+` } AS nodes,
			COUNT {
				MATCH (n:File {repo: $repo})-[:IMPORTS]->(g:File)
				WHERE `+fileFilter+` AND (size($languages) = 0 OR g.language IN $languages) AND g.path STARTS WITH $prefix
			} AS edges`, params)
	if err != nil {
		return nil, fmt.Errorf("count file graph: %w", err)
	}
	if len(totals) == 0 {
		return nil, ErrNotFound
	}
	g := &Graph{Total: Total{Nodes: int(get[int64](totals[0], "nodes")), Edges: int(get[int64](totals[0], "edges"))}}

	if g.Nodes, err = fileKind.nodes(ctx, c, fileFilter, params); err != nil {
		return nil, err
	}
	g.Truncated = len(g.Nodes) < g.Total.Nodes
	g.Edges, err = fileKind.edges(ctx, c, repo, g.Nodes)
	return g, err
}

// nodeKind is what the graph queries need to know about a kind of node. In all
// Cypher fragments n is the node.
type nodeKind struct {
	label, edge string
	key         string // expression for the part of the node id after "<kind>:"
	// nodes returns the nodes that satisfy a condition, those with the highest
	// degree first. params must include repo and limit.
	nodes func(ctx context.Context, c *Client, where string, params map[string]any) ([]Node, error)
	// edges returns the edges among nodes.
	edges func(ctx context.Context, c *Client, repo string, nodes []Node) ([]Edge, error)
}

var (
	fileKind    = nodeKind{"File", "IMPORTS", "n.path", fileNodes, importsAmong}
	packageKind = nodeKind{"Package", "DEPENDS_ON", "n.language + ':' + n.name", packageNodes, dependenciesAmong}
)

func fileNodes(ctx context.Context, c *Client, where string, params map[string]any) ([]Node, error) {
	records, err := c.read(ctx, `
		MATCH (n:File {repo: $repo}) WHERE `+where+`
		WITH n, COUNT { (n)<-[:IMPORTS]-() } AS inDegree, COUNT { (n)-[:IMPORTS]->() } AS outDegree
		ORDER BY inDegree + outDegree DESC, n.path
		LIMIT $limit
		RETURN n.path AS path, n.language AS language, n.loc AS loc, n.package AS package, inDegree, outDegree`, params)
	if err != nil {
		return nil, fmt.Errorf("read files: %w", err)
	}
	nodes := make([]Node, 0, len(records))
	for _, rec := range records {
		path := get[string](rec, "path")
		nodes = append(nodes, Node{
			ID: fileNodeID(path), Label: pathpkg.Base(path), Kind: kindFile,
			Language: get[string](rec, "language"), Path: path, LOC: int(get[int64](rec, "loc")),
			InDegree: int(get[int64](rec, "inDegree")), OutDegree: int(get[int64](rec, "outDegree")),
			Package: get[string](rec, "package"),
		})
	}
	return nodes, nil
}

func importsAmong(ctx context.Context, c *Client, repo string, nodes []Node) ([]Edge, error) {
	paths := make([]string, len(nodes))
	for i, n := range nodes {
		paths[i] = n.Path
	}
	records, err := c.read(ctx, `
		MATCH (a:File {repo: $repo})-[e:IMPORTS]->(b:File)
		WHERE a.path IN $paths AND b.path IN $paths
		RETURN a.path AS source, b.path AS target, e.raw AS raw, e.line AS line,
		       e.kind AS kind, e.count AS count, e.typeOnly AS typeOnly, e.ambiguous AS ambiguous
		ORDER BY source, target`, map[string]any{"repo": repo, "paths": paths})
	if err != nil {
		return nil, fmt.Errorf("read imports: %w", err)
	}
	edges := make([]Edge, 0, len(records))
	for _, rec := range records {
		source, target := fileNodeID(get[string](rec, "source")), fileNodeID(get[string](rec, "target"))
		edges = append(edges, Edge{
			ID: "imports:" + source + "->" + target, Source: source, Target: target, Kind: "imports",
			Count: int(get[int64](rec, "count")), Raw: get[string](rec, "raw"), Line: int(get[int64](rec, "line")),
			ImportKind: get[string](rec, "kind"), TypeOnly: get[bool](rec, "typeOnly"),
			Ambiguous: get[bool](rec, "ambiguous"),
		})
	}
	return edges, nil
}

type Direction string

const (
	In   Direction = "in"  // nodes that depend on the start node
	Out  Direction = "out" // nodes the start node depends on
	Both Direction = "both"
)

// Neighborhood selects the nodes within some distance of a start node, all of
// the same kind.
type Neighborhood struct {
	Node      string // id
	Depth     int
	Direction Direction
	Limit     int // maximum number of nodes, including the start node
}

// Neighbors returns the start node, the nodes at most Depth edges away from it
// and all edges among them. If the limit is exceeded, nearer nodes are kept over
// farther ones and then those with the highest degree. Total.Nodes counts all
// nodes in the neighborhood; Total.Edges those of the returned part.
func (c *Client) Neighbors(ctx context.Context, repo string, h Neighborhood) (*Graph, error) {
	kind, start, ok := parseNodeID(h.Node)
	if !ok {
		return nil, ErrNodeNotFound
	}
	left, right := "-", "-"
	switch h.Direction {
	case In:
		left = "<-"
	case Out:
		right = "->"
	case Both:
	default:
		return nil, fmt.Errorf("unknown direction %q", h.Direction)
	}
	g := &Graph{}
	var err error
	g.Nodes, err = kind.nodes(ctx, c, kind.key+` = $key`, map[string]any{"repo": repo, "key": start, "limit": 1})
	if err != nil {
		return nil, err
	}
	if len(g.Nodes) == 0 {
		return nil, ErrNodeNotFound
	}
	// Level by level, as the number of paths explodes in dense graphs.
	seen := map[string]bool{start: true}
	level := []string{start}
	for range h.Depth {
		records, err := c.read(ctx, `
			MATCH (from:`+kind.label+` {repo: $repo})`+left+`[:`+kind.edge+`]`+right+`(n:`+kind.label+`)
			WHERE `+strings.ReplaceAll(kind.key, "n.", "from.")+` IN $level
			RETURN DISTINCT `+kind.key+` AS key`, map[string]any{"repo": repo, "level": level})
		if err != nil {
			return nil, fmt.Errorf("read neighbors: %w", err)
		}
		level = []string{}
		for _, rec := range records {
			if key := get[string](rec, "key"); !seen[key] {
				seen[key] = true
				level = append(level, key)
			}
		}
		if len(level) == 0 {
			break
		}
		if room := h.Limit - len(g.Nodes); room > 0 {
			nodes, err := kind.nodes(ctx, c, kind.key+` IN $keys`, map[string]any{"repo": repo, "keys": level, "limit": room})
			if err != nil {
				return nil, err
			}
			g.Nodes = append(g.Nodes, nodes...)
		}
	}
	if g.Edges, err = kind.edges(ctx, c, repo, g.Nodes); err != nil {
		return nil, err
	}
	g.Total = Total{Nodes: len(seen), Edges: len(g.Edges)}
	g.Truncated = len(g.Nodes) < len(seen)
	return g, nil
}

// Stats summarises a whole repo.
type Stats struct {
	Files       int             `json:"files"`
	LOC         int             `json:"loc"`
	ImportEdges int             `json:"importEdges"`
	Languages   []LanguageStats `json:"languages"` // most files first
	// Directories lists every directory that holds source files, directly or
	// below, ordered by path. The root is not included.
	Directories []DirectoryStats `json:"directories"`
	Packages    PackageStats     `json:"packages"`
	// Dependencies lists what the manifests of the repo declare, by name.
	Dependencies []DeclaredDependency `json:"dependencies"`
}

type LanguageStats struct {
	Name  string `json:"name"`
	Files int    `json:"files"`
	LOC   int    `json:"loc"`
}

type DirectoryStats struct {
	Path  string `json:"path"`
	Files int    `json:"files"` // including subdirectories
	// ImportedBy counts the imports of these files, from anywhere in the repo.
	ImportedBy int `json:"importedBy"`
}

// RepoStats returns the statistics of a repo.
func (c *Client) RepoStats(ctx context.Context, repo string) (*Stats, error) {
	records, err := c.read(ctx, `
		MATCH (r:Repo {id: $repo})
		RETURN COUNT { (:File {repo: $repo})-[:IMPORTS]->(:File) } AS edges,
		       COLLECT { MATCH (f:File {repo: $repo}) RETURN [f.path, f.language, f.loc, COUNT { (f)<-[:IMPORTS]-(:File) }] } AS files`,
		map[string]any{"repo": repo})
	if err != nil {
		return nil, fmt.Errorf("read stats: %w", err)
	}
	if len(records) == 0 {
		return nil, ErrNotFound
	}
	files := get[[]any](records[0], "files")
	languages := map[string]*LanguageStats{}
	directories := map[string]*DirectoryStats{}
	s := &Stats{Files: len(files), ImportEdges: int(get[int64](records[0], "edges"))}
	for _, f := range files {
		row, _ := f.([]any)
		if len(row) != 4 {
			return nil, fmt.Errorf("read stats: unexpected row %v", f)
		}
		path, _ := row[0].(string)
		language, _ := row[1].(string)
		loc, _ := row[2].(int64)
		importedBy, _ := row[3].(int64)
		s.LOC += int(loc)
		l := languages[language]
		if l == nil {
			l = &LanguageStats{Name: language}
			languages[language] = l
		}
		l.Files++
		l.LOC += int(loc)
		for dir := pathpkg.Dir(path); dir != "."; dir = pathpkg.Dir(dir) {
			d := directories[dir]
			if d == nil {
				d = &DirectoryStats{Path: dir}
				directories[dir] = d
			}
			d.Files++
			d.ImportedBy += int(importedBy)
		}
	}
	s.Languages = make([]LanguageStats, 0, len(languages))
	for _, l := range languages {
		s.Languages = append(s.Languages, *l)
	}
	slices.SortFunc(s.Languages, func(a, b LanguageStats) int {
		return cmp.Or(cmp.Compare(b.Files, a.Files), cmp.Compare(a.Name, b.Name))
	})
	s.Directories = make([]DirectoryStats, 0, len(directories))
	for _, dir := range slices.Sorted(maps.Keys(directories)) {
		s.Directories = append(s.Directories, *directories[dir])
	}
	if err := c.packageStats(ctx, repo, s); err != nil {
		return nil, err
	}
	return s, nil
}

const (
	kindFile    = "file"
	kindPackage = "package"
)

func fileNodeID(path string) string { return kindFile + ":" + path }

// parseNodeID splits a node id into its kind and key.
func parseNodeID(id string) (kind nodeKind, key string, ok bool) {
	name, key, _ := strings.Cut(id, ":")
	switch name {
	case kindFile:
		return fileKind, key, key != ""
	case kindPackage:
		language, pkg, _ := strings.Cut(key, ":")
		return packageKind, key, language != "" && pkg != ""
	}
	return nodeKind{}, "", false
}

// ValidNodeID reports whether id has the form of a node id.
func ValidNodeID(id string) bool {
	_, _, ok := parseNodeID(id)
	return ok
}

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
