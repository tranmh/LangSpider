package questions

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"langspider/internal/algo"
	"langspider/internal/cypher"
	"langspider/internal/graph"
)

// kind is one of the graphs.
type kind struct {
	node        string // kind of the nodes
	label, rel  string // in Cypher
	noun, nouns string
}

var kinds = map[string]kind{
	"files":    {"file", "File", "IMPORTS", "file", "files"},
	"packages": {"package", "Package", "DEPENDS_ON", "package", "packages"},
	"calls":    {"function", "Function", "CALLS", "function", "functions"},
}

// query is a question that is being answered.
type query struct {
	db     DB
	repo   string
	params map[string]any
	kind   kind
}

func (q *query) int(name string) int     { return q.params[name].(int) }
func (q *query) text(name string) string { return q.params[name].(string) }
func (q *query) flag(name string) bool   { return q.params[name].(bool) }
func (q *query) external() bool          { b, _ := q.params["external"].(bool); return b }
func (q *query) confidence() string      { s, _ := q.params["confidence"].(string); return s }
func (q *query) calls() bool             { return q.kind.node == "function" }
func (q *query) packages() bool          { return q.kind.node == "package" }
func (q *query) count(n int) string      { return plural(n, q.kind.noun, q.kind.nouns) }

// links reads the whole graph, with the packages in keep in any case.
func (q *query) links(ctx context.Context, keep ...string) (*links, error) {
	l, err := q.db.ReadLinks(ctx, q.repo, graph.LinkFilter{
		Kind: q.kind.node, MinConfidence: q.confidence(), External: q.external(), Keep: keep,
	})
	if err != nil {
		return nil, err
	}
	g := &links{Links: l, Graph: algo.New(len(l.Nodes), l.Edges)}
	for _, id := range keep {
		if _, ok := l.Index[id]; !ok {
			return nil, graph.ErrNodeNotFound
		}
	}
	return g, nil
}

type links struct {
	*graph.Links
	*algo.Graph
}

func (l *links) value(n int32) graph.NodeValue { return l.Nodes[n].Value() }

func (l *links) ids(nodes []int32) []string {
	ids := make([]string, len(nodes))
	for i, n := range nodes {
		ids[i] = l.Nodes[n].ID
	}
	return ids
}

// subgraph returns the first nodes that fit on the canvas and the edges among them.
func (q *query) subgraph(ctx context.Context, l *links, nodes []int32) (*graph.Graph, error) {
	shown := nodes[:min(len(nodes), maxShown)]
	g, err := q.db.Subgraph(ctx, q.repo, l.ids(shown), q.confidence())
	if err != nil {
		return nil, err
	}
	g.Total.Nodes = len(nodes)
	g.Truncated = len(shown) < len(nodes)
	return g, nil
}

// onPaths keeps the edges of a graph that link consecutive nodes of one of the
// paths, and returns their ids.
func onPaths(g *graph.Graph, paths ...[]string) []string {
	steps := map[[2]string]bool{}
	for _, path := range paths {
		for i := 1; i < len(path); i++ {
			steps[[2]string{path[i-1], path[i]}] = true
		}
	}
	g.Edges = slices.DeleteFunc(g.Edges, func(e graph.Edge) bool { return !steps[[2]string{e.Source, e.Target}] })
	g.Total.Edges = len(g.Edges)
	return edgeIDs(g.Edges)
}

func edgeIDs(edges []graph.Edge) []string {
	ids := make([]string, len(edges))
	for i, e := range edges {
		ids[i] = e.ID
	}
	return ids
}

// name is what people call a node.
func name(n *graph.Node) string {
	switch {
	case n.FunctionKind == "module":
		return "top-level code of " + n.Path
	case n.QualifiedName != "":
		return n.QualifiedName
	case n.Path != "":
		return n.Path
	case n.Label == ".":
		return "the root package"
	}
	return n.Label
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return grouped(n) + " " + many
}

func grouped(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// Cypher

// match is a node pattern for one node, or without an id for all of the repo.
func (q *query) match(variable, id string) string {
	key := ""
	if id != "" {
		_, rest, _ := strings.Cut(id, ":")
		switch q.kind.node {
		case "file":
			key = ", path: " + cypher.String(rest)
		case "function":
			key = ", id: " + cypher.String(rest)
		case "package":
			language, name, _ := strings.Cut(rest, ":")
			key = ", name: " + cypher.String(name) + ", language: " + cypher.String(language)
		}
	}
	return fmt.Sprintf("(%s:%s {repo: $repo%s})", variable, q.kind.label, key)
}

// key identifies a node within the repo. Ordering by it last makes a query with a
// limit choose the same of several equals as the answer, which is in this order.
func (q *query) key(variable string) string {
	switch q.kind.node {
	case "file":
		return variable + ".path"
	case "package":
		return variable + ".language + ':' + " + variable + ".name"
	}
	return variable + ".id"
}

// any is a node pattern without a condition, for the other end of a link.
func (q *query) any(variable string) string { return "(" + variable + ":" + q.kind.label + ")" }

// sure is the condition on the confidence of a call, if there is one.
func (q *query) sure(variable string) string {
	if !q.calls() {
		return ""
	}
	switch q.confidence() {
	case "exact":
		return variable + ".confidence = 'exact'"
	case "import":
		return variable + ".confidence IN ['exact', 'import']"
	}
	return ""
}

// wanted is the condition on a package, if there is one.
func (q *query) wanted(variable string) string {
	switch {
	case !q.packages():
		return ""
	case q.external():
		return "NOT " + variable + ".builtin"
	}
	return variable + ".kind = 'internal'"
}

// where joins those of the conditions that are not empty.
func where(conditions ...string) string {
	conditions = slices.DeleteFunc(conditions, func(c string) bool { return c == "" })
	if len(conditions) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(conditions, " AND ")
}

// link is a relationship pattern with its condition inside.
func (q *query) link(variable string, reverse bool) string {
	r := "[" + variable + ":" + q.kind.rel + where(q.sure(variable)) + "]"
	if reverse {
		return "<-" + r + "-"
	}
	return "-" + r + "->"
}

// steps repeats a link, up to depth times or without a limit.
func (q *query) steps(variable string, reverse bool, depth int) string {
	times := "+"
	if depth > 0 {
		times = fmt.Sprintf("{1,%d}", depth)
	}
	return "(()" + q.link(variable, reverse) + "())" + times
}

// edgeList is the query behind the answers that are calculated in Go.
func (q *query) edgeList(comment string) string {
	return "// " + comment + "\n" +
		"MATCH " + q.match("a", "") + q.link("e", false) + q.any("b") + where(q.wanted("b")) + "\n" +
		"RETURN a, e, b"
}
