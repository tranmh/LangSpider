package questions

const (
	depthBreadth = "Depth and breadth"
	structure    = "Structure"
	hygiene      = "Hygiene"
)

var allViews = []string{"files", "packages", "calls"}

// Parameters that several questions share

func on(views ...string) Param {
	labels := map[string]string{"files": "File imports", "packages": "Package dependencies", "calls": "Function calls"}
	p := Param{Name: "on", Label: "Graph", Type: "enum", Default: views[0]}
	for _, v := range views {
		p.Options = append(p.Options, Option{v, labels[v]})
	}
	return p
}

func node(name, label string) Param { return Param{Name: name, Label: label, Type: "node"} }

func number(name, label string, standard, min, max int, zero string) Param {
	return Param{Name: name, Label: label, Type: "int", Default: standard, Min: min, Max: max, Zero: zero}
}

func flag(name, label string, standard bool, views ...string) Param {
	return Param{Name: name, Label: label, Type: "bool", Default: standard, Views: views}
}

func choice(name, label string, options ...Option) Param {
	return Param{Name: name, Label: label, Type: "enum", Default: options[0].Value, Options: options}
}

func confidence(standard string) Param {
	return Param{Name: "confidence", Label: "Least certain calls", Type: "enum", Default: standard, Views: []string{"calls"},
		Options: []Option{{"exact", "Certain"}, {"import", "Likely"}, {"name", "Guess"}}}
}

func external(standard bool) Param {
	return flag("external", "External packages", standard, "packages")
}

// catalogue is in the order in which the questions are shown.
var catalogue = []Question{
	{
		ID: "dependencies", Group: depthBreadth, Views: allViews, run: dependencies,
		Title: "What does it depend on?",
		Description: "Everything that a file, package or function needs, directly or through others, by distance. " +
			"The breadth of a level is the number of nodes at that distance.",
		Params: []Param{on(allViews...), node("node", "Start"), number("depth", "Depth", 3, 0, 50, "no limit"), confidence("import"), external(true)},
	},
	{
		ID: "dependents", Group: depthBreadth, Views: allViews, run: dependents,
		Title: "What depends on it?",
		Description: "Everything that needs a file, package or function, directly or through others: what a change of it may affect. " +
			"With no depth limit this is its full impact.",
		Params: []Param{on(allViews...), node("node", "Target"), number("depth", "Depth", 3, 0, 50, "no limit"), confidence("import"), external(true)},
	},
	{
		ID: "longest-chain", Group: depthBreadth, Views: allViews, run: longestChain,
		Title: "Longest dependency chain",
		Description: "How deep the graph is: the longest sequence in which each needs the next. A cycle counts as one step, " +
			"but the chain lists the nodes that lead through it.",
		Params: []Param{on(allViews...), number("chains", "Chains", 1, 1, 10, ""), confidence("import"), external(false)},
	},
	{
		ID: "profile", Group: depthBreadth, Views: allViews, run: profile,
		Title: "Depth and breadth profile",
		Description: "The shape of the whole graph. Layer 0 depends on nothing, and every other node is one layer above the " +
			"highest one that it needs.",
		Params: []Param{on(allViews...), confidence("import"), external(false)},
	},
	{
		ID: "fan", Group: structure, Views: allViews, run: fan,
		Title: "Most connected",
		Description: "Ranking by fan-in, what depends on it, or fan-out, what it depends on. The instability of a package is " +
			"fan-out / (fan-in + fan-out): 0 if others only depend on it, 1 if it only depends on others.",
		Params: []Param{on(allViews...), choice("by", "Order by", Option{"in", "Fan-in"}, Option{"out", "Fan-out"}, Option{"both", "Both"}),
			number("limit", "Results", 25, 1, 500, ""), confidence("import"), external(false)},
	},
	{
		ID: "cycles", Group: structure, Views: allViews, run: cycles,
		Title: "Cycles",
		Description: "Groups of nodes that all depend on each other (strongly connected components), largest first, each with " +
			"one of its shortest cycles. Among functions this is recursion.",
		Params: []Param{on(allViews...), number("limit", "Groups", 20, 1, 500, ""), confidence("import"),
			flag("self", "Functions that call themselves", true, "calls")},
	},
	{
		ID: "shortest-path", Group: structure, Views: allViews, run: shortestPath,
		Title:       "Shortest path from A to B",
		Description: "How A comes to depend on B, by the fewest steps. There can be several paths of the same length.",
		Params: []Param{on(allViews...), node("from", "From"), node("to", "To"), number("paths", "Paths at most", 10, 1, 50, ""),
			confidence("import")},
	},
	{
		ID: "common", Group: structure, Views: allViews, run: common,
		Title:       "What do A and B share?",
		Description: "What both depend on, or what depends on both.",
		Params: []Param{on(allViews...), node("a", "A"), node("b", "B"),
			choice("direction", "Find", Option{"dependencies", "What both need"}, Option{"dependents", "What needs both"}),
			number("depth", "Depth", 1, 0, 50, "no limit"), confidence("import"), external(true)},
	},
	{
		ID: "orphans", Group: hygiene, Views: []string{"files", "calls"}, run: orphans,
		Title: "Possibly unused code",
		Description: "Files that nothing imports and functions that nothing calls. Left out are likely entry points, which run without " +
			"being called from here: files named like main, index, app, server, setup, cli or a configuration, Go files next to a main " +
			"function and C and C++ files other than headers; and functions that are main or init, constructors, exported in Go, " +
			"special methods like __str__, methods of types that extend or implement another, or named like a hook (on…, handle…, " +
			"render, setUp). Use through reflection, templates or a public API cannot be seen, so check before you delete.",
		Params: []Param{on("files", "calls"),
			{Name: "what", Label: "Files", Type: "enum", Default: "unreferenced", Views: []string{"files"},
				Options: []Option{{"unreferenced", "Not imported"}, {"isolated", "No links at all"}}},
			flag("tests", "Include tests", false), confidence("name")},
	},
	{
		ID: "entry-points", Group: hygiene, Views: []string{"calls"}, run: entryPoints,
		Title:       "Entry points",
		Description: "Functions and top-level code that call others but that nothing calls, by how many functions they reach in the end.",
		Params:      []Param{number("limit", "Results", 25, 1, 500, ""), flag("tests", "Include tests", false), confidence("import")},
	},
	{
		ID: "external-packages", Group: hygiene, Views: []string{"packages"}, run: externalPackages,
		Title: "External dependencies",
		Description: "External packages by the number of files that import them, compared with the manifests. Indirect dependencies " +
			"are not expected to be imported. C and C++ rarely have a manifest, so there everything is undeclared.",
		Params: []Param{
			choice("status", "Show", Option{"all", "All"}, Option{"unused", "Declared but not imported"}, Option{"undeclared", "Imported but not declared"}),
			flag("builtin", "Standard library", false)},
	},
	{
		ID: "cross-language", Group: hygiene, Views: []string{"files", "calls"}, run: crossLanguage,
		Title:       "Links between languages",
		Description: "Imports and calls whose two ends are in different languages.",
		Params:      []Param{on("files", "calls"), flag("related", "TypeScript with JavaScript, C with C++", true), confidence("import")},
	},
	{
		ID: "hotspots", Group: hygiene, Views: []string{"files", "calls"}, run: hotspots,
		Title:       "Hotspots",
		Description: "Large and much depended upon: ranked by lines × fan-in. Changes here are both likely and risky.",
		Params:      []Param{on("files", "calls"), number("limit", "Results", 25, 1, 500, ""), flag("tests", "Include tests", false), confidence("import")},
	},
}
