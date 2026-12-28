package manifest

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

func parseMap(contents map[string]string) []Manifest {
	return Parse(slices.Sorted(maps.Keys(contents)), func(p string) ([]byte, error) { return []byte(contents[p]), nil })
}

func describe(m Manifest) string {
	parts := []string{string(m.Ecosystem) + ":" + m.Project}
	for _, d := range m.Dependencies {
		parts = append(parts, fmt.Sprintf("%s %s %s", d.Name, d.Version, d.Scope))
	}
	return strings.Join(parts, "; ")
}

func TestParse(t *testing.T) {
	tests := []struct{ path, src, want string }{
		{"go.mod", "module a.b/c\n\ngo 1.99\n\nrequire (\n\tx.y/z v1.2.3\n\tq.r/s v0.1.0 // indirect\n)\nfuture directive\n",
			"go:a.b/c; q.r/s v0.1.0 indirect; x.y/z v1.2.3 runtime"},
		{"web/package.json", `{"name": "@a/web", "workspaces": ["x"], "dependencies": {"react": "^19", "odd": {"x": 1}},
			"devDependencies": {"vite": "8"}, "peerDependencies": {"p": "*"}, "optionalDependencies": {"o": "1"}}`,
			"npm:@a/web; o 1 optional; odd  runtime; p * peer; react ^19 runtime; vite 8 dev"},
		{"composer.json", `{"name": "a/b", "require": {"php": ">=8", "ext-x": "*", "c/d": "^1"}, "require-dev": []}`, "composer:a/b; c/d ^1 runtime"},
		{"requirements.txt", "\ufeff# x\n-r base.txt\n--index-url https://x\nA_b[extra]>=1,<2 ; python_version > '3' # c\nplain\npin==1.0 \\\n  --hash=sha256:00\n" +
			"git+https://github.com/x/y.git#egg=egg-name\n./local\nhttps://x/y.whl\nurl @ https://x/z.whl\n???\n",
			"pypi:; A_b >=1,<2 runtime; egg-name  runtime; pin ==1.0 runtime; plain  runtime; url @ https://x/z.whl runtime"},
		{"requirements-dev.txt", "x", "pypi:; x  dev"},
		{"requirements/test.txt", "x~=1.0", "pypi:; x ~=1.0 dev"},
		{"pyproject.toml", "[project]\nname='n'\ndependencies=['a (>=1)', 'b']\n[project.optional-dependencies]\ne=['c>1']\n[dependency-groups]\nt=['d', {include-group='x'}]\n",
			"pypi:n; a >=1 runtime; b  runtime; c >1 optional; d  dev"},
		{"p/pyproject.toml", "[tool.poetry]\nname='n'\n[tool.poetry.dependencies]\npython='^3'\na='^1'\nb={version='2', optional=true}\nc={git='x'}\n[tool.poetry.dev-dependencies]\nd='*'\n[tool.poetry.group.x.dependencies]\ne='1'\n",
			"pypi:n; a ^1 runtime; b 2 optional; c  runtime; d * dev; e 1 dev"},
		{"setup.cfg", "[metadata]\nname = n\n[options]\ninstall_requires =\n    a>=1\n    b; python_version<'3'\nzip_safe = no\n[options.extras_require]\ntest = c\nx =\n  d\n",
			"pypi:n; a >=1 runtime; b  runtime; c  dev; d  optional"},
		{"setup.py", "setup(\n  name='n',\n  install_requires=[\n    'a[x]>=1',\n    \"b\", # c\n  ],\n)", "pypi:n; a >=1 runtime; b  runtime"},
		{"a/A.csproj", `<?xml version="1.0"?><Project><Choose><When><ItemGroup><PackageReference Include="X;Y" Version="1" /></ItemGroup></When></Choose>
			<ItemGroup><PackageReference Include="Z"><Version>[2,3)</Version><PrivateAssets>all</PrivateAssets></PackageReference><PackageReference Update="U" Version="1"/></ItemGroup></Project>`,
			"nuget:A; X 1 runtime; Y 1 runtime; Z [2,3) dev"},
		{"b/packages.config", `<packages><package id="X" version="1"/><package id="Y" version="2" developmentDependency="true"/></packages>`, "nuget:; X 1 runtime; Y 2 dev"},
		{"vcpkg.json", `{"name": "n", "dependencies": ["a", {"name": "b", "version>=": "1.2"}, {"name": "c", "host": true}, 3]}`, "vcpkg:n; a  runtime; b >=1.2 runtime; c  dev"},
		{"conanfile.txt", "[requires]\na/1.0@u/c # x\nb/[>1]\n[tool_requires]\nc/2\n[generators]\nCMakeDeps\n", "conan:; a 1.0 runtime; b [>1] runtime; c 2 dev"},
		{"CMakeLists.txt", "project(P LANGUAGES C)\nfind_package(ZLIB 1.2.3 REQUIRED)\n# find_package(No)\nIF(x)\n FIND_PACKAGE( Qt6 COMPONENTS Core )\n find_package(ZLIB)\nendif()\nfind_package(${X})\n",
			"cmake:P; Qt6  runtime; ZLIB 1.2.3 runtime"},
	}
	for _, tt := range tests {
		got := parseMap(map[string]string{tt.path: tt.src})
		if len(got) != 1 {
			t.Errorf("%s: %d manifests", tt.path, len(got))
			continue
		}
		if s := describe(got[0]); s != tt.want || got[0].Err != "" {
			t.Errorf("%s\n got  %s\n want %s\n err  %s", tt.path, s, tt.want, got[0].Err)
		}
	}
}

func TestCentralVersions(t *testing.T) {
	got := parseMap(map[string]string{
		"Directory.Packages.props":     `<Project><ItemGroup><PackageVersion Include="x" Version="1"/><PackageVersion Include="Y" Version="2"/></ItemGroup></Project>`,
		"sub/Directory.Packages.props": `<Project><ItemGroup><PackageVersion Include="X" Version="9"/></ItemGroup></Project>`,
		"a/A.csproj":                   `<Project><PackageReference Include="X"/><PackageReference Include="Y" VersionOverride="3"/></Project>`,
		"sub/B.csproj":                 `<Project><PropertyGroup><RootNamespace>N.B</RootNamespace></PropertyGroup><PackageReference Include="X"/></Project>`,
	})
	if len(got) != 2 || describe(got[0]) != "nuget:A; X 1 runtime; Y 3 runtime" || describe(got[1]) != "nuget:N.B; X 9 runtime" {
		t.Errorf("got %+v", got)
	}
}

// Broken files are reported, keep what was read, and do not affect others.
func TestMalformed(t *testing.T) {
	broken := map[string]string{
		"go.mod": "module", "a/go.mod": "require (((", "package.json": "{", "a/package.json": `{"dependencies": 3}`, "b/package.json": "[]",
		"composer.json": "<?php", "pyproject.toml": "[[[", "a/pyproject.toml": "[project]\ndependencies = 7\nname = ['x']\n",
		"setup.cfg": "]\n=\n [", "setup.py": "install_requires=[", "requirements.txt": "\x00\xff\n[\n",
		"a.csproj": `<Project><PackageReference Include="Kept" Version="1"/><Broken`, "packages.config": "<a></b>", "vcpkg.json": "null", "a/vcpkg.json": `"x"`,
		"conanfile.txt": "[", "CMakeLists.txt": "find_package(", "Directory.Packages.props": "<", "Directory.Build.props": "",
	}
	got := parseMap(broken)
	for _, m := range got {
		if m.Path == "a.csproj" && (m.Err == "" || describe(m) != "nuget:a; Kept 1 runtime") {
			t.Errorf("a.csproj: %+v", m)
		}
		if m.Path == "package.json" && m.Err == "" {
			t.Errorf("package.json: no error")
		}
	}
	if len(got) < 5 {
		t.Errorf("only %d reported", len(got))
	}
	unreadable := Parse([]string{"go.mod"}, func(string) ([]byte, error) { return nil, fmt.Errorf("denied") })
	if len(unreadable) != 1 || unreadable[0].Err != "denied" {
		t.Errorf("unreadable: %+v", unreadable)
	}
}
