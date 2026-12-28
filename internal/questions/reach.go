package questions

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	pathpkg "path"
	"slices"
	"strconv"
	"strings"

	"langspider/internal/algo"
)

// Groups by distance: the start, then one for each step up to the last, which
// holds all beyond.
const maxLevelGroup = 6

func levelLabel(level, deepest int) string {
	switch {
	case level == 0:
		return "Start"
	case level == maxLevelGroup && deepest > maxLevelGroup:
		return fmt.Sprintf("%d or more steps", level)
	}
	return plural(level, "step", "steps")
}

func dependencies(ctx context.Context, q *query) (*Result, error) { return reachable(ctx, q, false) }
func dependents(ctx context.Context, q *query) (*Result, error)   { return reachable(ctx, q, true) }

func reachable(ctx context.Context, q *query, reverse bool) (*Result, error) {
	id, depth := q.text("node"), q.int("depth")
	l, err := q.links(ctx, id)
	if err != nil {
		return nil, err
	}
	start := l.Index[id]
	next := l.Out
	if reverse {
		next = l.In
	}
	distance, order := algo.Distances(next, start, depth)
	order = order[1:]

	deepest := 0
	if len(order) > 0 {
		deepest = int(distance[order[len(order)-1]])
	}
	breadth := make([]int, deepest+1)
	for _, n := range order {
		breadth[distance[n]]++
	}
	// Within a level the best connected come first.
	slices.SortStableFunc(order, func(a, b int32) int {
		return cmp.Or(cmp.Compare(distance[a], distance[b]), cmp.Compare(l.degree(b), l.degree(a)))
	})
	r := &Result{Columns: []string{"level", q.kind.noun}, TotalRows: len(order)}
	if q.calls() {
		r.Columns = append(r.Columns, "file")
	}
	for _, n := range order[:min(len(order), maxRows)] {
		row := []any{distance[n], l.value(n)}
		if q.calls() {
			row = append(row, l.Nodes[n].File)
		}
		r.Rows = append(r.Rows, row)
	}

	levels := Chart{Title: "Breadth by level", Ordered: true, Axis: "level", Unit: q.kind.nouns}
	widest := 0
	for level := 1; level <= deepest; level++ {
		levels.Bars = append(levels.Bars, Bar{strconv.Itoa(level), breadth[level]})
		if breadth[level] > breadth[widest] {
			widest = level
		}
	}
	verb := "needs"
	if reverse {
		verb = "is needed by"
	}
	within := ""
	if depth > 0 {
		within = " within " + plural(depth, "step", "steps")
	}
	if len(order) == 0 {
		r.Summary = fmt.Sprintf("%s %s no other %s.", name(&l.Nodes[start]), verb, q.kind.noun)
	} else {
		r.Summary = fmt.Sprintf("%s %s %s%s. The farthest is %s away, and the broadest level is %d with %s.",
			name(&l.Nodes[start]), verb, q.count(len(order)), within, plural(deepest, "step", "steps"), widest, q.count(breadth[widest]))
		r.Charts = append(r.Charts, levels)
		if places := q.places(l, order); len(places.Bars) > 1 {
			r.Charts = append(r.Charts, places)
		}
	}

	if r.Graph, err = q.subgraph(ctx, l, append([]int32{start}, order...)); err != nil {
		return nil, err
	}
	r.Highlight = Highlight{Root: id, Ordered: true, GroupOf: map[string]int{}}
	for level := 0; level <= min(deepest, maxLevelGroup); level++ {
		r.Highlight.Groups = append(r.Highlight.Groups, levelLabel(level, deepest))
	}
	for _, n := range r.Graph.Nodes {
		r.Highlight.GroupOf[n.ID] = min(int(distance[l.Index[n.ID]]), maxLevelGroup)
	}
	r.Cypher = "MATCH p = SHORTEST 1\n  " + q.match("x", id) + " " + q.steps("e", reverse, depth) + " " + q.any("n") +
		"\n" + strings.TrimSpace(where("n <> x", q.wanted("n"))) +
		"\nRETURN length(p) AS level, n AS " + q.kind.noun + ", p AS path\nORDER BY level"
	return r, nil
}

func (l *links) degree(n int32) int { return l.Nodes[n].InDegree + l.Nodes[n].OutDegree }

const maxPlaces = 8

// places counts nodes by where they are: files by directory and functions by package.
func (q *query) places(l *links, nodes []int32) Chart {
	c := Chart{Title: "By directory", Axis: "directory", Unit: q.kind.nouns}
	if q.packages() {
		return c
	}
	if q.calls() {
		c.Title, c.Axis = "By package", "package"
	}
	counts := map[string]int{}
	for _, i := range nodes {
		n := &l.Nodes[i]
		place := n.Package
		if !q.calls() {
			place = pathpkg.Dir(n.Path)
		}
		if place == "." || place == "" {
			place = "(root)"
		}
		counts[place]++
	}
	c.Bars = largest(counts, maxPlaces)
	return c
}

// largest returns the largest counts, and the sum of the others.
func largest(counts map[string]int, most int) []Bar {
	bars := make([]Bar, 0, len(counts))
	for label, n := range counts {
		bars = append(bars, Bar{label, n})
	}
	slices.SortFunc(bars, func(a, b Bar) int { return cmp.Or(cmp.Compare(b.Value, a.Value), strings.Compare(a.Label, b.Label)) })
	if len(bars) > most+1 {
		rest := Bar{Label: fmt.Sprintf("%d others", len(bars)-most)}
		for _, b := range bars[most:] {
			rest.Value += b.Value
		}
		bars = append(bars[:most], rest)
	}
	return bars
}

// layerChart counts nodes by layer.
func (q *query) layerChart(l *links, layerOf func(n int32) int) Chart {
	c := Chart{Title: "Breadth by layer", Ordered: true, Axis: "layer", Unit: q.kind.nouns}
	for n := range int32(len(l.Nodes)) {
		layer := layerOf(n)
		for len(c.Bars) <= layer {
			c.Bars = append(c.Bars, Bar{Label: strconv.Itoa(len(c.Bars))})
		}
		c.Bars[layer].Value++
	}
	return c
}

func longestChain(ctx context.Context, q *query) (*Result, error) {
	l, err := q.links(ctx)
	if err != nil {
		return nil, err
	}
	components := algo.StrongComponents(l.Graph)
	layers := algo.Layers(l.Graph, components)
	// The longest chains start where nothing leads to; others are parts of those.
	var order []int32
	for i, members := range components.Members {
		if !slices.ContainsFunc(members, func(n int32) bool {
			return slices.ContainsFunc(l.In[n], func(m int32) bool { return components.Of[m] != int32(i) })
		}) {
			order = append(order, int32(i))
		}
	}
	slices.SortFunc(order, func(a, b int32) int {
		return cmp.Or(cmp.Compare(layers[b], layers[a]), cmp.Compare(components.Members[a][0], components.Members[b][0]))
	})
	r := &Result{Columns: []string{"step", q.kind.noun, "cycle"},
		Cypher: q.edgeList("The links. LangSpider collapses the cycles and finds the longest chain itself,\n// as Cypher would have to try every path.")}
	if q.int("chains") > 1 {
		r.Columns = append([]string{"chain"}, r.Columns...)
	}
	if len(order) == 0 || layers[order[0]] == 0 {
		r.Summary = fmt.Sprintf("No %s depends on another.", q.kind.noun)
		return r, nil
	}
	var paths [][]string
	var shown []int32
	seen := map[int32]bool{}
	for i, component := range order[:min(len(order), q.int("chains"))] {
		if layers[component] == 0 {
			break
		}
		chain := algo.LongestChain(l.Graph, components, layers, component)
		paths = append(paths, l.ids(chain))
		step := 0
		for k, n := range chain {
			if k > 0 && components.Of[n] != components.Of[chain[k-1]] {
				step++
			}
			cycle := any(nil)
			if size := len(components.Members[components.Of[n]]); size > 1 {
				cycle = "in a cycle group of " + grouped(size)
			}
			row := []any{step, l.value(n), cycle}
			if q.int("chains") > 1 {
				row = append([]any{i + 1}, row...)
			}
			r.Rows = append(r.Rows, row)
			if !seen[n] {
				seen[n] = true
				shown = append(shown, n)
			}
		}
	}
	first, last := &l.Nodes[l.Index[paths[0][0]]], &l.Nodes[l.Index[paths[0][len(paths[0])-1]]]
	r.Summary = fmt.Sprintf("The graph is %s deep. The longest chain leads from %s to %s", plural(layers[order[0]], "step", "steps"), name(first), name(last))
	if extra := len(paths[0]) - 1 - layers[order[0]]; extra > 0 {
		r.Summary += fmt.Sprintf(", with %s more inside of cycles", plural(extra, "step", "steps"))
	}
	r.Summary += "."
	r.Charts = append(r.Charts, q.layerChart(l, func(n int32) int { return layers[components.Of[n]] }))

	if r.Graph, err = q.subgraph(ctx, l, shown); err != nil {
		return nil, err
	}
	r.Highlight = Highlight{Path: onPaths(r.Graph, paths...), Groups: []string{"On the chain", "In a cycle"}, GroupOf: map[string]int{}}
	if len(paths) == 1 {
		r.Highlight.Chain = paths[0]
	}
	for _, n := range shown {
		group := 0
		if len(components.Members[components.Of[n]]) > 1 {
			group = 1
		}
		r.Highlight.GroupOf[l.Nodes[n].ID] = group
	}
	return r, nil
}

func profile(ctx context.Context, q *query) (*Result, error) {
	l, err := q.links(ctx)
	if err != nil {
		return nil, err
	}
	n := len(l.Nodes)
	r := &Result{Columns: []string{"measure", "value", q.kind.noun}, Cypher: q.profileCypher()}
	if n == 0 {
		r.Summary = fmt.Sprintf("There are no %s.", q.kind.nouns)
		return r, nil
	}
	components := algo.StrongComponents(l.Graph)
	layers := algo.Layers(l.Graph, components)
	layerOf := func(n int32) int { return layers[components.Of[n]] }
	edges, unconnected, cyclic, deepest := 0, 0, 0, 0
	mostIn, mostOut, top := int32(0), int32(0), int32(0)
	for i := range int32(n) {
		node := &l.Nodes[i]
		edges += node.OutDegree
		if node.InDegree+node.OutDegree == 0 {
			unconnected++
		}
		if len(components.Members[components.Of[i]]) > 1 {
			cyclic++
		}
		if layerOf(i) > deepest {
			deepest, top = layerOf(i), i
		}
		if node.InDegree > l.Nodes[mostIn].InDegree {
			mostIn = i
		}
		if node.OutDegree > l.Nodes[mostOut].OutDegree {
			mostOut = i
		}
	}
	chart := q.layerChart(l, layerOf)
	widest := 0
	for i, b := range chart.Bars {
		if b.Value > chart.Bars[widest].Value {
			widest = i
		}
	}
	average := float64(edges) / float64(n)
	density := 0.0
	if n > 1 {
		density = float64(edges) / (float64(n) * float64(n-1))
	}
	round := func(v float64, digits int) any { return json.Number(strconv.FormatFloat(v, 'f', digits, 64)) }
	r.Rows = [][]any{
		{q.kind.nouns, n, nil},
		{"links", edges, nil},
		{"depth: the highest layer", deepest, l.value(top)},
		{"breadth: most in one layer", chart.Bars[widest].Value, nil},
		{"average fan-in and fan-out", round(average, 2), nil},
		{"highest fan-in", l.Nodes[mostIn].InDegree, l.value(mostIn)},
		{"highest fan-out", l.Nodes[mostOut].OutDegree, l.value(mostOut)},
		{"density: share of all possible links", round(density, 6), nil},
		{"in cycles", cyclic, nil},
		{"without any link", unconnected, nil},
	}
	r.Charts = []Chart{chart}
	r.Summary = fmt.Sprintf("%s in %s. Layer %d is the broadest with %s, and each has %.1f links on average.",
		q.count(n), plural(len(chart.Bars), "layer", "layers"), widest, grouped(chart.Bars[widest].Value), average)
	return r, nil
}

func (q *query) profileCypher() string {
	return "// Fan-in and fan-out. LangSpider finds the layers itself.\n" +
		"MATCH " + q.match("n", "") + where(q.wanted("n")) + "\n" +
		"WITH n, " + q.degree("n", true) + " AS fanIn, " + q.degree("n", false) + " AS fanOut\n" +
		"RETURN count(n) AS " + q.kind.nouns + ", sum(fanOut) AS links, max(fanIn) AS highestFanIn, max(fanOut) AS highestFanOut,\n" +
		"       avg(1.0 * fanOut) AS averageFanOut"
}

// degree counts the links of a node other than to itself.
func (q *query) degree(variable string, in bool) string {
	return "COUNT { (" + variable + ")" + q.link("e", in) + q.any("m") + where("m <> "+variable, q.wanted("m")) + " }"
}
