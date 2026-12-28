package graph

import (
	"context"
	"fmt"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

// PackageFilter selects packages. Internal ones are always included.
type PackageFilter struct {
	Languages []string // any of these ecosystems; empty matches everything
	External  bool     // include external packages, other than builtin ones
	Builtin   bool     // include the standard library and platform packages
	Limit     int      // maximum number of nodes
}

// packageFilter is formatted with the name of the package variable.
const packageFilter = `(size($languages) = 0 OR %[1]s.language IN $languages)
	AND (%[1]s.kind = 'internal' OR CASE WHEN %[1]s.builtin THEN $builtin ELSE $external END)`

// PackageGraph returns the package dependency graph. If more packages match
// than the limit allows, those with the highest degree are kept.
func (c *Client) PackageGraph(ctx context.Context, repo string, filter PackageFilter) (*Graph, error) {
	params := map[string]any{
		"repo": repo, "languages": filter.Languages, "external": filter.External, "builtin": filter.Builtin, "limit": filter.Limit,
	}
	if filter.Languages == nil {
		params["languages"] = []string{} // size(null) is null
	}
	from, to := fmt.Sprintf(packageFilter, "n"), fmt.Sprintf(packageFilter, "m")
	totals, err := c.read(ctx, `
		MATCH (r:Repo {id: $repo})
		RETURN
			COUNT { MATCH (n:Package {repo: $repo}) WHERE `+from+` } AS nodes,
			COUNT { MATCH (n:Package {repo: $repo})-[:DEPENDS_ON]->(m:Package) WHERE `+from+` AND `+to+` } AS edges`, params)
	if err != nil {
		return nil, fmt.Errorf("count package graph: %w", err)
	}
	if len(totals) == 0 {
		return nil, ErrNotFound
	}
	g := &Graph{Total: Total{Nodes: int(get[int64](totals[0], "nodes")), Edges: int(get[int64](totals[0], "edges"))}}
	if g.Nodes, err = packageKind.nodes(ctx, c, from, params); err != nil {
		return nil, err
	}
	g.Truncated = len(g.Nodes) < g.Total.Nodes
	g.Edges, err = packageKind.edges(ctx, c, g.Nodes, params)
	return g, err
}

func packageNodes(ctx context.Context, c *Client, where string, params map[string]any) ([]Node, error) {
	records, err := c.read(ctx, `
		MATCH (n:Package {repo: $repo}) WHERE `+where+`
		WITH n, COUNT { (n)<-[:DEPENDS_ON]-() } AS inDegree, COUNT { (n)-[:DEPENDS_ON]->() } AS outDegree
		ORDER BY inDegree + outDegree DESC, n.name, n.language
		LIMIT $limit
		RETURN n.name AS name, n.language AS language, n.kind AS kind, n.builtin AS builtin, n.version AS version,
		       n.files AS files, n.loc AS loc, inDegree, outDegree`, params)
	if err != nil {
		return nil, fmt.Errorf("read packages: %w", err)
	}
	nodes := make([]Node, 0, len(records))
	for _, rec := range records {
		name, language := get[string](rec, "name"), get[string](rec, "language")
		nodes = append(nodes, Node{
			ID: packageNodeID(language, name), Label: name, Kind: kindPackage, Language: language,
			LOC: int(get[int64](rec, "loc")), Files: int(get[int64](rec, "files")),
			InDegree: int(get[int64](rec, "inDegree")), OutDegree: int(get[int64](rec, "outDegree")),
			External: get[string](rec, "kind") == "external", Builtin: get[bool](rec, "builtin"), Version: get[string](rec, "version"),
		})
	}
	return nodes, nil
}

func dependenciesAmong(ctx context.Context, c *Client, nodes []Node, params map[string]any) ([]Edge, error) {
	keys := make([]string, len(nodes))
	for i, n := range nodes {
		keys[i] = n.ID[len(kindPackage)+1:]
	}
	records, err := c.read(ctx, `
		MATCH (a:Package {repo: $repo})-[d:DEPENDS_ON]->(b:Package)
		WITH a.language + ':' + a.name AS source, b.language + ':' + b.name AS target, d
		WHERE source IN $keys AND target IN $keys
		RETURN source, target, d.weight AS weight, d.files AS files
		ORDER BY source, target`, map[string]any{"repo": params["repo"], "keys": keys})
	if err != nil {
		return nil, fmt.Errorf("read package dependencies: %w", err)
	}
	edges := make([]Edge, 0, len(records))
	for _, rec := range records {
		source, target := kindPackage+":"+get[string](rec, "source"), kindPackage+":"+get[string](rec, "target")
		edges = append(edges, Edge{
			ID: "depends_on:" + source + "->" + target, Source: source, Target: target, Kind: "depends_on",
			Weight: int(get[int64](rec, "weight")), Files: int(get[int64](rec, "files")),
		})
	}
	return edges, nil
}

func packageNodeID(language, name string) string { return kindPackage + ":" + language + ":" + name }

// PackageStats counts the packages of a repo.
type PackageStats struct {
	PackageCounts
	Dependencies int                    `json:"dependencies"` // edges, including those to builtin packages
	Languages    []PackageLanguageStats `json:"languages"`    // most internal packages first
}

type PackageCounts struct {
	Internal int `json:"internal"`
	External int `json:"external"` // without the builtin ones
	Builtin  int `json:"builtin"`
}

type PackageLanguageStats struct {
	Name string `json:"name"` // ecosystem
	PackageCounts
}

// DeclaredDependency is an entry of a manifest.
type DeclaredDependency struct {
	ID       string `json:"id"` // of the package node
	Name     string `json:"name"`
	Language string `json:"language"`
	Version  string `json:"version"`
	Scope    string `json:"scope"` // runtime, dev, optional, peer or indirect
	Manifest string `json:"manifest"`
	Used     bool   `json:"used"` // some file of the repo imports it
}

// packageStats fills in the package part of s.
func (c *Client) packageStats(ctx context.Context, repo string, s *Stats) error {
	records, err := c.read(ctx, `
		MATCH (p:Package {repo: $repo})
		RETURN p.language AS language,
		       count(CASE WHEN p.kind = 'internal' THEN 1 END) AS internal,
		       count(CASE WHEN p.kind = 'external' AND NOT p.builtin THEN 1 END) AS external,
		       count(CASE WHEN p.builtin THEN 1 END) AS builtin,
		       sum(COUNT { (p)-[:DEPENDS_ON]->() }) AS dependencies
		ORDER BY internal DESC, external DESC, language`, map[string]any{"repo": repo})
	if err != nil {
		return fmt.Errorf("read package stats: %w", err)
	}
	s.Packages.Languages = make([]PackageLanguageStats, 0, len(records))
	for _, rec := range records {
		counts := PackageCounts{int(get[int64](rec, "internal")), int(get[int64](rec, "external")), int(get[int64](rec, "builtin"))}
		s.Packages.Languages = append(s.Packages.Languages, PackageLanguageStats{get[string](rec, "language"), counts})
		s.Packages.Internal += counts.Internal
		s.Packages.External += counts.External
		s.Packages.Builtin += counts.Builtin
		s.Packages.Dependencies += int(get[int64](rec, "dependencies"))
	}
	records, err = c.read(ctx, `
		MATCH (:Repo {id: $repo})-[d:DECLARES]->(p:Package)
		RETURN p.name AS name, p.language AS language, d.version AS version, d.scope AS scope, d.manifest AS manifest,
		       EXISTS { (:File)-[:USES]->(p) } AS used
		ORDER BY toLower(name), manifest, scope`, map[string]any{"repo": repo})
	if err != nil {
		return fmt.Errorf("read declared dependencies: %w", err)
	}
	s.Dependencies = make([]DeclaredDependency, 0, len(records))
	for _, rec := range records {
		name, language := get[string](rec, "name"), get[string](rec, "language")
		s.Dependencies = append(s.Dependencies, DeclaredDependency{
			ID: packageNodeID(language, name), Name: name, Language: language, Version: get[string](rec, "version"),
			Scope: get[string](rec, "scope"), Manifest: get[string](rec, "manifest"), Used: get[bool](rec, "used"),
		})
	}
	return nil
}

// Details is what the graph views do not show about a node. Which fields are
// set depends on its kind.
type Details struct {
	Node Node `json:"node"` // the node itself

	// Files: Packages lists the external packages that the file uses, builtin
	// ones last. Functions and Types are those it defines, by line.
	Packages  []UsedPackage `json:"packages,omitempty"`
	Functions []Node        `json:"functions,omitempty"` // also the methods of a type
	Types     []Node        `json:"types,omitempty"`

	Files []FileCount `json:"files,omitempty"` // of a package; Count is the number of lines
	// Importers lists the files outside of the package that import it.
	Importers  []FileCount `json:"importers,omitempty"` // at most maxDetailFiles
	ImportedBy int         `json:"importedBy,omitempty"`
	// Dependencies names the files behind each dependency, by package node id:
	// those with the most imports, at most maxDependencyFiles.
	Dependencies map[string][]FileCount `json:"dependencies,omitempty"`

	// Calls counts the call sites in a file or package.
	Calls *CallCounts `json:"calls,omitempty"`

	// Functions: the other ends of its calls, at most maxDetailCalls of each,
	// surest first, whatever the confidence. The totals count all.
	Callers      []CalledNode `json:"callers,omitempty"`
	Callees      []CalledNode `json:"callees,omitempty"`
	TotalCallers int          `json:"totalCallers,omitempty"`
	TotalCallees int          `json:"totalCallees,omitempty"`
	Type         *Node        `json:"type,omitempty"` // of a method

	// Types: what they extend or implement, and what does so with them.
	Bases    []Node `json:"bases,omitempty"`
	Subtypes []Node `json:"subtypes,omitempty"`
}

// CalledNode is the other end of a call.
type CalledNode struct {
	Node
	Count      int    `json:"count"`
	Line       int    `json:"line"` // in the file of the caller
	Confidence string `json:"confidence"`
	Candidates int    `json:"candidates"`
}

type UsedPackage struct {
	Node
	Count int `json:"count"` // imports in this file
}

type FileCount struct {
	Path  string `json:"path"`
	Count int    `json:"count"`
}

const (
	maxDetailFiles     = 200
	maxDependencyFiles = 3
	maxDetailCalls     = 200
)

// NodeDetails returns the details of a node.
func (c *Client) NodeDetails(ctx context.Context, repo, id string) (*Details, error) {
	kind, key, ok := parseNodeID(id)
	if !ok {
		return nil, ErrNodeNotFound
	}
	params := map[string]any{"repo": repo, "key": key, "limit": 1, "files": maxDetailFiles, "perDependency": maxDependencyFiles, "confidences": confidences("")}
	nodes, err := kind.nodes(ctx, c, kind.key+` = $key`, params)
	if err != nil {
		return nil, err
	}
	if len(nodes) == 0 {
		return nil, ErrNodeNotFound
	}
	d := &Details{Node: nodes[0]}
	switch kind.label {
	case fileKind.label:
		err = c.fileDetails(ctx, params, d)
	case packageKind.label:
		err = c.packageDetails(ctx, params, d)
	case functionKind.label:
		err = c.functionDetails(ctx, params, d)
	case typeKind.label:
		err = c.typeDetails(ctx, params, d)
	}
	if err != nil {
		return nil, err
	}
	return d, nil
}

func (c *Client) fileDetails(ctx context.Context, params map[string]any, d *Details) error {
	records, err := c.read(ctx, `
		MATCH (:File {repo: $repo, path: $key})-[u:USES]->(p:Package)
		RETURN p.name AS name, p.language AS language, p.builtin AS builtin, p.version AS version, u.count AS count
		ORDER BY builtin, toLower(name)`, params)
	if err != nil {
		return fmt.Errorf("read used packages: %w", err)
	}
	for _, rec := range records {
		name, language := get[string](rec, "name"), get[string](rec, "language")
		d.Packages = append(d.Packages, UsedPackage{
			Node: Node{ID: packageNodeID(language, name), Label: name, Kind: kindPackage, Language: language, External: true,
				Builtin: get[bool](rec, "builtin"), Version: get[string](rec, "version")},
			Count: int(get[int64](rec, "count")),
		})
	}
	return c.fileSymbols(ctx, params, d)
}

func (c *Client) packageDetails(ctx context.Context, params map[string]any, d *Details) error {
	// The package p with key $key, found through the index on repo.
	const match = `MATCH (p:Package {repo: $repo}) WHERE p.language + ':' + p.name = $key `
	d.Dependencies = map[string][]FileCount{}
	files, err := c.read(ctx, match+`
		MATCH (p)-[:CONTAINS]->(f:File)
		RETURN f.path AS path, f.loc AS count ORDER BY path`, params)
	if err != nil {
		return fmt.Errorf("read files of package: %w", err)
	}
	d.Files = fileCounts(files)

	// An import statement can reach several files of the package, so for
	// internal packages this counts import edges.
	importers, err := c.read(ctx, match+`
		CALL (p) {
			MATCH (f:File)-[u:USES]->(p) RETURN f, u.count AS count
			UNION ALL
			MATCH (p)-[:CONTAINS]->(:File)<-[e:IMPORTS]-(f:File) WHERE NOT (p)-[:CONTAINS]->(f)
			RETURN f, sum(e.count) AS count
		}
		WITH f.path AS path, count ORDER BY count DESC, path
		WITH collect({path: path, count: count}) AS found
		RETURN size(found) AS total, found[..$files] AS files`, params)
	if err != nil {
		return fmt.Errorf("read importers of package: %w", err)
	}
	if len(importers) > 0 {
		d.ImportedBy = int(get[int64](importers[0], "total"))
		d.Importers = fileCountList(importers[0], "files")
	}

	dependencies, err := c.read(ctx, match+`
		MATCH (p)-[:CONTAINS]->(f:File)
		CALL (p, f) {
			MATCH (f)-[u:USES]->(q:Package) RETURN q, u.count AS count
			UNION ALL
			MATCH (f)-[e:IMPORTS]->(:File)<-[:CONTAINS]-(q:Package) WHERE q <> p RETURN q, sum(e.count) AS count
		}
		WITH q, f.path AS path, count ORDER BY count DESC, path
		WITH q, collect({path: path, count: count}) AS found
		RETURN q.language AS language, q.name AS name, found[..$perDependency] AS files`, params)
	if err != nil {
		return fmt.Errorf("read dependencies of package: %w", err)
	}
	for _, rec := range dependencies {
		d.Dependencies[packageNodeID(get[string](rec, "language"), get[string](rec, "name"))] = fileCountList(rec, "files")
	}
	counts, err := c.read(ctx, match+`
		MATCH (p)-[:CONTAINS]->(f:File)
		RETURN `+callCounts, params)
	if err != nil {
		return fmt.Errorf("read calls of package: %w", err)
	}
	d.Calls = readCallCounts(counts)
	return nil
}

func fileCounts(records []*neo4j.Record) []FileCount {
	out := make([]FileCount, 0, len(records))
	for _, rec := range records {
		out = append(out, FileCount{get[string](rec, "path"), int(get[int64](rec, "count"))})
	}
	return out
}

// fileCountList reads a column that holds a list of {path, count} maps.
func fileCountList(rec *neo4j.Record, key string) []FileCount {
	var out []FileCount
	for _, item := range get[[]any](rec, key) {
		m, _ := item.(map[string]any)
		path, _ := m["path"].(string)
		count, _ := m["count"].(int64)
		out = append(out, FileCount{path, int(count)})
	}
	return out
}
