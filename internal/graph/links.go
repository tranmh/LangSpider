package graph

import (
	"context"
	"fmt"
	pathpkg "path"
	"slices"
	"strings"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

// Links is the bare dependency graph of a whole repo, to calculate with.
type Links struct {
	Nodes []Node // ordered by id
	Index map[string]int32
	Edges [][2]int32 // from and to, as indexes of Nodes
}

// LinkFilter selects the graph: that of files, packages or functions.
type LinkFilter struct {
	Kind          string // file, package or function
	MinConfidence string // of calls
	// External includes external packages other than the builtin ones, and Keep
	// single packages by node id in any case.
	External bool
	Keep     []string
}

// ReadLinks reads all nodes and links of a kind. The degrees of the nodes count
// these links only, and not a link to itself.
func (c *Client) ReadLinks(ctx context.Context, repo string, filter LinkFilter) (*Links, error) {
	found, err := c.read(ctx, `MATCH (r:Repo {id: $repo}) RETURN r.id`, map[string]any{"repo": repo})
	if err != nil {
		return nil, fmt.Errorf("find repo: %w", err)
	}
	if len(found) == 0 {
		return nil, ErrNotFound
	}
	kind, ok := nodeKinds[filter.Kind]
	if !ok || kind.label == typeKind.label {
		return nil, fmt.Errorf("no dependencies between nodes of kind %q", filter.Kind)
	}
	params := map[string]any{"repo": repo, "confidences": confidences(filter.MinConfidence), "external": filter.External, "keep": filter.Keep}
	if filter.Keep == nil {
		params["keep"] = []string{}
	}
	columns := map[string]string{
		kindFile:     `n.path AS path, n.language AS language, n.loc AS loc, n.package AS package`,
		kindPackage:  `n.name AS name, n.language AS language, n.kind AS kind, n.builtin AS builtin, n.version AS version, n.files AS files, n.loc AS loc`,
		kindFunction: symbolColumns + `, n.type AS type, n.loc AS loc, n.externalCalls AS externalCalls`,
	}[filter.Kind]
	where, on := `true`, `true`
	switch filter.Kind {
	case kindPackage:
		where = `(n.kind = 'internal' OR $external AND NOT n.builtin OR 'package:' + n.language + ':' + n.name IN $keep)`
	case kindFunction:
		on = `e.confidence IN $confidences`
	}
	records, err := c.read(ctx, `MATCH (n:`+kind.label+` {repo: $repo}) WHERE `+where+` RETURN id(n) AS nodeId, `+columns, params)
	if err != nil {
		return nil, fmt.Errorf("read nodes: %w", err)
	}
	type numbered struct {
		id int64
		Node
	}
	nodes := make([]numbered, len(records))
	for i, rec := range records {
		var n Node
		switch filter.Kind {
		case kindFile:
			n = fileNode(rec)
		case kindPackage:
			n = packageNode(rec)
		default:
			n = functionNode(rec)
		}
		nodes[i] = numbered{get[int64](rec, "nodeId"), n}
	}
	slices.SortFunc(nodes, func(a, b numbered) int { return strings.Compare(a.ID, b.ID) })
	l := &Links{Nodes: make([]Node, len(nodes)), Index: make(map[string]int32, len(nodes))}
	position := make(map[int64]int32, len(nodes))
	for i, n := range nodes {
		l.Nodes[i] = n.Node
		l.Index[n.ID] = int32(i)
		position[n.id] = int32(i)
	}

	// The internal ids are only used within this call, and are much faster than
	// long strings.
	records, err = c.read(ctx, `
		MATCH (n:`+kind.label+` {repo: $repo})-[e:`+kind.edge+`]->(m:`+kind.label+`) WHERE `+on+`
		RETURN id(n) AS source, collect(id(m)) AS targets`, params)
	if err != nil {
		return nil, fmt.Errorf("read links: %w", err)
	}
	for _, rec := range records {
		from, ok := position[get[int64](rec, "source")]
		if !ok {
			continue
		}
		for _, target := range get[[]any](rec, "targets") {
			id, _ := target.(int64)
			to, ok := position[id]
			if !ok {
				continue // a package that was left out
			}
			l.Edges = append(l.Edges, [2]int32{from, to})
			if from != to {
				l.Nodes[from].OutDegree++
				l.Nodes[to].InDegree++
			}
		}
	}
	return l, nil
}

func fileNode(rec *neo4j.Record) Node {
	path := get[string](rec, "path")
	return Node{
		ID: fileNodeID(path), Label: pathpkg.Base(path), Kind: kindFile,
		Language: get[string](rec, "language"), Path: path, LOC: int(get[int64](rec, "loc")),
		InDegree: int(get[int64](rec, "inDegree")), OutDegree: int(get[int64](rec, "outDegree")),
		Package: get[string](rec, "package"),
	}
}

func packageNode(rec *neo4j.Record) Node {
	name, language := get[string](rec, "name"), get[string](rec, "language")
	return Node{
		ID: packageNodeID(language, name), Label: name, Kind: kindPackage, Language: language,
		LOC: int(get[int64](rec, "loc")), Files: int(get[int64](rec, "files")),
		InDegree: int(get[int64](rec, "inDegree")), OutDegree: int(get[int64](rec, "outDegree")),
		External: get[string](rec, "kind") == "external", Builtin: get[bool](rec, "builtin"), Version: get[string](rec, "version"),
	}
}

// PackageUsage is what the files and manifests of a repo say about an external package.
type PackageUsage struct {
	Node      Node
	Files     int // that import it
	Imports   int
	Versions  []string // as declared
	Scopes    []string
	Manifests []string // empty if no manifest declares it
}

// ExternalPackages returns the external packages that are used or declared, most
// used first.
func (c *Client) ExternalPackages(ctx context.Context, repo string, builtin bool) ([]PackageUsage, error) {
	records, err := c.read(ctx, `
		MATCH (r:Repo {id: $repo})
		OPTIONAL MATCH (n:Package {repo: $repo, kind: 'external'}) WHERE $builtin OR NOT n.builtin
		CALL (n) { MATCH (f:File)-[u:USES]->(n) RETURN count(f) AS importers, sum(u.count) AS imports }
		CALL (r, n) {
			MATCH (r)-[d:DECLARES]->(n)
			RETURN collect(DISTINCT d.version) AS versions, collect(DISTINCT d.scope) AS scopes, collect(DISTINCT d.manifest) AS manifests
		}
		WITH * ORDER BY importers DESC, imports DESC, toLower(n.name), n.language
		RETURN n.name AS name, n.language AS language, n.kind AS kind, n.builtin AS builtin, n.version AS version, n.files AS files, n.loc AS loc,
		       COUNT { (n)<-[:DEPENDS_ON]-() } AS inDegree, 0 AS outDegree, importers, imports, versions, scopes, manifests`,
		map[string]any{"repo": repo, "builtin": builtin})
	if err != nil {
		return nil, fmt.Errorf("read external packages: %w", err)
	}
	if len(records) == 0 {
		return nil, ErrNotFound
	}
	usages := []PackageUsage{}
	for _, rec := range records {
		if get[string](rec, "name") == "" { // there are none
			continue
		}
		usages = append(usages, PackageUsage{
			Node: packageNode(rec), Files: int(get[int64](rec, "importers")), Imports: int(get[int64](rec, "imports")),
			Versions: stringList(rec, "versions"), Scopes: stringList(rec, "scopes"), Manifests: stringList(rec, "manifests"),
		})
	}
	return usages, nil
}

func stringList(rec *neo4j.Record, key string) []string {
	out := []string{}
	for _, v := range get[[]any](rec, key) {
		if s, _ := v.(string); s != "" {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

// EntryHints tells what code runs without being called in the repo.
type EntryHints struct {
	MainFiles    map[string]bool // paths of files that define a main function
	DerivedTypes map[string]bool // node ids of types that extend or implement another
}

// ReadEntryHints reads the hints of a repo.
func (c *Client) ReadEntryHints(ctx context.Context, repo string) (*EntryHints, error) {
	records, err := c.read(ctx, `
		RETURN COLLECT { MATCH (n:Function {repo: $repo}) WHERE n.name IN ['main', 'Main'] RETURN DISTINCT n.file } AS files,
		       COLLECT { MATCH (t:Type {repo: $repo})-[:EXTENDS|IMPLEMENTS]->() RETURN DISTINCT 'type:' + t.id } AS types`, map[string]any{"repo": repo})
	if err != nil {
		return nil, fmt.Errorf("read entry points: %w", err)
	}
	h := &EntryHints{map[string]bool{}, map[string]bool{}}
	for _, path := range stringList(records[0], "files") {
		h.MainFiles[path] = true
	}
	for _, id := range stringList(records[0], "types") {
		h.DerivedTypes[id] = true
	}
	return h, nil
}
