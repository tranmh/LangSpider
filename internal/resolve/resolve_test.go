package resolve_test

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"langspider/internal/extract"
	"langspider/internal/lang"
	"langspider/internal/manifest"
	"langspider/internal/resolve"
)

// resolveDir extracts and resolves the imports of a fixture repo.
func resolveDir(t *testing.T, dir string) []resolve.ResolvedImport {
	t.Helper()
	return resolve.Imports(fixture(t, dir))
}

func fixture(t *testing.T, dir string) resolve.Repo {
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
	return resolve.Repo{Paths: paths, Files: files, Manifests: manifest.Parse(paths, read), Read: read}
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
		if e.Ambiguous {
			s += " ambiguous"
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
		case t.Namespace != "":
			s += "namespace " + t.Namespace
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

func TestPython(t *testing.T) {
	imports := resolveDir(t, "../../testdata/python")
	check(t, "edge", edgeLines(imports), `
scripts/job.py -> nspkg/leaf.py static:4
scripts/job.py -> scripts/sibling.py static:1
scripts/job.py -> src/app/core.py static:2
scripts/job.py -> tests/conftest.py static:3
src/app/__init__.py -> src/app/core.py static:1
src/app/core.py -> src/app/db/__init__.py static:6
src/app/core.py -> src/app/db/models.py static:4 x4
src/app/core.py -> src/app/types.pyi static:16 type
src/app/core.py -> src/app/util.py static:7 x2
src/app/core.py -> tools/lib/helpers_on_path.py static:27
src/app/db/models.py -> src/app/util.py static:1
tests/test_app.py -> src/app/core.py static:3
tests/test_app.py -> tests/conftest.py static:2`)
	check(t, "other import", otherLines(imports), `
src/app/core.py .. => unresolved
src/app/core.py ..scripts => unresolved
src/app/core.py __future__ => builtin __future__
src/app/core.py app.missing => unresolved
src/app/core.py cv2 => external opencv-python-headless
src/app/core.py google.protobuf => external protobuf
src/app/core.py json => builtin json
src/app/core.py os.path => builtin os
src/app/core.py requests => external requests
src/app/core.py typing => builtin typing
src/app/core.py yaml => external PyYAML
src/app/db/models.py ... => unresolved
src/app/util.py collections.abc => builtin collections
src/app/util.py types => builtin types
tests/test_app.py pytest => external pytest`)
}

func TestPHP(t *testing.T) {
	imports := resolveDir(t, "../../testdata/php")
	check(t, "edge", edgeLines(imports), `
src/Cart.php -> gen2/Table.php static:9
src/Cart.php -> src/Base.php reference:20 x2
src/Cart.php -> src/Contracts/Countable.php reference:20
src/Cart.php -> src/Coupon.php reference:24
src/Cart.php -> src/Discounts.php reference:22
src/Cart.php -> src/Marker.php reference:19
src/Cart.php -> src/Model/Item.php static:6
src/Cart.php -> src/Model/Order.php static:7
src/Cart.php -> src/Model/Price.php static:7
src/Cart.php -> src/Model/Tax.php reference:26
src/Cart.php -> src/config.php const:12
src/Cart.php -> src/functions.php function:11
src/Model/Item.php -> src/Model/Order.php reference:3
tests/CartTest.php -> src/Cart.php static:4
web/inc/header.php -> web/inc/footer.php include:2
web/index.php -> bootstrap.php include:3
web/index.php -> lib/Legacy/Db.php reference:10
web/index.php -> src/functions.php include:2
web/index.php -> web/inc/footer.php include:5 x2
web/index.php -> web/inc/header.php include:4 x2`)
	check(t, "other import", otherLines(imports), `
src/Cart.php Acme\Shop\Contracts => namespace Acme\Shop\Contracts
src/Cart.php Acme\Shop\Missing => unresolved
src/Cart.php Carbon\Carbon => external nesbot/carbon
src/Cart.php Exception => builtin php
src/Cart.php Monolog\Logger => external monolog/monolog
src/Cart.php Other\Pkg\Tool => external Other\Pkg
src/Cart.php RuntimeException => builtin php
src/Cart.php Symfony\Component\Console\Command\Command => external symfony/console
src/Cart.php Vendor\Lib\Deep\Thing => external Vendor\Lib
src/Marker.php Attribute => builtin php
tests/CartTest.php PHPUnit\Framework\TestCase => external phpunit/phpunit
web/index.php inc/tpl.html => asset web/inc/tpl.html
web/index.php {ROOT}/inc/missing.php => unresolved`)
}

func TestC(t *testing.T) {
	imports := resolveDir(t, "../../testdata/c")
	check(t, "edge", edgeLines(imports), `
modules/two/deep/user.c -> modules/two/dup.h include:1 ambiguous
src/calc.c -> include/calc.h include:1
src/main.c -> cfg/settings.h include:7
src/main.c -> generated/headers/gen.h include:6
src/main.c -> include/calc.h include:5
src/main.c -> src/a.h include:18
src/main.c -> src/b.h include:20
src/main.c -> src/util/str.h include:8`)
	check(t, "other import", otherLines(imports), `
src/b.h string.h => builtin string.h
src/calc.c vec.hpp => unresolved
src/main.c ../data/table.def => asset data/table.def
src/main.c <calc/version.h> => asset include/calc/version.h.in
src/main.c <errno.h> => builtin errno.h
src/main.c <openssl/ssl.h> => external openssl
src/main.c <stdio.h> => builtin stdio.h
src/main.c <sys/stat.h> => builtin sys/stat.h
src/main.c <zlib.h> => external zlib
src/main.c config.h => unresolved
src/main.c util/missing.h => unresolved`)
}

func TestCPP(t *testing.T) {
	imports := resolveDir(t, "../../testdata/cpp")
	check(t, "edge", edgeLines(imports), `
include/app/detail/impl.ipp -> include/app/plain.h include:1
include/app/widget.hh -> include/app/detail/impl.ipp include:4
src/app.cc -> ext/api/api.h include:2
src/app.cc -> ext/sys/sysdep.hpp include:3
src/app.cc -> include/app/widget.hh include:1
src/app.test.cpp -> include/app/plain.h include:2
src/app.test.cpp -> include/app/widget.hh include:1
src/app.test.cpp -> src/app.cc include:3`)
	check(t, "other import", otherLines(imports), `
include/app/widget.hh <boost/asio.hpp> => external boost
include/app/widget.hh <vector> => builtin vector
src/app.cc <cstdio> => builtin cstdio
src/app.cc <fmt/core.h> => external fmt
src/app.cc <x86intrin.h> => builtin x86intrin.h`)
}

func TestCSharp(t *testing.T) {
	imports := resolveDir(t, "../../testdata/csharp")
	check(t, "edge", edgeLines(imports), `
src/App/Extensions.cs -> src/App/Util.cs reference:3
src/App/Extensions.cs -> src/Core/Models/Order.Totals.cs reference:3
src/App/Extensions.cs -> src/Core/Models/Order.cs reference:3
src/App/GlobalUsings.cs -> src/Core/Models/Money.cs static:2
src/App/Program.cs -> src/Core/Models/Line.cs static:1 x2
src/App/Program.cs -> src/Core/Models/Money.cs reference:7
src/App/Program.cs -> src/Core/Models/Order.Totals.cs reference:6
src/App/Program.cs -> src/Core/Models/Order.cs reference:6
src/App/Program.cs -> src/Core/Text/Formatter.cs reference:10
src/App/Program.cs -> src/Core/Util.cs reference:9
src/Core/Models/Order.Totals.cs -> src/Core/Models/Money.cs reference:5
src/Core/Models/Order.Totals.cs -> src/Core/Util.cs reference:5
src/Core/Models/Order.cs -> src/Core/Entity.cs reference:7 x3
src/Core/Models/Order.cs -> src/Core/Models/Line.cs reference:11 x2
src/Core/Models/Order.cs -> src/Core/Models/Money.cs reference:14
src/Core/Models/Order.cs -> src/Core/Models/Status.cs reference:10
src/Core/Models/Order.cs -> src/Core/Text/Formatter.cs reference:13
src/Core/Text/Formatter.cs -> src/Core/Models/Order.Totals.cs reference:8
src/Core/Text/Formatter.cs -> src/Core/Models/Order.cs reference:8
tests/Loose.cs -> src/Core/EntityPlain.cs reference:4`)
	check(t, "other import", otherLines(imports), `
src/App/GlobalUsings.cs Acme.Core.Models => namespace Acme.Core.Models
src/App/Program.cs Microsoft.Extensions.DependencyInjection => builtin Microsoft.Extensions.DependencyInjection
src/App/Program.cs Serilog => external Serilog.Sinks.File
src/App/Program.cs Some.Vendor.Deep.Api => external Some.Vendor
src/Core/Models/Order.cs Newtonsoft.Json.Linq => external newtonsoft.json
src/Core/Models/Order.cs System => builtin System
src/Core/Models/Order.cs System.Collections.Generic => builtin System.Collections.Generic
src/Core/Text/Formatter.cs Acme.Core.Models => namespace Acme.Core.Models
tests/Loose.cs Acme.Core => namespace Acme.Core
tests/Loose.cs NUnit.Framework => external NUnit`)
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

// Files that declare the same type: parts of a partial class belong together,
// while of several projects the referenced one counts, or else the nearest.
func TestCSharpDuplicates(t *testing.T) {
	files := map[string]string{
		"a/a.csproj":         `<Project><ItemGroup><ProjectReference Include="..\far\one\one.csproj" /></ItemGroup></Project>`,
		"a/User.cs":          "class User { Shared s; }",
		"b/b.csproj":         `<Project />`,
		"b/User.cs":          "class Other { Shared s; }",
		"far/one/one.csproj": `<Project`,
		"far/one/S1.cs":      "partial class Shared { }",
		"far/one/S2.cs":      "partial class Shared { }",
		"near/near.csproj":   `<Project />`,
		"near/S.cs":          "class Shared { }",
	}
	check(t, "edge", edgeLines(resolveMap(t, files)), `
a/User.cs -> far/one/S1.cs reference:1
a/User.cs -> far/one/S2.cs reference:1
b/User.cs -> near/S.cs reference:1 ambiguous`)
}

func resolveMap(t *testing.T, contents map[string]string) []resolve.ResolvedImport {
	t.Helper()
	read := func(p string) ([]byte, error) { return []byte(contents[p]), nil }
	var paths, sources []string
	for _, p := range slices.Sorted(maps.Keys(contents)) {
		paths = append(paths, p)
		if lang.ForPath(p) != nil {
			sources = append(sources, p)
		}
	}
	files, err := extract.Files(t.Context(), sources, read, nil)
	if err != nil {
		t.Fatal(err)
	}
	return resolve.Imports(resolve.Repo{Paths: paths, Files: files, Manifests: manifest.Parse(paths, read), Read: read})
}
