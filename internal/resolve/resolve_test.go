package resolve_test

import (
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"langspider/internal/extract"
	"langspider/internal/lang"
	"langspider/internal/resolve"
)

// resolveDir extracts and resolves a fixture repo.
func resolveDir(t *testing.T, dir string) []resolve.ResolvedImport {
	t.Helper()
	fsys := os.DirFS(dir)
	read := func(p string) ([]byte, error) { return fs.ReadFile(fsys, p) }
	var paths, sources []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			paths = append(paths, p)
			if lang.ForPath(p) != nil {
				sources = append(sources, p)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	files, err := extract.Files(t.Context(), sources, read, nil)
	if err != nil {
		t.Fatal(err)
	}
	return resolve.Imports(resolve.Repo{Paths: paths, Files: files, Read: read})
}

func check(t *testing.T, what string, got []string, want string) {
	t.Helper()
	slices.Sort(got)
	wantLines := strings.Split(strings.TrimSpace(want), "\n")
	slices.Sort(wantLines)
	for _, line := range got {
		if !slices.Contains(wantLines, line) {
			t.Errorf("unexpected %s: %s", what, line)
		}
	}
	for _, line := range wantLines {
		if !slices.Contains(got, line) {
			t.Errorf("missing %s: %s", what, line)
		}
	}
	if len(got) != len(wantLines) {
		t.Errorf("%d of %s, want %d", len(got), what, len(wantLines))
	}
}

func edgeLines(imports []resolve.ResolvedImport) []string {
	var lines []string
	for _, e := range resolve.FileEdges(imports) {
		s := fmt.Sprintf("%s -> %s %s:%d", e.Source, e.Target, e.Kind, e.Line)
		if e.Count > 1 {
			s += fmt.Sprintf(" x%d", e.Count)
		}
		if e.TypeOnly {
			s += " type"
		}
		lines = append(lines, s)
	}
	return lines
}

// otherLines lists the imports that are not file edges.
func otherLines(imports []resolve.ResolvedImport) []string {
	var lines []string
	for _, r := range imports {
		s := r.From + " " + r.Import.Raw + " => "
		switch t := r.Target; {
		case len(t.Files) > 0:
			continue
		case t.Builtin:
			s += "builtin " + t.External
		case t.External != "":
			s += "external " + t.External
		case t.Asset != "":
			s += "asset " + t.Asset
		default:
			s += "unresolved"
		}
		lines = append(lines, s)
	}
	return lines
}

func TestGo(t *testing.T) {
	imports := resolveDir(t, "../../testdata/go")
	check(t, "edge", edgeLines(imports), `
main.go -> internal/dot/dot.go static:7
main.go -> internal/store/open.go static:8
main.go -> internal/store/store.go static:8
main.go -> tools/gen/gen.go static:9
main_test.go -> internal/store/open.go static:6 x2
main_test.go -> internal/store/store.go static:6 x2
internal/store/store.go -> internal/dot/dot.go static:3
internal/store/store_test.go -> internal/store/open.go static:3
internal/store/store_test.go -> internal/store/store.go static:3
internal/broken/broken.go -> internal/dot/dot.go static:3
tools/gen/gen.go -> internal/dot/dot.go static:7`)
	check(t, "other import", otherLines(imports), `
main.go fmt => builtin fmt
main.go embed => builtin embed
main.go github.com/acme/kit/v2/log => external github.com/acme/kit/v2
main.go go.vanity.dev/deep/module/sub => external go.vanity.dev/deep/module
main_test.go testing => builtin testing
main_test.go example.com/app/missing => unresolved
tools/gen/gen.go golang.org/x/tools/go/packages => external golang.org/x/tools
tools/gen/gen.go gopkg.in/yaml.v3 => external gopkg.in/yaml.v3`)
}

func TestJS(t *testing.T) {
	imports := resolveDir(t, "../../testdata/js")
	check(t, "edge", edgeLines(imports), `
src/main.ts -> src/a.ts static:1
src/main.ts -> src/b.ts static:2
src/main.ts -> src/types.d.ts static:3 x2 type
src/main.ts -> src/components/index.tsx static:7
src/main.ts -> src/util/alias.ts static:8
src/main.ts -> src/special-x.ts static:9
src/main.ts -> src/config.ts static:10
src/main.ts -> src/legacy.js static:11 x2
src/main.ts -> packages/ui/src/index.ts static:18
src/main.ts -> packages/ui/src/button.ts static:19
src/a.ts -> src/b.ts reexport:1 x3
src/a.ts -> src/types.d.ts reexport:3 x2
src/a.ts -> src/components/lazy.jsx dynamic:6
src/a.ts -> src/legacy.js dynamic:8
src/b.ts -> src/a.ts static:1
src/components/index.tsx -> src/components/lazy.jsx static:1
src/components/index.tsx -> src/b.ts static:2
src/legacy.js -> src/b.ts require:2
src/legacy.js -> src/util/alias.ts require:3
src/legacy.js -> src/dup.js require:6
packages/ui/src/index.ts -> packages/ui/src/button.ts reexport:1
packages/app/index.mjs -> packages/ui/src/index.ts static:1
packages/app/index.mjs -> packages/app/lib/helper.cjs static:2`)
	check(t, "other import", otherLines(imports), `
src/main.ts ./styles.css => asset src/styles.css
src/main.ts ./data.json => asset src/data.json
src/main.ts react => external react
src/main.ts node:path/posix => builtin path
src/main.ts fs/promises => builtin fs
src/main.ts lodash/get => external lodash
src/main.ts @scope/pkg/deep => external @scope/pkg
src/main.ts ./missing => unresolved
src/main.ts @/gone => unresolved
src/legacy.js fs => builtin fs
packages/app/index.mjs @/util/alias => unresolved`)
}

// A solution-style tsconfig keeps its settings in a referenced config.
func TestTSConfigReferences(t *testing.T) {
	files := map[string]string{
		"tsconfig.json":      `{"files": [], "references": [{"path": "./tsconfig.node.json"}, {"path": "./tsconfig.app.json"}]}`,
		"tsconfig.node.json": `{"compilerOptions": {}}`,
		"tsconfig.app.json":  `{"compilerOptions": {"paths": {"~/*": ["./src/*"]}}}`,
	}
	repo := resolve.Repo{
		Paths: []string{"src/a.ts", "src/b.ts", "tsconfig.app.json", "tsconfig.json", "tsconfig.node.json"},
		Files: []lang.FileFacts{
			{Path: "src/a.ts", Language: "typescript", Imports: []lang.Import{{Raw: "~/b", Line: 1, Kind: lang.ImportStatic}}},
			{Path: "src/b.ts", Language: "typescript"},
		},
		Read: func(p string) ([]byte, error) { return []byte(files[p]), nil },
	}
	check(t, "edge", edgeLines(resolve.Imports(repo)), "src/a.ts -> src/b.ts static:1")
}

func TestOddGoImportPaths(t *testing.T) {
	repo := resolve.Repo{Files: []lang.FileFacts{{Path: "a.go", Language: "go", Imports: []lang.Import{
		{Raw: "/"}, {Raw: "//x"}, {Raw: "C"}, {Raw: "github.com/x"}, {Raw: "./none"},
	}}}}
	check(t, "other import", otherLines(resolve.Imports(repo)), `
a.go / => builtin /
a.go //x => builtin //x
a.go C => builtin C
a.go github.com/x => external github.com/x
a.go ./none => unresolved`)
}
