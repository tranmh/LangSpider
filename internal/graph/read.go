package graph

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	pathpkg "path"
	"regexp"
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
	// ID is "<kind>:<key>": "file:<path>", "package:<language>:<name>",
	// "function:<id>" or "type:<id>", with the ids described at schema. It is
	// stable across ingests, for functions as long as they do not move; see
	// CurrentID for those that did.
	ID       string `json:"id"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`     // file, package, function or type
	Language string `json:"language"` // for packages the ecosystem, see lang.Ecosystem
	Path     string `json:"path"`     // of a file, or the one with the function or type; empty for packages
	LOC      int    `json:"loc"`
	// Degrees count all edges in the repo, not only those in this view, but of
	// calls only those of the requested confidence.
	InDegree  int `json:"inDegree"`
	OutDegree int `json:"outDegree"`

	Package string `json:"package,omitempty"` // of a file: the name of its internal package

	// Only for packages.
	External bool   `json:"external,omitempty"`
	Builtin  bool   `json:"builtin,omitempty"` // standard library or platform; implies External
	Version  string `json:"version,omitempty"` // as declared in manifests
	Files    int    `json:"files,omitempty"`

	// Only for functions and types. Label is the name.
	QualifiedName string `json:"qualifiedName,omitempty"`
	FunctionKind  string `json:"functionKind,omitempty"` // function, method, constructor or module
	TypeKind      string `json:"typeKind,omitempty"`     // class, interface, ...
	File          string `json:"file,omitempty"`         // path
	StartLine     int    `json:"startLine,omitempty"`
	EndLine       int    `json:"endLine,omitempty"`
	Type          string `json:"type,omitempty"`          // of a method: the node id of its type
	ExternalCalls int    `json:"externalCalls,omitempty"` // call sites of functions from outside of the repo
}

// Edge is an import between files (Kind "imports"), a dependency between
// packages ("depends_on"), a call between functions ("calls") or inheritance
// between types ("extends", "implements"); each uses its own fields.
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

	// For calls also Count, the number of call sites, and Line, the first one.
	Confidence string `json:"confidence,omitempty"` // exact, import or name
	Candidates int    `json:"candidates,omitempty"` // functions that a call site may reach, each with an edge
}

// FileFilter selects files. Empty fields match everything.
type FileFilter struct {
	Languages  []string // any of these
	PathPrefix string
	Limit      int // maximum number of nodes
}

// ListRepos returns all repos ordered by name.
func (c *Client) ListRepos(ctx context.Context) ([]Repo, error) {
	// This is the first request of the UI, which should not wait for the retries
	// of the driver to hear that there is no database.
	if err := c.Ping(ctx); err != nil {
		return nil, err
	}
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
	g.Edges, err = fileKind.edges(ctx, c, g.Nodes, params)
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
	// params holds the parameters of the query that led to them.
	edges func(ctx context.Context, c *Client, nodes []Node, params map[string]any) ([]Edge, error)
	// title and text are what a search looks at.
	title, text string
}

var (
	fileKind     = nodeKind{"File", "IMPORTS", "n.path", fileNodes, importsAmong, "last(split(n.path, '/'))", "n.path"}
	packageKind  = nodeKind{"Package", "DEPENDS_ON", "n.language + ':' + n.name", packageNodes, dependenciesAmong, "n.name", "n.name"}
	functionKind = nodeKind{"Function", "CALLS", "n.id", functionNodes, callsAmong, "n.name", "n.qualifiedName"}
	typeKind     = nodeKind{"Type", "EXTENDS|IMPLEMENTS", "n.id", typeNodes, inheritanceAmong, "n.name", "n.qualifiedName"}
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
		nodes = append(nodes, fileNode(rec))
	}
	return nodes, nil
}

func importsAmong(ctx context.Context, c *Client, nodes []Node, params map[string]any) ([]Edge, error) {
	paths := make([]string, len(nodes))
	for i, n := range nodes {
		paths[i] = n.Path
	}
	records, err := c.read(ctx, `
		MATCH (a:File {repo: $repo})-[e:IMPORTS]->(b:File)
		WHERE a.path IN $paths AND b.path IN $paths
		RETURN a.path AS source, b.path AS target, e.raw AS raw, e.line AS line,
		       e.kind AS kind, e.count AS count, e.typeOnly AS typeOnly, e.ambiguous AS ambiguous
		ORDER BY source, target`, map[string]any{"repo": params["repo"], "paths": paths})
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
// the same kind. For functions, Both means the callers with their callers and the
// callees with their callees, but not the other callers of a callee: following
// calls back and forth soon reaches everything.
type Neighborhood struct {
	Node      string // id
	Depth     int
	Direction Direction
	Limit     int // maximum number of nodes, including the start node
	// MinConfidence is the least confidence of the calls to follow; empty means any.
	MinConfidence string
}

// Neighbors returns the start node, the nodes at most Depth edges away from it
// and all edges among them. A function that moved within its file is found by
// CurrentID, so the start node, which comes first, can have another id than the
// one asked for. If the limit is exceeded, nearer nodes are kept over
// farther ones and then those with the highest degree. Total.Nodes counts all
// nodes in the neighborhood; Total.Edges those of the returned part.
func (c *Client) Neighbors(ctx context.Context, repo string, h Neighborhood) (*Graph, error) {
	kind, start, ok := parseNodeID(h.Node)
	if !ok {
		return nil, ErrNodeNotFound
	}
	if current, err := c.CurrentID(ctx, repo, h.Node); err != nil {
		return nil, err
	} else if current != h.Node {
		_, start, _ = parseNodeID(current)
	}
	// Each way is followed on its own.
	var ways []string
	switch h.Direction {
	case In:
		ways = []string{"<-[e:%s]-"}
	case Out:
		ways = []string{"-[e:%s]->"}
	case Both:
		ways = []string{"-[e:%s]-"}
		if kind.label == functionKind.label {
			ways = []string{"<-[e:%s]-", "-[e:%s]->"}
		}
	default:
		return nil, fmt.Errorf("unknown direction %q", h.Direction)
	}
	query := func(name string, value any, limit int) map[string]any {
		return map[string]any{"repo": repo, "confidences": confidences(h.MinConfidence), name: value, "limit": limit}
	}
	where := ""
	if kind.label == functionKind.label {
		where = ` AND e.confidence IN $confidences`
	}
	g := &Graph{}
	var err error
	g.Nodes, err = kind.nodes(ctx, c, kind.key+` = $key`, query("key", start, 1))
	if err != nil {
		return nil, err
	}
	if len(g.Nodes) == 0 {
		return nil, ErrNodeNotFound
	}
	// Level by level, as the number of paths explodes in dense graphs.
	seen := map[string]bool{start: true}
	reached := make([]map[string]bool, len(ways)) // by each way
	levels := make([][]string, len(ways))
	for i := range ways {
		reached[i] = map[string]bool{start: true}
		levels[i] = []string{start}
	}
	for range h.Depth {
		fresh := []string{}
		for i, way := range ways {
			if len(levels[i]) == 0 {
				continue
			}
			records, err := c.read(ctx, `
				MATCH (from:`+kind.label+` {repo: $repo})`+fmt.Sprintf(way, kind.edge)+`(n:`+kind.label+`)
				WHERE `+strings.ReplaceAll(kind.key, "n.", "from.")+` IN $level`+where+`
				RETURN DISTINCT `+kind.key+` AS key`, query("level", levels[i], 0))
			if err != nil {
				return nil, fmt.Errorf("read neighbors: %w", err)
			}
			levels[i] = nil
			for _, rec := range records {
				key := get[string](rec, "key")
				if !reached[i][key] {
					reached[i][key] = true
					levels[i] = append(levels[i], key)
				}
				if !seen[key] {
					seen[key] = true
					fresh = append(fresh, key)
				}
			}
		}
		if room := h.Limit - len(g.Nodes); room > 0 && len(fresh) > 0 {
			nodes, err := kind.nodes(ctx, c, kind.key+` IN $keys`, query("keys", fresh, room))
			if err != nil {
				return nil, err
			}
			g.Nodes = append(g.Nodes, nodes...)
		}
	}
	if g.Edges, err = kind.edges(ctx, c, g.Nodes, query("key", start, 0)); err != nil {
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
	Functions    int                  `json:"functions"`
	Types        int                  `json:"types"`
	CallEdges    CallEdgeCounts       `json:"callEdges"`
	CallSites    CallCounts           `json:"callSites"`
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
	if err := c.callStats(ctx, repo, s); err != nil {
		return nil, err
	}
	return s, nil
}

const (
	kindFile     = "file"
	kindPackage  = "package"
	kindFunction = "function"
	kindType     = "type"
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
	case kindFunction:
		return functionKind, key, strings.Contains(key, "#")
	case kindType:
		return typeKind, key, strings.Contains(key, "#")
	}
	return nodeKind{}, "", false
}

var position = regexp.MustCompile(`@\d+:\d+$`)

// CurrentID returns the id of a node as it is now. The ids of functions contain
// their position, so an id from before a change of the code may be gone; it then
// stands for the function of the same name in the same file, if there is exactly
// one. The other ids do not change. It is ErrNodeNotFound if there is no such
// function; whether other nodes exist is not checked.
func (c *Client) CurrentID(ctx context.Context, repo, id string) (string, error) {
	kind, key, ok := parseNodeID(id)
	if !ok {
		return "", ErrNodeNotFound
	}
	if kind.label != functionKind.label {
		return id, nil
	}
	name := position.ReplaceAllString(key, "")
	records, err := c.read(ctx, `
		MATCH (n:Function {repo: $repo}) WHERE n.id STARTS WITH $prefix
		RETURN n.id AS id`, map[string]any{"repo": repo, "prefix": name + "@"})
	if err != nil {
		return "", fmt.Errorf("find function: %w", err)
	}
	found := []string{}
	for _, rec := range records {
		other := get[string](rec, "id")
		if other == key {
			return id, nil
		}
		if position.ReplaceAllString(other, "") == name {
			found = append(found, other)
		}
	}
	if len(found) != 1 {
		return "", ErrNodeNotFound
	}
	return kindFunction + ":" + found[0], nil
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
