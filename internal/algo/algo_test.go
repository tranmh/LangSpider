package algo

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

// A chain into a cycle of three and out of it at another node, a short cut past
// it, a self-loop, and a node on its own:
//
//	0 -> 1 -> 2 -> 3 -> 1,  3 -> 4 -> 5,  0 -> 5,  5 -> 5,  6
var sample = [][2]int32{{0, 1}, {1, 2}, {2, 3}, {3, 1}, {3, 4}, {4, 5}, {0, 5}, {5, 5}, {0, 1}}

func TestSample(t *testing.T) {
	g := New(7, sample)
	if g.Edges != 8 || !reflect.DeepEqual(g.Out[0], []int32{1, 5}) || !reflect.DeepEqual(g.In[1], []int32{0, 3}) {
		t.Errorf("graph %+v", g)
	}

	distance, order := Distances(g.Out, 0, 0)
	if want := []int32{0, 1, 2, 3, 4, 1, -1}; !reflect.DeepEqual(distance, want) || len(order) != 6 || order[0] != 0 {
		t.Errorf("distances %v, order %v", distance, order)
	}
	if distance, _ := Distances(g.Out, 0, 2); !reflect.DeepEqual(distance, []int32{0, 1, 2, -1, -1, 1, -1}) {
		t.Errorf("distances to depth 2: %v", distance)
	}
	if distance, _ := Distances(g.In, 4, 0); !reflect.DeepEqual(distance, []int32{4, 3, 2, 1, 0, -1, -1}) {
		t.Errorf("distances against the edges: %v", distance)
	}
	count, depth := Reach(g.Out, []int32{0, 1, 5, 6})
	if !reflect.DeepEqual(count, []int{5, 4, 0, 0}) || !reflect.DeepEqual(depth, []int{4, 4, 0, 0}) {
		t.Errorf("reach %v, depth %v", count, depth)
	}

	c := StrongComponents(g)
	if len(c.Members) != 5 || !reflect.DeepEqual(c.Members[c.Of[1]], []int32{1, 2, 3}) {
		t.Errorf("components %+v", c)
	}
	layers := Layers(g, c)
	byNode := make([]int, 7)
	for n := range byNode {
		byNode[n] = layers[c.Of[n]]
	}
	if want := []int{3, 2, 2, 2, 1, 0, 0}; !reflect.DeepEqual(byNode, want) {
		t.Errorf("layers %v, want %v", byNode, want)
	}
	// Through the cycle from where it is entered to where it is left.
	if chain := LongestChain(g, c, layers, c.Of[0]); !reflect.DeepEqual(chain, []int32{0, 1, 2, 3, 4, 5}) {
		t.Errorf("chain %v", chain)
	}
	if chain := LongestChain(g, c, layers, c.Of[2]); !reflect.DeepEqual(chain, []int32{3, 4, 5}) {
		t.Errorf("chain from the cycle %v", chain)
	}
	if chain := LongestChain(g, c, layers, c.Of[6]); !reflect.DeepEqual(chain, []int32{6}) {
		t.Errorf("chain of one %v", chain)
	}
	if cycle := ShortestCycle(g, c, c.Of[1]); len(cycle) != 3 {
		t.Errorf("cycle %v", cycle)
	}
}

func TestShortestCycle(t *testing.T) {
	// A cycle of four with a short cut that makes one of two, and self-loops,
	// which do not count.
	g := New(4, [][2]int32{{0, 1}, {1, 2}, {2, 3}, {3, 0}, {3, 2}, {0, 0}, {1, 1}})
	cycle := ShortestCycle(g, StrongComponents(g), 0)
	slices.Sort(cycle)
	if !reflect.DeepEqual(cycle, []int32{2, 3}) {
		t.Errorf("got %v", cycle)
	}
}

// Compares with slow but obvious ways of finding the same.
func TestRandomGraphs(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 300 {
		n := 2 + r.IntN(12)
		edges := make([][2]int32, r.IntN(2*n))
		for i := range edges {
			edges[i] = [2]int32{int32(r.IntN(n)), int32(r.IntN(n))}
		}
		g := New(n, edges)
		// Floyd-Warshall
		const far = 1000
		d := make([][]int, n)
		for i := range d {
			d[i] = slices.Repeat([]int{far}, n)
			for _, j := range g.Out[i] {
				d[i][j] = 1
			}
		}
		for k := range n {
			for i := range n {
				for j := range n {
					d[i][j] = min(d[i][j], d[i][k]+d[k][j])
				}
			}
		}
		c := StrongComponents(g)
		layers := Layers(g, c)
		// The longest path without repeated components, by trying all.
		var longest func(i int) int
		longest = func(i int) int {
			best := 0
			for j := range n {
				if d[i][j] < far && d[j][i] == far && i != j {
					best = max(best, 1+longest(j))
				}
			}
			return best
		}
		for i := range n {
			distance, _ := Distances(g.Out, int32(i), 0)
			count, _ := Reach(g.Out, []int32{int32(i)})
			reached := 0
			for j := range n {
				if i == j {
					continue
				}
				if d[i][j] < far {
					reached++
				}
				if want := d[i][j]; int(distance[j]) != want && !(want == far && distance[j] == -1) {
					t.Fatalf("%v: distance %d to %d is %d, want %d", edges, i, j, distance[j], want)
				}
				if same := d[i][j] < far && d[j][i] < far; same != (c.Of[i] == c.Of[j]) {
					t.Fatalf("%v: components of %d and %d", edges, i, j)
				}
			}
			if count[0] != reached {
				t.Fatalf("%v: %d reaches %d, want %d", edges, i, count[0], reached)
			}
			if got, want := layers[c.Of[i]], longest(i); got != want {
				t.Fatalf("%v: layer of %d is %d, want %d", edges, i, got, want)
			}
		}
		for i, members := range c.Members {
			chain := LongestChain(g, c, layers, int32(i))
			components := map[int32]bool{}
			for k, node := range chain {
				components[c.Of[node]] = true
				if k > 0 && !slices.Contains(g.Out[chain[k-1]], node) {
					t.Fatalf("%v: chain %v is broken", edges, chain)
				}
			}
			if len(components) != layers[i]+1 {
				t.Fatalf("%v: chain %v has %d components, want %d", edges, chain, len(components), layers[i]+1)
			}
			if len(members) < 2 {
				continue
			}
			want := far
			for _, a := range members {
				for _, b := range members {
					if a != b {
						want = min(want, d[a][b]+d[b][a])
					}
				}
			}
			cycle := ShortestCycle(g, c, int32(i))
			for k, node := range cycle {
				if !slices.Contains(g.Out[node], cycle[(k+1)%len(cycle)]) {
					t.Fatalf("%v: cycle %v is broken", edges, cycle)
				}
			}
			if len(cycle) != want {
				t.Fatalf("%v: cycle %v, want length %d", edges, cycle, want)
			}
		}
	}
}
