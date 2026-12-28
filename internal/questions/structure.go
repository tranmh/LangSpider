package questions

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"langspider/internal/algo"
	"langspider/internal/graph"
)

func fan(ctx context.Context, q *query) (*Result, error) {
	l, err := q.links(ctx)
	if err != nil {
		return nil, err
	}
	by := q.text("by")
	value := func(n int32) int {
		switch by {
		case "in":
			return l.Nodes[n].InDegree
		case "out":
			return l.Nodes[n].OutDegree
		}
		return l.degree(n)
	}
	top := l.top(q.int("limit"), value)
	r := &Result{Columns: []string{q.kind.noun, "fan-in", "fan-out"}}
	if q.packages() {
		r.Columns = append(r.Columns, "instability")
	}
	for _, i := range top {
		n := &l.Nodes[i]
		row := []any{n.Value(), n.InDegree, n.OutDegree}
		if q.packages() {
			row = append(row, json.Number(fmt.Sprintf("%.2f", float64(n.OutDegree)/float64(l.degree(i)))))
		}
		r.Rows = append(r.Rows, row)
	}
	if len(top) == 0 {
		r.Summary = fmt.Sprintf("No %s depends on another.", q.kind.noun)
	} else {
		n := &l.Nodes[top[0]]
		r.Summary = fmt.Sprintf("%s is on top: %s depend on it, and it depends on %s.", name(n), q.count(n.InDegree), q.count(n.OutDegree))
		if n.InDegree == 1 {
			r.Summary = strings.Replace(r.Summary, "depend on it", "depends on it", 1)
		}
	}
	if r.Graph, err = q.subgraph(ctx, l, top); err != nil {
		return nil, err
	}
	order := map[string]string{"in": "fanIn", "out": "fanOut", "both": "fanIn + fanOut"}[by]
	r.Cypher = "MATCH " + q.match("n", "") + where(q.wanted("n")) + "\n" +
		"WITH n, " + q.degree("n", true) + " AS fanIn,\n     " + q.degree("n", false) + " AS fanOut\n" +
		"WHERE " + order + " > 0\n" +
		"RETURN n AS " + q.kind.noun + ", fanIn, fanOut"
	if q.packages() {
		r.Cypher += ", round(1.0 * fanOut / (fanIn + fanOut), 2) AS instability"
	}
	r.Cypher += fmt.Sprintf("\nORDER BY %s DESC, %s LIMIT %d", order, q.key(q.kind.noun), q.int("limit"))
	return r, nil
}

// top returns the nodes with the highest values above zero.
func (l *links) top(limit int, value func(n int32) int) []int32 {
	var nodes []int32
	values := make([]int, len(l.Nodes))
	for n := range int32(len(l.Nodes)) {
		if values[n] = value(n); values[n] > 0 {
			nodes = append(nodes, n)
		}
	}
	slices.SortStableFunc(nodes, func(a, b int32) int { return cmp.Compare(values[b], values[a]) })
	return nodes[:min(len(nodes), limit)]
}

func cycles(ctx context.Context, q *query) (*Result, error) {
	l, err := q.links(ctx)
	if err != nil {
		return nil, err
	}
	components := algo.StrongComponents(l.Graph)
	var groups []int32
	several, inCycles, selfCalls := 0, 0, 0
	for i, members := range components.Members {
		n := members[0]
		switch {
		case len(members) > 1:
			several++
			inCycles += len(members)
			groups = append(groups, int32(i))
		case q.calls() && slices.Contains(l.Out[n], n):
			selfCalls++
			if q.flag("self") {
				groups = append(groups, int32(i))
			}
		}
	}
	size := func(component int32) int { return len(components.Members[component]) }
	slices.SortStableFunc(groups, func(a, b int32) int {
		return cmp.Or(cmp.Compare(size(b), size(a)), cmp.Compare(components.Members[a][0], components.Members[b][0]))
	})
	total := len(groups)
	groups = groups[:min(total, q.int("limit"))]

	r := &Result{Columns: []string{"group", "size", "shortest cycle"}, Highlight: Highlight{GroupOf: map[string]int{}}}
	var shown []int32
	var paths [][]string
	for i, component := range groups {
		members := components.Members[component]
		cycle := []int32{members[0]}
		if len(members) > 1 {
			cycle = algo.ShortestCycle(l.Graph, components, component)
		}
		cycle = append(cycle, cycle[0])
		steps := make([]any, len(cycle))
		for k, n := range cycle {
			steps[k] = l.value(n)
		}
		r.Rows = append(r.Rows, []any{i + 1, len(members), map[string]any{"_path": steps}})
		paths = append(paths, l.ids(cycle))
		r.Highlight.Groups = append(r.Highlight.Groups, fmt.Sprintf("%d · around %s", i+1, name(&l.Nodes[cycle[0]])))
		// The cycle itself first, as not all of a large group may fit.
		for _, n := range append(cycle[:len(cycle)-1:len(cycle)-1], members...) {
			if _, known := r.Highlight.GroupOf[l.Nodes[n].ID]; !known {
				r.Highlight.GroupOf[l.Nodes[n].ID] = i
				shown = append(shown, n)
			}
		}
	}
	switch {
	case several == 0 && selfCalls == 0:
		r.Summary = fmt.Sprintf("There are no cycles: the %s form layers.", q.kind.nouns)
	case several == 0:
		r.Summary = fmt.Sprintf("There are no cycles of several functions, but %s that call themselves.", q.count(selfCalls))
	default:
		r.Summary = fmt.Sprintf("%s with %s.", plural(several, "cycle group", "cycle groups"), q.count(inCycles))
		if several > 1 {
			r.Summary += fmt.Sprintf(" The largest has %s.", grouped(size(groups[0])))
		}
		if selfCalls > 0 {
			r.Summary += fmt.Sprintf(" Besides, %s call themselves directly.", q.count(selfCalls))
		}
	}
	r.TotalRows = total
	if r.Graph, err = q.subgraph(ctx, l, shown); err != nil {
		return nil, err
	}
	onCycle := map[[2]string]bool{}
	for _, path := range paths {
		for k := 1; k < len(path); k++ {
			onCycle[[2]string{path[k-1], path[k]}] = true
		}
	}
	for _, e := range r.Graph.Edges {
		if onCycle[[2]string{e.Source, e.Target}] {
			r.Highlight.Path = append(r.Highlight.Path, e.ID)
		}
	}
	r.Cypher = "// Cycles of two and three. LangSpider finds those of any length itself.\n" +
		"MATCH p = " + q.match("a", "") + q.link("e", false) + q.any("b") + "(()" + q.link("f", false) + "()){1,2}(a)\n" +
		"WHERE a <> b\nRETURN p LIMIT 100"
	return r, nil
}

func shortestPath(ctx context.Context, q *query) (*Result, error) {
	from, to := q.text("from"), q.text("to")
	if from == to {
		return nil, &ParamError{"From and To must differ"}
	}
	ends, err := q.db.Subgraph(ctx, q.repo, []string{from, to}, q.confidence())
	if err != nil {
		return nil, err
	}
	if len(ends.Nodes) < 2 {
		return nil, graph.ErrNodeNotFound
	}
	r := &Result{Columns: []string{"path", "step", q.kind.noun}}
	r.Cypher = "MATCH " + q.match("a", from) + "\nMATCH " + q.match("b", to) +
		"\nMATCH p = ALL SHORTEST (a) " + q.steps("e", false, 0) + " (b)\nRETURN p AS path"
	limit := q.int("paths")
	found, err := q.db.RunReadOnly(ctx, q.repo, r.Cypher, nil, graph.QueryLimits{Timeout: graph.DefaultQueryLimits.Timeout, Rows: limit, Bytes: graph.DefaultQueryLimits.Bytes})
	if err != nil {
		return nil, err
	}
	a, b := name(&ends.Nodes[0]), name(&ends.Nodes[1])
	if len(found.Rows) == 0 {
		r.Summary = fmt.Sprintf("%s does not depend on %s, not even through others.", a, b)
		return r, nil
	}
	length := 0
	r.Highlight = Highlight{Root: from, Groups: []string{"From", "Between", "To"}, GroupOf: map[string]int{}}
	for i, row := range found.Rows {
		steps, _ := row[0].(map[string]any)["_path"].([]any)
		var ids []string
		for _, step := range steps {
			if n, ok := step.(graph.NodeValue); ok {
				r.Rows = append(r.Rows, []any{i + 1, len(ids), n})
				ids = append(ids, n.ID)
				r.Highlight.GroupOf[n.ID] = 1
			}
		}
		length = len(ids) - 1
		if len(found.Rows) == 1 {
			r.Highlight.Chain = ids
		}
	}
	r.Highlight.GroupOf[from], r.Highlight.GroupOf[to] = 0, 2
	r.Graph = found.Graph
	r.Highlight.Path = edgeIDs(r.Graph.Edges)
	ways := "by a single path"
	switch {
	case found.Stats.Truncated:
		ways = fmt.Sprintf("by more than %s of this length", plural(limit, "path", "paths"))
	case len(found.Rows) > 1:
		ways = fmt.Sprintf("by %d paths of this length", len(found.Rows))
	}
	r.Summary = fmt.Sprintf("%s depends on %s in %s, %s.", a, b, plural(length, "step", "steps"), ways)
	r.Cypher += fmt.Sprintf(" LIMIT %d", limit)
	return r, nil
}

func common(ctx context.Context, q *query) (*Result, error) {
	idA, idB, depth := q.text("a"), q.text("b"), q.int("depth")
	reverse := q.text("direction") == "dependents"
	if idA == idB {
		return nil, &ParamError{"A and B must differ"}
	}
	l, err := q.links(ctx, idA, idB)
	if err != nil {
		return nil, err
	}
	a, b := l.Index[idA], l.Index[idB]
	next, back := l.Out, l.In
	if reverse {
		next, back = l.In, l.Out
	}
	fromA, _ := algo.Distances(next, a, depth)
	fromB, _ := algo.Distances(next, b, depth)
	var shared []int32
	for n := range int32(len(l.Nodes)) {
		if n != a && n != b && fromA[n] > 0 && fromB[n] > 0 {
			shared = append(shared, n)
		}
	}
	slices.SortStableFunc(shared, func(x, y int32) int {
		return cmp.Or(cmp.Compare(fromA[x]+fromB[x], fromA[y]+fromB[y]), cmp.Compare(l.degree(y), l.degree(x)))
	})
	r := &Result{Columns: []string{q.kind.noun, "steps from A", "steps from B"}, TotalRows: len(shared)}
	for _, n := range shared[:min(len(shared), maxRows)] {
		r.Rows = append(r.Rows, []any{l.value(n), fromA[n], fromB[n]})
	}
	what := "need"
	if reverse {
		what = "are both needed by"
	}
	within := " directly"
	if depth != 1 {
		within = ""
		if depth > 0 {
			within = " within " + plural(depth, "step", "steps")
		}
	}
	number := q.count(len(shared))
	if len(shared) == 0 {
		number = "no common " + q.kind.noun
	} else if !reverse {
		what = "both need"
	}
	r.Summary = fmt.Sprintf("%s and %s %s %s%s.", name(&l.Nodes[a]), name(&l.Nodes[b]), what, number, within)

	// Those in common, and one way to each from both A and B.
	r.Highlight = Highlight{Groups: []string{"A", "B", "In common", "On the way"}, GroupOf: map[string]int{idA: 0, idB: 1}}
	shown := []int32{a, b}
	for _, n := range shared {
		r.Highlight.GroupOf[l.Nodes[n].ID] = 2
	}
	shown = append(shown, shared[:min(len(shared), maxShown/2)]...)
	var paths [][]string
	for _, n := range shown[2:] {
		for _, distance := range [][]int32{fromA, fromB} {
			for m := n; distance[m] > 0; {
				i := slices.IndexFunc(back[m], func(p int32) bool { return distance[p] == distance[m]-1 })
				p := back[m][i]
				step := []string{l.Nodes[p].ID, l.Nodes[m].ID}
				if reverse {
					slices.Reverse(step)
				}
				paths = append(paths, step)
				if _, known := r.Highlight.GroupOf[l.Nodes[p].ID]; !known {
					r.Highlight.GroupOf[l.Nodes[p].ID] = 3
					shown = append(shown, p)
				}
				m = p
			}
		}
	}
	if len(shared) > 0 {
		if r.Graph, err = q.subgraph(ctx, l, shown); err != nil {
			return nil, err
		}
		onPaths(r.Graph, paths...)
	}
	r.Cypher = "MATCH " + q.match("a", idA) + "\nMATCH " + q.match("b", idB) + "\n"
	if depth == 1 {
		r.Cypher += "MATCH (a)" + q.link("e", reverse) + q.any("n") + q.link("f", !reverse) + "(b)" + where("n <> a", "n <> b", q.wanted("n")) +
			"\nRETURN DISTINCT n AS " + q.kind.noun + ", 1 AS stepsFromA, 1 AS stepsFromB"
	} else {
		r.Cypher += "MATCH p = SHORTEST 1 (a) " + q.steps("e", reverse, depth) + " " + q.any("n") + where("n <> a", "n <> b", q.wanted("n")) +
			"\nWITH b, n, length(p) AS stepsFromA" +
			"\nMATCH p = SHORTEST 1 (b) " + q.steps("e", reverse, depth) + " (n)" +
			"\nRETURN n AS " + q.kind.noun + ", stepsFromA, length(p) AS stepsFromB\nORDER BY stepsFromA + stepsFromB"
	}
	return r, nil
}
