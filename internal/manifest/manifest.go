// Package manifest reads the dependencies that a repo declares in the files of
// its package managers.
package manifest

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

type Ecosystem string

const (
	Go       Ecosystem = "go"
	NPM      Ecosystem = "npm"
	Composer Ecosystem = "composer"
	PyPI     Ecosystem = "pypi"
	NuGet    Ecosystem = "nuget"
	Vcpkg    Ecosystem = "vcpkg"
	Conan    Ecosystem = "conan"
	CMake    Ecosystem = "cmake"
)

// Language is the Package.language value of the ecosystem, see lang.Ecosystem.
func (e Ecosystem) Language() string {
	switch e {
	case NPM:
		return "javascript"
	case Composer:
		return "php"
	case PyPI:
		return "python"
	case NuGet:
		return "csharp"
	case Vcpkg, Conan, CMake:
		return "c"
	}
	return string(e)
}

// Scopes of a dependency. Everything that is not needed to run the project, such
// as linters and test tools, is ScopeDev, whatever the ecosystem calls it.
const (
	ScopeRuntime  = "runtime"
	ScopeDev      = "dev"
	ScopeOptional = "optional" // npm optionalDependencies, Python extras
	ScopePeer     = "peer"     // npm
	ScopeIndirect = "indirect" // Go: needed by a dependency, not by the repo itself
)

type Dependency struct {
	Name    string
	Version string // constraint as written; empty if there is none
	Scope   string
}

// Manifest is one parsed file.
type Manifest struct {
	Path      string
	Ecosystem Ecosystem
	// Project is the name of the package that the manifest describes, if any.
	Project      string
	Dependencies []Dependency
	// Err tells why the file, or a part of it, could not be read. Dependencies
	// then holds what could.
	Err string
}

type parser struct {
	ecosystem Ecosystem
	parse     func(m *Manifest, data []byte) error
}

func parserFor(p string) (parser, bool) {
	base := strings.ToLower(path.Base(p))
	ext := path.Ext(base)
	switch {
	case base == "go.mod":
		return parser{Go, parseGoMod}, true
	case base == "package.json":
		return parser{NPM, parsePackageJSON}, true
	case base == "composer.json":
		return parser{Composer, parseComposer}, true
	case ext == ".txt" && (strings.HasPrefix(base, "requirements") || strings.HasSuffix(base, "requirements.txt") || path.Base(path.Dir(p)) == "requirements"):
		return parser{PyPI, parseRequirements}, true
	case base == "pyproject.toml":
		return parser{PyPI, parsePyproject}, true
	case base == "setup.cfg":
		return parser{PyPI, parseSetupCfg}, true
	case base == "setup.py":
		return parser{PyPI, parseSetupPy}, true
	case ext == ".csproj" || base == "directory.build.props":
		return parser{NuGet, parseMSBuild}, true
	case base == "packages.config":
		return parser{NuGet, parsePackagesConfig}, true
	case base == "vcpkg.json":
		return parser{Vcpkg, parseVcpkg}, true
	case base == "conanfile.txt":
		return parser{Conan, parseConanfile}, true
	case base == "cmakelists.txt":
		return parser{CMake, parseCMake}, true
	}
	return parser{}, false
}

// Parse reads all manifests among paths, in the order of paths. Broken files
// are reported in Manifest.Err only.
func Parse(paths []string, read func(string) ([]byte, error)) []Manifest {
	var out []Manifest
	central := centralVersions(paths, read)
	for _, p := range paths {
		parser, ok := parserFor(p)
		if !ok {
			continue
		}
		m := Manifest{Path: p, Ecosystem: parser.ecosystem}
		if err := parseFile(&m, parser, read); err != nil {
			m.Err = err.Error()
		}
		if m.Ecosystem == NuGet {
			central.apply(&m)
		}
		if m.Err == "" && m.Project == "" && len(m.Dependencies) == 0 {
			continue
		}
		m.normalize()
		out = append(out, m)
	}
	return out
}

func parseFile(m *Manifest, p parser, read func(string) ([]byte, error)) (err error) {
	// Repos are untrusted input, and some parsers are not ours.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("parser panic: %v", r)
		}
	}()
	data, err := read(m.Path)
	if err != nil {
		return err
	}
	return p.parse(m, []byte(strings.TrimPrefix(string(data), "\ufeff")))
}

// normalize makes strings storable, sorts, and drops repetitions such as the
// same package in several CMake branches.
func (m *Manifest) normalize() {
	clean := func(s string) string { return strings.TrimSpace(strings.ToValidUTF8(s, "\uFFFD")) }
	m.Project = clean(m.Project)
	for i, d := range m.Dependencies {
		m.Dependencies[i] = Dependency{clean(d.Name), clean(d.Version), d.Scope}
	}
	m.Dependencies = slices.DeleteFunc(m.Dependencies, func(d Dependency) bool { return d.Name == "" })
	slices.SortStableFunc(m.Dependencies, func(a, b Dependency) int {
		return strings.Compare(a.Name+"\x00"+a.Scope, b.Name+"\x00"+b.Scope)
	})
	m.Dependencies = slices.CompactFunc(m.Dependencies, func(a, b Dependency) bool { return a.Name == b.Name && a.Scope == b.Scope })
}

func (m *Manifest) add(name, version, scope string) {
	m.Dependencies = append(m.Dependencies, Dependency{name, version, scope})
}

var separators = regexp.MustCompile(`[-_.]+`)

// Key returns the form of a package name under which spellings that mean the
// same package are equal. language is a Package.language value.
func Key(language, name string) string {
	switch language {
	case "python": // PEP 503
		return separators.ReplaceAllString(strings.ToLower(name), "-")
	case "csharp", "php":
		return strings.ToLower(name)
	case "c": // find_package(ZLIB) and #include <zlib.h>
		return separators.ReplaceAllString(strings.ToLower(name), "")
	}
	return name
}

// addObject adds the entries of a JSON object of names to versions.
func (m *Manifest) addObject(raw json.RawMessage, scope string, skip func(name string) bool) error {
	if len(raw) == 0 {
		return nil
	}
	var deps map[string]json.RawMessage
	if err := json.Unmarshal(raw, &deps); err != nil {
		if string(raw) == "[]" { // PHP writes an empty object like this
			return nil
		}
		return err
	}
	for name, v := range deps {
		var version string
		json.Unmarshal(v, &version) // anything else counts as no version
		if skip == nil || !skip(name) {
			m.add(name, version, scope)
		}
	}
	return nil
}
