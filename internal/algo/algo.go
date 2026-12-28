// Package algo has the graph algorithms that Cypher is not made for: strongly
// connected components, layers, longest chains and reachability.
package algo

import (
	"cmp"
	"slices"
)

// Graph is a directed graph with the nodes 0 to len(Out)-1 and without parallel
// edges.
type Graph struct {
	Out, In [][]int32
	Edges   int
}

// New builds a graph with n nodes. Repeated edges count once.
func New(n int, edges [][2]int32) *Graph {
	g := &Graph{Out: make([][]int32, n), In: make([][]int32, n)}
	for _, e := range edges {
		g.Out[e[0]] = append(g.Out[e[0]], e[1])
	}
	for from := range g.Out {
		slices.Sort(g.Out[from])
		g.Out[from] = slices.Compact(g.Out[from])
		g.Edges += len(g.Out[from])
		for _, to := range g.Out[from] {
			g.In[to] = append(g.In[to], int32(from))
		}
	}
	return g
}

// Distances returns how many steps each node is away from the start along next,
// which is g.Out or g.In, and -1 for those that cannot be reached within
// maxDepth steps; zero means no limit. order lists the reached nodes, nearest
// first and beginning with the start.
func Distances(next [][]int32, start int32, maxDepth int) (distance []int32, order []int32) {
	distance = make([]int32, len(next))
	for i := range distance {
		distance[i] = -1
	}
	distance[start] = 0
	order = []int32{start}
	for i := 0; i < len(order); i++ {
		n := order[i]
		if maxDepth > 0 && int(distance[n]) == maxDepth {
			break
		}
		for _, m := range next[n] {
			if distance[m] < 0 {
				distance[m] = distance[n] + 1
				order = append(order, m)
			}
		}
	}
	return distance, order
}

// Reach counts the nodes that can be reached from each of the starts, without
// itself, and the distance of the farthest.
func Reach(next [][]int32, starts []int32) (count, depth []int) {
	count, depth = make([]int, len(starts)), make([]int, len(starts))
	seen := make([]int32, len(next)) // the last start, plus one, that got here
	var level, following []int32
	for i, start := range starts {
		mark := int32(i + 1)
		seen[start] = mark
		level = append(level[:0], start)
		for {
			following = following[:0]
			for _, n := range level {
				for _, m := range next[n] {
					if seen[m] != mark {
						seen[m] = mark
						following = append(following, m)
					}
				}
			}
			if len(following) == 0 {
				break
			}
			count[i] += len(following)
			depth[i]++
			level, following = following, level
		}
	}
	return count, depth
}

// Components are the strongly connected components of a graph: in one of more
// than one node, all depend on each other.
type Components struct {
	Of      []int32   // the component of each node
	Members [][]int32 // of each component, ascending
}

// StrongComponents finds the components with Tarjan's algorithm. They are
// numbered so that edges between components lead to lower numbers.
func StrongComponents(g *Graph) *Components {
	n := len(g.Out)
	c := &Components{Of: make([]int32, n)}
	index := make([]int32, n) // order of the visits, from 1; 0 if not visited
	low := make([]int32, n)
	onStack := make([]bool, n)
	var stack []int32
	type frame struct {
		node int32
		next int // edge to follow
	}
	var frames []frame // instead of recursion, which would go as deep as the graph
	visits := int32(0)
	visit := func(v int32) {
		visits++
		index[v], low[v] = visits, visits
		stack = append(stack, v)
		onStack[v] = true
		frames = append(frames, frame{node: v})
	}
	for root := range int32(n) {
		if index[root] != 0 {
			continue
		}
		visit(root)
		for len(frames) > 0 {
			f := &frames[len(frames)-1]
			v := f.node
			if f.next < len(g.Out[v]) {
				w := g.Out[v][f.next]
				f.next++
				if index[w] == 0 {
					visit(w)
				} else if onStack[w] {
					low[v] = min(low[v], index[w])
				}
				continue
			}
			frames = frames[:len(frames)-1]
			if len(frames) > 0 {
				parent := frames[len(frames)-1].node
				low[parent] = min(low[parent], low[v])
			}
			if low[v] == index[v] {
				var members []int32
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					c.Of[w] = int32(len(c.Members))
					members = append(members, w)
					if w == v {
						break
					}
				}
				slices.Sort(members)
				c.Members = append(c.Members, members)
			}
		}
	}
	return c
}

// Layers returns the layer of each component: 0 if it depends on nothing, else
// one more than the highest layer among what it depends on. It is the length of
// the longest chain of dependencies that starts there, a cycle being one step.
func Layers(g *Graph, c *Components) []int {
	layers := make([]int, len(c.Members))
	for i, members := range c.Members { // what they depend on comes first
		for _, n := range members {
			for _, m := range g.Out[n] {
				if d := c.Of[m]; d != int32(i) {
					layers[i] = max(layers[i], layers[d]+1)
				}
			}
		}
	}
	return layers
}

// LongestChain returns a chain of dependencies that starts in a component and is
// as long as its layer says. Consecutive nodes are linked by an edge: a chain
// that enters a cycle at one node and leaves it at another takes the shortest
// way between them, so that it can have more nodes than the layer.
func LongestChain(g *Graph, c *Components, layers []int, component int32) []int32 {
	// The edge that leads to the next lower layer; for the start of the chain any
	// node will do, and the one with the edge is best.
	step := func(component int32) (from, to int32) {
		for _, n := range c.Members[component] {
			for _, m := range g.Out[n] {
				if d := c.Of[m]; d != component && layers[d] == layers[component]-1 {
					return n, m
				}
			}
		}
		return -1, -1
	}
	entry := int32(-1)
	var chain []int32
	for layers[component] > 0 {
		from, to := step(component)
		if entry < 0 {
			entry = from
		}
		chain = append(chain, pathWithin(g, c, entry, from)...)
		entry, component = to, c.Of[to]
	}
	if entry < 0 {
		entry = c.Members[component][0]
	}
	return append(chain, entry)
}

// pathWithin returns a shortest path between two nodes of one component.
func pathWithin(g *Graph, c *Components, from, to int32) []int32 {
	if from == to {
		return []int32{from}
	}
	previous := map[int32]int32{from: from}
	queue := []int32{from}
	for i := 0; i < len(queue); i++ {
		n := queue[i]
		for _, m := range g.Out[n] {
			if _, seen := previous[m]; seen || c.Of[m] != c.Of[from] {
				continue
			}
			previous[m] = n
			if m == to {
				return walkBack(previous, from, to)
			}
			queue = append(queue, m)
		}
	}
	return nil // cannot happen within a component
}

func walkBack(previous map[int32]int32, from, to int32) []int32 {
	path := []int32{to}
	for n := to; n != from; {
		n = previous[n]
		path = append(path, n)
	}
	slices.Reverse(path)
	return path
}

// maxCycleStarts bounds the search for the shortest cycle in huge components.
const maxCycleStarts = 2000

// ShortestCycle returns a shortest cycle in a component of more than one node,
// starting with its best connected node. In a component of more than
// maxCycleStarts nodes only cycles through those with the most links are sure to
// be considered.
func ShortestCycle(g *Graph, c *Components, component int32) []int32 {
	starts := slices.Clone(c.Members[component])
	links := func(n int32) int { return len(g.Out[n]) + len(g.In[n]) }
	slices.SortStableFunc(starts, func(a, b int32) int { return cmp.Compare(links(b), links(a)) })
	starts = starts[:min(len(starts), maxCycleStarts)]

	var best []int32
	previous := map[int32]int32{}
	for _, start := range starts {
		clear(previous)
		level := []int32{start}
	search:
		for length := 1; len(level) > 0 && (best == nil || length < len(best)); length++ {
			var next []int32
			for _, n := range level {
				for _, m := range g.Out[n] {
					if m == start && n != start {
						best = walkBack(previous, start, n)
						break search
					}
					if _, seen := previous[m]; seen || m == start || c.Of[m] != component {
						continue
					}
					previous[m] = n
					next = append(next, m)
				}
			}
			level = next
		}
		if len(best) == 2 {
			break
		}
	}
	return best
}
