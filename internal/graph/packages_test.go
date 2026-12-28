package graph

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestPackages(t *testing.T) {
	c := testClient(t)
	ctx := t.Context()
	id := throwawayRepo(t, c)
	web, lib, app := PackageKey{"javascript", "web"}, PackageKey{"javascript", "web/lib"}, PackageKey{"go", "m/app"}
	react, fs := PackageKey{"javascript", "react"}, PackageKey{"javascript", "fs"}
	unused, odd := PackageKey{"javascript", "@x/unused"}, PackageKey{"php", `A\B:c' OR 1`}
	snapshot := Snapshot{
		Repo: Repo{ID: id},
		Files: []File{
			{"web/a.ts", "typescript", 5, web, CallCounts{}}, {"web/b.js", "javascript", 7, web, CallCounts{}}, {"web/lib/c.ts", "typescript", 1, lib, CallCounts{}}, {"app/m.go", "go", 2, app, CallCounts{}},
		},
		Imports: []FileImport{
			{Source: "web/a.ts", Target: "web/lib/c.ts", Kind: "static", Count: 2},
			{Source: "web/b.js", Target: "web/lib/c.ts", Kind: "static", Count: 1},
			{Source: "web/a.ts", Target: "web/b.js", Kind: "static", Count: 1},
		},
		Packages: []Package{
			{PackageKey: web, Files: 2, LOC: 12}, {PackageKey: lib, Files: 1, LOC: 1}, {PackageKey: app, Files: 1, LOC: 2},
			{PackageKey: react, External: true, Version: "^19"}, {PackageKey: fs, External: true, Builtin: true},
			{PackageKey: unused, External: true, Version: "1"}, {PackageKey: odd, External: true},
		},
		Uses: []PackageUse{{"web/a.ts", react, 1}, {"web/b.js", react, 2}, {"web/a.ts", fs, 1}},
		Dependencies: []PackageDependency{
			{web, lib, 3, 2}, {web, react, 3, 2}, {web, fs, 1, 1}, {app, odd, 1, 1},
		},
		Declarations: []PackageDeclaration{
			{react, "^19", "runtime", "package.json"}, {react, "^18", "peer", "package.json"}, {unused, "1", "dev", "package.json"},
		},
	}
	for range 2 { // replacing must not add up
		if err := c.ReplaceRepo(ctx, snapshot, nil); err != nil {
			t.Fatal(err)
		}
	}

	names := func(g *Graph) string {
		var out []string
		for _, n := range g.Nodes {
			out = append(out, n.Label)
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	for _, tt := range []struct {
		filter    PackageFilter
		nodes     string
		edges     int
		total     Total
		truncated bool
	}{
		{PackageFilter{Limit: 99}, "m/app web web/lib", 1, Total{3, 1}, false},
		{PackageFilter{External: true, Limit: 99}, `@x/unused A\B:c' OR 1 m/app react web web/lib`, 3, Total{6, 3}, false},
		{PackageFilter{Builtin: true, Limit: 99}, "fs m/app web web/lib", 2, Total{4, 2}, false},
		{PackageFilter{External: true, Builtin: true, Languages: []string{"javascript"}, Limit: 99}, "@x/unused fs react web web/lib", 3, Total{5, 3}, false},
		{PackageFilter{External: true, Builtin: true, Limit: 2}, `A\B:c' OR 1 web`, 0, Total{7, 4}, true},
	} {
		g, err := c.PackageGraph(ctx, id, tt.filter)
		if err != nil {
			t.Fatal(err)
		}
		if names(g) != tt.nodes || len(g.Edges) != tt.edges || g.Total != tt.total || g.Truncated != tt.truncated {
			t.Errorf("%+v: got %s, %d edges, %+v, truncated %v", tt.filter, names(g), len(g.Edges), g.Total, g.Truncated)
		}
	}
	if _, err := c.PackageGraph(ctx, id+"x", PackageFilter{Limit: 1}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing repo: %v", err)
	}

	g, err := c.PackageGraph(ctx, id, PackageFilter{External: true, Limit: 99})
	if err != nil {
		t.Fatal(err)
	}
	wantWeb := Node{ID: "package:javascript:web", Label: "web", Kind: "package", Language: "javascript", LOC: 12, OutDegree: 3, Files: 2}
	wantReact := Node{ID: "package:javascript:react", Label: "react", Kind: "package", Language: "javascript", InDegree: 1, External: true, Version: "^19"}
	if !slices.Contains(g.Nodes, wantWeb) || !slices.Contains(g.Nodes, wantReact) {
		t.Errorf("nodes: %+v", g.Nodes)
	}
	if want := (Edge{ID: "depends_on:package:javascript:web->package:javascript:react", Source: wantWeb.ID, Target: wantReact.ID,
		Kind: "depends_on", Weight: 3, Files: 2}); !slices.Contains(g.Edges, want) {
		t.Errorf("edges: %+v", g.Edges)
	}

	for _, tt := range []struct {
		n     Neighborhood
		nodes string
		edges int
	}{
		{Neighborhood{"package:javascript:react", 1, In, 9, ""}, "react web", 1},
		{Neighborhood{"package:javascript:react", 2, Both, 9, ""}, "fs react web web/lib", 3},
		{Neighborhood{`package:php:A\B:c' OR 1`, 1, Both, 9, ""}, `A\B:c' OR 1 m/app`, 1},
	} {
		g, err := c.Neighbors(ctx, id, tt.n)
		if err != nil {
			t.Fatal(err)
		}
		if g.Nodes[0].ID != tt.n.Node || names(g) != tt.nodes || len(g.Edges) != tt.edges {
			t.Errorf("%+v: got %+v", tt.n, g)
		}
	}

	files, err := c.FileGraph(ctx, id, FileFilter{PathPrefix: "web/a", Limit: 9})
	if err != nil || len(files.Nodes) != 1 || files.Nodes[0].Package != "web" {
		t.Errorf("package of a file: %+v, %v", files, err)
	}

	stats, err := c.RepoStats(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	wantPackages := PackageStats{PackageCounts{3, 3, 1}, 4, []PackageLanguageStats{
		{"javascript", PackageCounts{2, 2, 1}}, {"go", PackageCounts{1, 0, 0}}, {"php", PackageCounts{0, 1, 0}}}}
	if !reflect.DeepEqual(stats.Packages, wantPackages) {
		t.Errorf("package stats: got %+v, want %+v", stats.Packages, wantPackages)
	}
	wantDeclared := []DeclaredDependency{
		{"package:javascript:@x/unused", "@x/unused", "javascript", "1", "dev", "package.json", false},
		{"package:javascript:react", "react", "javascript", "^18", "peer", "package.json", true},
		{"package:javascript:react", "react", "javascript", "^19", "runtime", "package.json", true},
	}
	if !reflect.DeepEqual(stats.Dependencies, wantDeclared) {
		t.Errorf("declared: got %+v, want %+v", stats.Dependencies, wantDeclared)
	}

	for node, want := range map[string]string{
		"file:web/a.ts":              "uses react^19 x1, fs x1; files []; importers [] of 0; dependencies map[]",
		"file:app/m.go":              "uses ; files []; importers [] of 0; dependencies map[]",
		"package:javascript:react":   "uses ; files []; importers [{web/b.js 2} {web/a.ts 1}] of 2; dependencies map[]",
		"package:javascript:web/lib": "uses ; files [{web/lib/c.ts 1}]; importers [{web/a.ts 2} {web/b.js 1}] of 2; dependencies map[]",
		"package:javascript:web": "uses ; files [{web/a.ts 5} {web/b.js 7}]; importers [] of 0; dependencies map[" +
			"package:javascript:fs:[{web/a.ts 1}] package:javascript:react:[{web/b.js 2} {web/a.ts 1}] package:javascript:web/lib:[{web/a.ts 2} {web/b.js 1}]]",
	} {
		d, err := c.NodeDetails(ctx, id, node)
		if err != nil {
			t.Fatal(err)
		}
		var uses []string
		for _, p := range d.Packages {
			uses = append(uses, fmt.Sprintf("%s%s x%d", p.Label, p.Version, p.Count))
		}
		got := fmt.Sprintf("uses %s; files %v; importers %v of %d; dependencies %v", strings.Join(uses, ", "), d.Files, d.Importers, d.ImportedBy, d.Dependencies)
		if got != want {
			t.Errorf("%s:\n got  %s\n want %s", node, got, want)
		}
	}
	if _, err := c.NodeDetails(ctx, id, "package:go:web"); !errors.Is(err, ErrNodeNotFound) {
		t.Errorf("details of a missing package: %v", err)
	}

	if _, err := c.DeleteRepo(ctx, id); err != nil {
		t.Fatal(err)
	}
	if left, err := c.read(ctx, `MATCH (n:Package {repo: $repo}) RETURN n`, map[string]any{"repo": id}); err != nil || len(left) > 0 {
		t.Errorf("%d packages left, %v", len(left), err)
	}
}
