package questions

import (
	"cmp"
	"context"
	"fmt"
	pathpkg "path"
	"regexp"
	"slices"
	"strings"

	"langspider/internal/algo"
	"langspider/internal/graph"
	"langspider/internal/lang"
)

var (
	testPath = regexp.MustCompile(`(?i)(^|/)(tests?|__tests__|testdata|specs?|fixtures|testing)/|[._-](test|spec)s?\.\w+$|(^|/)(test_[^/]*|conftest)\.py$`)
	// The name of a test class in PHP and C#, but not "Latest".
	testClassFile = regexp.MustCompile(`(^|[a-z0-9_.])Tests?\.(php|cs)$|\.Tests?/`)
	entryFile     = regexp.MustCompile(`(?i)^(main|index|app|application|server|program|startup|setup|manage|wsgi|asgi|cli|bootstrap|__init__|__main__|doc)\.\w+$|\.config\.\w+$|\.d\.[cm]?ts$|^(gulpfile|gruntfile|webpack|rollup)`)
	hookName      = regexp.MustCompile(`^(on|handle|before|after)[A-Z_]|^(render|setUp|tearDown|setup|teardown|init|main|Main|default|up|down|register|boot|dispose|Dispose|constructor|destructor)$|^component(Did|Will)|^__\w+$|^__\w+__$|^operator|^~`)
	testName      = regexp.MustCompile(`^([Tt]est|Benchmark|Example|Fuzz)([A-Z_0-9]|$)`)
)

func isTest(n *graph.Node) bool {
	return testPath.MatchString(n.Path) || testClassFile.MatchString(n.Path) || n.Kind == "function" && testName.MatchString(n.Label)
}

func orphans(ctx context.Context, q *query) (*Result, error) {
	l, err := q.links(ctx)
	if err != nil {
		return nil, err
	}
	hints, err := q.db.ReadEntryHints(ctx, q.repo)
	if err != nil {
		return nil, err
	}
	mainDirectories := map[string]bool{}
	for path := range hints.MainFiles {
		mainDirectories[pathpkg.Dir(path)] = true
	}
	isolated := !q.calls() && q.text("what") == "isolated"
	var found []int32
	excluded, lines := 0, 0
	for i := range int32(len(l.Nodes)) {
		n := &l.Nodes[i]
		if n.InDegree > 0 || isolated && n.OutDegree > 0 {
			continue
		}
		entry := false
		if q.calls() {
			first := n.Label[:1]
			entry = n.FunctionKind != "function" && n.FunctionKind != "method" || hookName.MatchString(n.Label) ||
				n.Language == "go" && first != strings.ToLower(first) || hints.DerivedTypes[n.Type]
		} else if !isolated {
			entry = entryFile.MatchString(n.Label) || hints.MainFiles[n.Path] ||
				n.Language == "go" && mainDirectories[pathpkg.Dir(n.Path)] ||
				(n.Language == "c" || n.Language == "cpp") && !strings.HasPrefix(pathpkg.Ext(n.Path), ".h")
		}
		if entry || !q.flag("tests") && isTest(n) {
			excluded++
			continue
		}
		found = append(found, i)
		lines += n.LOC
	}
	slices.SortStableFunc(found, func(a, b int32) int { return cmp.Compare(l.Nodes[b].LOC, l.Nodes[a].LOC) })
	r := &Result{Columns: []string{q.kind.noun, "lines", "fan-out"}, TotalRows: len(found)}
	if q.calls() {
		r.Columns = append(r.Columns, "file")
	}
	for _, i := range found[:min(len(found), maxRows)] {
		n := &l.Nodes[i]
		row := []any{n.Value(), n.LOC, n.OutDegree}
		if q.calls() {
			row = append(row, fmt.Sprintf("%s:%d", n.File, n.StartLine))
		}
		r.Rows = append(r.Rows, row)
	}
	what := "that nothing imports"
	if isolated {
		what = "without any link"
	} else if q.calls() {
		what = "that nothing calls"
	}
	r.Summary = fmt.Sprintf("%s %s, with %s. %s more look like entry points or tests and are left out.",
		q.count(len(found)), what, plural(lines, "line", "lines"), grouped(excluded))
	if places := q.places(l, found); len(places.Bars) > 1 {
		r.Charts = append(r.Charts, places)
	}
	if r.Graph, err = q.subgraph(ctx, l, found); err != nil {
		return nil, err
	}
	conditions := []string{"NOT EXISTS { (n)" + q.link("e", true) + q.any("m") + " WHERE m <> n }"}
	if isolated {
		conditions = append(conditions, "NOT EXISTS { (n)"+q.link("e", false)+q.any("m")+" WHERE m <> n }")
	}
	if q.calls() {
		conditions = append(conditions, "n.kind IN ['function', 'method']")
	}
	r.Cypher = "// All of them. LangSpider also leaves out what looks like an entry point.\n" +
		"MATCH " + q.match("n", "") + "\n" + strings.TrimSpace(where(conditions...)) + "\nRETURN n AS " + q.kind.noun + ", n.loc AS lines ORDER BY lines DESC"
	return r, nil
}

func entryPoints(ctx context.Context, q *query) (*Result, error) {
	l, err := q.links(ctx)
	if err != nil {
		return nil, err
	}
	var entries []int32
	for i := range int32(len(l.Nodes)) {
		if n := &l.Nodes[i]; n.InDegree == 0 && n.OutDegree > 0 && (q.flag("tests") || !isTest(n)) {
			entries = append(entries, i)
		}
	}
	reach, depth := algo.Reach(l.Out, entries)
	order := make([]int, len(entries))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(reach[b], reach[a]) })
	order = order[:min(len(order), q.int("limit"))]

	r := &Result{Columns: []string{"function", "reaches", "within steps", "calls", "file"}, TotalRows: len(entries)}
	r.Highlight = Highlight{Groups: []string{"Entry points", "What they call"}, GroupOf: map[string]int{}}
	var shown []int32
	for _, k := range order {
		n := &l.Nodes[entries[k]]
		r.Rows = append(r.Rows, []any{n.Value(), reach[k], depth[k], n.OutDegree, fmt.Sprintf("%s:%d", n.File, n.StartLine)})
		shown = append(shown, entries[k])
		r.Highlight.GroupOf[n.ID] = 0
	}
	for _, n := range shown {
		for _, m := range l.Out[n] {
			if _, known := r.Highlight.GroupOf[l.Nodes[m].ID]; !known {
				r.Highlight.GroupOf[l.Nodes[m].ID] = 1
				shown = append(shown, m)
			}
		}
	}
	if len(order) == 0 {
		r.Summary = "Every function that calls others is itself called, or there are no calls."
	} else {
		top := order[0]
		r.Summary = fmt.Sprintf("%s call others and are not called. %s reaches the most: %s, or %.0f%% of all.",
			q.count(len(entries)), name(&l.Nodes[entries[top]]), q.count(reach[top]), 100*float64(reach[top])/float64(len(l.Nodes)))
	}
	if r.Graph, err = q.subgraph(ctx, l, shown); err != nil {
		return nil, err
	}
	r.Cypher = q.testsNote() + "MATCH " + q.match("n", "") + "\nWHERE NOT EXISTS { (n)" + q.link("e", true) + q.any("m") + " WHERE m <> n } AND EXISTS { (n)" + q.link("e", false) + "() }\n" +
		"WITH n, COUNT { (n)" + q.link("e", false) + "() } AS calls ORDER BY calls DESC, n.id LIMIT 100 // the busiest, as this takes long for all\n" +
		"CALL apoc.path.subgraphNodes(n, {relationshipFilter: 'CALLS>', minLevel: 1}) YIELD node\n" +
		"RETURN n AS function, count(node) AS reaches // through calls of any certainty\n" +
		fmt.Sprintf("ORDER BY reaches DESC, %s LIMIT %d", q.key(q.kind.noun), q.int("limit"))
	return r, nil
}

func externalPackages(ctx context.Context, q *query) (*Result, error) {
	usages, err := q.db.ExternalPackages(ctx, q.repo, q.flag("builtin"))
	if err != nil {
		return nil, err
	}
	r := &Result{Columns: []string{"package", "files", "imports", "version", "scope", "status", "manifest"}}
	counts := map[string]int{}
	chart := Chart{Title: "Files that import it", Axis: "package", Unit: "files"}
	var keep []string
	for _, u := range usages {
		status := "ok"
		switch {
		case u.Node.Builtin:
			status = "standard"
		case len(u.Manifests) == 0:
			status = "undeclared"
		case u.Files == 0 && !slices.Equal(u.Scopes, []string{"indirect"}):
			status = "unused"
		case u.Files == 0:
			status = "indirect"
		}
		counts[status]++
		if wanted := q.text("status"); wanted != "all" && wanted != status {
			continue
		}
		manifest := any(nil)
		if len(u.Manifests) > 0 {
			manifest = u.Manifests[0]
			if more := len(u.Manifests) - 1; more > 0 {
				manifest = fmt.Sprintf("%s and %d more", u.Manifests[0], more)
			}
		}
		r.Rows = append(r.Rows, []any{u.Node.Value(), u.Files, u.Imports, orNull(u.Versions), orNull(u.Scopes), status, manifest})
		keep = append(keep, u.Node.ID)
		if u.Files > 0 && len(chart.Bars) < maxPlaces {
			chart.Bars = append(chart.Bars, Bar{u.Node.Label, u.Files})
		}
	}
	r.Summary = fmt.Sprintf("%s: %d declared but not imported, %d imported but not declared.",
		plural(len(usages), "external package", "external packages"), counts["unused"], counts["undeclared"])
	if len(chart.Bars) > 1 {
		r.Charts = append(r.Charts, chart)
	}
	if len(keep) > 0 {
		l, err := q.links(ctx, keep[:min(len(keep), maxShown/2)]...)
		if err != nil {
			return nil, err
		}
		r.Highlight = Highlight{Groups: []string{"External packages", "Used by"}, GroupOf: map[string]int{}}
		var shown []int32
		for _, id := range keep[:min(len(keep), maxShown/2)] {
			shown = append(shown, l.Index[id])
			r.Highlight.GroupOf[id] = 0
		}
		for _, n := range shown {
			for _, m := range l.In[n] {
				if _, known := r.Highlight.GroupOf[l.Nodes[m].ID]; !known {
					r.Highlight.GroupOf[l.Nodes[m].ID] = 1
					shown = append(shown, m)
				}
			}
		}
		if r.Graph, err = q.subgraph(ctx, l, shown); err != nil {
			return nil, err
		}
		// Links among the users say nothing about external packages.
		r.Graph.Edges = slices.DeleteFunc(r.Graph.Edges, func(e graph.Edge) bool { return r.Highlight.GroupOf[e.Target] != 0 })
		r.Graph.Total.Edges = len(r.Graph.Edges)
	}
	condition := ""
	switch q.text("status") {
	case "unused":
		condition = "\nWHERE files = 0 AND size(scopes) > 0 AND scopes <> ['indirect']"
	case "undeclared":
		condition = "\nWHERE size(scopes) = 0"
	}
	builtin := " AND NOT p.builtin"
	if q.flag("builtin") {
		builtin = ""
	}
	r.Cypher = "MATCH (p:Package {repo: $repo}) WHERE p.kind = 'external'" + builtin + "\n" +
		"WITH p, COUNT { (:File)-[:USES]->(p) } AS files,\n" +
		"     COLLECT { MATCH (:Repo)-[d:DECLARES]->(p) RETURN DISTINCT d.scope } AS scopes" + condition + "\n" +
		"RETURN p AS package, files, p.version AS version, scopes\nORDER BY files DESC"
	return r, nil
}

func orNull(values []string) any {
	if len(values) == 0 {
		return nil
	}
	return strings.Join(values, ", ")
}

func crossLanguage(ctx context.Context, q *query) (*Result, error) {
	l, err := q.links(ctx)
	if err != nil {
		return nil, err
	}
	related := q.flag("related")
	r := &Result{Columns: []string{"from", "to", "languages"}}
	counts := map[string]int{}
	total := 0
	r.Highlight = Highlight{GroupOf: map[string]int{}}
	var shown []int32
	var paths [][]string
	groups := map[string]int{}
	for _, e := range l.Links.Edges {
		a, b := &l.Nodes[e[0]], &l.Nodes[e[1]]
		if a.Language == b.Language || !related && lang.Ecosystem(a.Language) == lang.Ecosystem(b.Language) {
			continue
		}
		total++
		pair := languageName(a.Language) + " → " + languageName(b.Language)
		counts[pair]++
		r.Rows = append(r.Rows, []any{a.Value(), b.Value(), pair})
		paths = append(paths, []string{a.ID, b.ID})
		for _, n := range e {
			node := &l.Nodes[n]
			if _, known := r.Highlight.GroupOf[node.ID]; known {
				continue
			}
			if _, known := groups[node.Language]; !known {
				groups[node.Language] = len(groups)
				r.Highlight.Groups = append(r.Highlight.Groups, languageName(node.Language))
			}
			r.Highlight.GroupOf[node.ID] = groups[node.Language]
			shown = append(shown, n)
		}
	}
	slices.SortStableFunc(r.Rows, func(a, b []any) int { return cmp.Compare(counts[b[2].(string)], counts[a[2].(string)]) })
	links := "imports"
	if q.calls() {
		links = "calls"
	}
	r.Summary = fmt.Sprintf("%s of %s %s cross from one language to another.", grouped(total), grouped(len(l.Links.Edges)), links)
	if total > 0 {
		r.Charts = append(r.Charts, Chart{Title: "By languages", Axis: "languages", Unit: links, Bars: largest(counts, 2*maxPlaces)})
	}
	if r.Graph, err = q.subgraph(ctx, l, shown); err != nil {
		return nil, err
	}
	onPaths(r.Graph, paths...)
	r.Highlight.Path = nil
	condition := "a.language <> b.language"
	if !related {
		condition += "\n  AND NOT (a.language IN ['c', 'cpp'] AND b.language IN ['c', 'cpp'])" +
			"\n  AND NOT (a.language IN ['javascript', 'typescript'] AND b.language IN ['javascript', 'typescript'])"
	}
	r.Cypher = "MATCH " + q.match("a", "") + q.link("e", false) + q.any("b") + "\nWHERE " + condition + "\nRETURN a, e, b"
	return r, nil
}

var languageNames = map[string]string{
	"go": "Go", "typescript": "TypeScript", "javascript": "JavaScript", "python": "Python", "php": "PHP", "c": "C", "cpp": "C++", "csharp": "C#",
}

func languageName(id string) string { return cmp.Or(languageNames[id], id) }

func hotspots(ctx context.Context, q *query) (*Result, error) {
	l, err := q.links(ctx)
	if err != nil {
		return nil, err
	}
	score := func(n int32) int {
		if node := &l.Nodes[n]; q.flag("tests") || !isTest(node) {
			return node.LOC * node.InDegree
		}
		return 0
	}
	top := l.top(q.int("limit"), score)
	r := &Result{Columns: []string{q.kind.noun, "lines", "fan-in", "lines × fan-in"}}
	for _, i := range top {
		n := &l.Nodes[i]
		r.Rows = append(r.Rows, []any{n.Value(), n.LOC, n.InDegree, score(i)})
	}
	if len(top) == 0 {
		r.Summary = fmt.Sprintf("No %s depends on another.", q.kind.noun)
	} else {
		n := &l.Nodes[top[0]]
		r.Summary = fmt.Sprintf("%s comes first, with %s and a fan-in of %s.", name(n), plural(n.LOC, "line", "lines"), grouped(n.InDegree))
	}
	if r.Graph, err = q.subgraph(ctx, l, top); err != nil {
		return nil, err
	}
	r.Cypher = q.testsNote() + "MATCH " + q.match("n", "") + "\n" +
		"WITH n, " + q.degree("n", true) + " AS fanIn WHERE n.loc * fanIn > 0\n" +
		"RETURN n AS " + q.kind.noun + ", n.loc AS lines, fanIn, n.loc * fanIn AS score\n" +
		fmt.Sprintf("ORDER BY score DESC, %s LIMIT %d", q.key(q.kind.noun), q.int("limit"))
	return r, nil
}

// testsNote is for queries that do not leave out tests although the answer does.
func (q *query) testsNote() string {
	if q.flag("tests") {
		return ""
	}
	return "// With tests, which LangSpider recognises by their paths and names and leaves out.\n"
}
