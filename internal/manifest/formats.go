package manifest

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"regexp"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/mod/modfile"
)

func parseGoMod(m *Manifest, data []byte) error {
	m.Project = modfile.ModulePath(data)
	f, err := modfile.ParseLax(m.Path, data, nil) // ignores directives of newer Go versions
	if err != nil {
		return err
	}
	for _, r := range f.Require {
		scope := ScopeRuntime
		if r.Indirect {
			scope = ScopeIndirect
		}
		m.add(r.Mod.Path, r.Mod.Version, scope)
	}
	return nil
}

func parsePackageJSON(m *Manifest, data []byte) error {
	var f struct {
		Name                 json.RawMessage
		Dependencies         json.RawMessage
		DevDependencies      json.RawMessage
		PeerDependencies     json.RawMessage
		OptionalDependencies json.RawMessage
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return err
	}
	json.Unmarshal(f.Name, &m.Project) // optional, and sometimes not a string
	return errors.Join(
		m.addObject(f.Dependencies, ScopeRuntime, nil),
		m.addObject(f.DevDependencies, ScopeDev, nil),
		m.addObject(f.PeerDependencies, ScopePeer, nil),
		m.addObject(f.OptionalDependencies, ScopeOptional, nil))
}

func parseComposer(m *Manifest, data []byte) error {
	var f struct {
		Name       string
		Require    json.RawMessage
		RequireDev json.RawMessage `json:"require-dev"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return err
	}
	m.Project = f.Name
	platform := func(name string) bool { return !strings.Contains(name, "/") } // php, ext-json, lib-curl
	return errors.Join(
		m.addObject(f.Require, ScopeRuntime, platform),
		m.addObject(f.RequireDev, ScopeDev, platform))
}

// Python

var (
	// PEP 508 up to the marker: name, extras, version or URL.
	requirement = regexp.MustCompile(`^([A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?)\s*(?:\[[^\]]*\])?\s*(@\s*\S+|\(?[<>=!~][^;#]*)?`)
	eggName     = regexp.MustCompile(`[#&]egg=([A-Za-z0-9._-]+)`)
	devGroup    = regexp.MustCompile(`(?i)(^|[^a-z])(dev|develop|development|tests?|testing|lint|linting|docs?|ci|typing)([^a-z]|$)`)
)

func (m *Manifest) addRequirement(line, scope string) bool {
	match := requirement.FindStringSubmatch(strings.TrimSpace(line))
	if match == nil {
		return false
	}
	m.add(match[1], strings.Trim(match[2], "() \t"), scope)
	return true
}

func devOr(group, scope string) string {
	if devGroup.MatchString(group) {
		return ScopeDev
	}
	return scope
}

func parseRequirements(m *Manifest, data []byte) error {
	scope := devOr(strings.TrimSuffix(path.Base(m.Path), ".txt"), ScopeRuntime)
	for line := range strings.Lines(strings.ReplaceAll(string(data), "\\\n", " ")) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if egg := eggName.FindStringSubmatch(line); egg != nil { // git+https://…#egg=name
			m.add(egg[1], "", scope)
		} else if line[0] != '-' && !strings.Contains(strings.Fields(line)[0], "/") { // options, paths and URLs
			line, _, _ = strings.Cut(line, " --hash")
			m.addRequirement(line, scope)
		}
	}
	return nil
}

func parsePyproject(m *Manifest, data []byte) error {
	var f struct {
		Project struct {
			Name         any
			Dependencies any
			Optional     map[string]any `toml:"optional-dependencies"`
		}
		Groups map[string]any `toml:"dependency-groups"`
		Tool   struct {
			Poetry struct {
				Name            any
				Dependencies    map[string]any
				DevDependencies map[string]any `toml:"dev-dependencies"`
				Group           map[string]struct{ Dependencies map[string]any }
			}
		}
	}
	err := toml.Unmarshal(data, &f)
	m.Project, _ = f.Project.Name.(string)
	if m.Project == "" {
		m.Project, _ = f.Tool.Poetry.Name.(string)
	}
	list := func(v any, scope string) {
		items, _ := v.([]any)
		for _, item := range items {
			if s, ok := item.(string); ok { // else {include-group = "x"}
				m.addRequirement(s, scope)
			}
		}
	}
	list(f.Project.Dependencies, ScopeRuntime)
	for _, v := range f.Project.Optional {
		list(v, ScopeOptional)
	}
	for _, v := range f.Groups {
		list(v, ScopeDev) // never part of the published package
	}
	poetry := func(deps map[string]any, scope string) {
		for name, v := range deps {
			if strings.EqualFold(name, "python") {
				continue
			}
			version, _ := v.(string)
			s := scope
			if t, ok := v.(map[string]any); ok {
				version, _ = t["version"].(string)
				if optional, _ := t["optional"].(bool); optional && scope == ScopeRuntime {
					s = ScopeOptional
				}
			}
			m.add(name, version, s)
		}
	}
	poetry(f.Tool.Poetry.Dependencies, ScopeRuntime)
	poetry(f.Tool.Poetry.DevDependencies, ScopeDev)
	for _, g := range f.Tool.Poetry.Group {
		poetry(g.Dependencies, ScopeDev)
	}
	return err
}

func parseSetupCfg(m *Manifest, data []byte) error {
	section, key := "", ""
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, " \t\r\n")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed[0] == '#' || trimmed[0] == ';' {
			continue
		}
		value := trimmed
		if line[0] != ' ' && line[0] != '\t' {
			if strings.HasPrefix(line, "[") {
				section, key = strings.Trim(line, "[]"), ""
				continue
			}
			name, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			key, value = strings.TrimSpace(name), strings.TrimSpace(v)
		}
		if value == "" {
			continue
		}
		switch {
		case section == "metadata" && key == "name":
			m.Project = value
		case section == "options" && (key == "install_requires" || key == "tests_require"):
			scope := ScopeRuntime
			if key == "tests_require" {
				scope = ScopeDev
			}
			m.addRequirement(value, scope)
		case section == "options.extras_require":
			m.addRequirement(value, devOr(key, ScopeOptional))
		}
	}
	return nil
}

var (
	installRequires = regexp.MustCompile(`(?s)\binstall_requires\s*=\s*\[(.*?)\n?\s*\]\s*[,)]`)
	setupName       = regexp.MustCompile(`\bname\s*=\s*["']([^"']+)["']`)
	pythonString    = regexp.MustCompile(`"([^"\n]+)"|'([^'\n]+)'`)
)

// parseSetupPy understands literal lists only.
func parseSetupPy(m *Manifest, data []byte) error {
	if name := setupName.FindSubmatch(data); name != nil {
		m.Project = string(name[1])
	}
	if list := installRequires.FindSubmatch(data); list != nil {
		for _, s := range pythonString.FindAllSubmatch(list[1], -1) {
			m.addRequirement(string(s[1])+string(s[2]), ScopeRuntime)
		}
	}
	return nil
}

// NuGet

type packageItem struct {
	Include       string `xml:"Include,attr"`
	Update        string `xml:"Update,attr"`
	Version       string `xml:"Version,attr"`
	Override      string `xml:"VersionOverride,attr"`
	PrivateAssets string `xml:"PrivateAssets,attr"`
	VersionChild  string `xml:"Version"`
	PrivateChild  string `xml:"PrivateAssets"`
}

// elements calls visit for every element with one of the given names, at any
// depth: items can be nested in <Choose>.
func elements(data []byte, visit func(name string, decode func(any) error) error, names ...string) error {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	for {
		t, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		start, ok := t.(xml.StartElement)
		if !ok {
			continue
		}
		for _, name := range names {
			if start.Name.Local == name {
				if err := visit(name, func(v any) error { return d.DecodeElement(v, &start) }); err != nil {
					return err
				}
				break
			}
		}
	}
}

// parseMSBuild names a project after its root namespace, which is its file name
// unless it says otherwise.
func parseMSBuild(m *Manifest, data []byte) error {
	if strings.HasSuffix(strings.ToLower(m.Path), ".csproj") {
		base := path.Base(m.Path)
		m.Project = base[:len(base)-len(".csproj")]
	}
	return elements(data, func(name string, decode func(any) error) error {
		if name == "RootNamespace" {
			var namespace string
			err := decode(&namespace)
			if namespace = strings.TrimSpace(namespace); namespace != "" && !strings.Contains(namespace, "$(") && m.Project != "" {
				m.Project = namespace
			}
			return err
		}
		var item packageItem
		if err := decode(&item); err != nil {
			return err
		}
		scope := ScopeRuntime
		// Analyzers and build tools do not flow to the consumers of the project.
		if strings.EqualFold(strings.TrimSpace(item.PrivateAssets+item.PrivateChild), "all") {
			scope = ScopeDev
		}
		version := strings.TrimSpace(item.Override)
		if version == "" {
			version = strings.TrimSpace(item.Version + item.VersionChild)
		}
		for name := range strings.SplitSeq(item.Include, ";") {
			m.add(name, version, scope)
		}
		return nil
	}, "PackageReference", "GlobalPackageReference", "RootNamespace")
}

func parsePackagesConfig(m *Manifest, data []byte) error {
	return elements(data, func(_ string, decode func(any) error) error {
		var item struct {
			ID      string `xml:"id,attr"`
			Version string `xml:"version,attr"`
			Dev     string `xml:"developmentDependency,attr"`
		}
		if err := decode(&item); err != nil {
			return err
		}
		scope := ScopeRuntime
		if strings.EqualFold(item.Dev, "true") {
			scope = ScopeDev
		}
		m.add(item.ID, item.Version, scope)
		return nil
	}, "package")
}

// central holds the versions of Directory.Packages.props files, by directory and
// lower-case package id.
type central map[string]map[string]string

func centralVersions(paths []string, read func(string) ([]byte, error)) central {
	c := central{}
	for _, p := range paths {
		if !strings.EqualFold(path.Base(p), "Directory.Packages.props") {
			continue
		}
		data, err := read(p)
		if err != nil {
			continue
		}
		versions := map[string]string{}
		c[path.Dir(p)] = versions
		elements(data, func(_ string, decode func(any) error) error { // keeps what precedes an error
			var item packageItem
			if err := decode(&item); err != nil {
				return err
			}
			versions[strings.ToLower(item.Include+item.Update)] = strings.TrimSpace(item.Version + item.VersionChild)
			return nil
		}, "PackageVersion")
	}
	return c
}

// apply fills in missing versions from the nearest file above the manifest.
func (c central) apply(m *Manifest) {
	for dir := path.Dir(m.Path); ; dir = path.Dir(dir) {
		if versions := c[dir]; versions != nil {
			for i, d := range m.Dependencies {
				if d.Version == "" {
					m.Dependencies[i].Version = versions[strings.ToLower(d.Name)]
				}
			}
			return
		}
		if dir == "." || dir == "/" {
			return
		}
	}
}

// C and C++

func parseVcpkg(m *Manifest, data []byte) error {
	var f struct {
		Name         string
		Dependencies []json.RawMessage
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return err
	}
	m.Project = f.Name
	for _, raw := range f.Dependencies {
		var item struct {
			Name    string
			Version string `json:"version>="`
			Host    bool
		}
		if json.Unmarshal(raw, &item.Name) != nil && json.Unmarshal(raw, &item) != nil {
			continue
		}
		scope := ScopeRuntime
		if item.Host { // a build tool
			scope = ScopeDev
		}
		version := item.Version
		if version != "" {
			version = ">=" + version
		}
		m.add(item.Name, version, scope)
	}
	return nil
}

func parseConanfile(m *Manifest, data []byte) error {
	section := ""
	for line := range strings.Lines(string(data)) {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[]")
			continue
		}
		scope := ScopeRuntime
		switch section {
		case "requires":
		case "tool_requires", "build_requires", "test_requires":
			scope = ScopeDev
		default:
			continue
		}
		name, version, _ := strings.Cut(line, "/")
		version, _, _ = strings.Cut(version, "@")
		m.add(name, version, scope)
	}
	return nil
}

var (
	cmakeComment = regexp.MustCompile(`#[^\n]*`)
	cmakeProject = regexp.MustCompile(`(?i)\bproject\s*\(\s*([A-Za-z0-9_.+-]+)`)
	findPackage  = regexp.MustCompile(`(?i)\bfind_package\s*\(\s*([A-Za-z0-9_.+-]+)(?:\s+([0-9][0-9.]*(?:\.\.\.<?[0-9.]+)?))?`)
)

func parseCMake(m *Manifest, data []byte) error {
	data = cmakeComment.ReplaceAll(data, nil)
	if match := cmakeProject.FindSubmatch(data); match != nil {
		m.Project = string(match[1])
	}
	for _, match := range findPackage.FindAllSubmatch(data, -1) {
		m.add(string(match[1]), string(match[2]), ScopeRuntime)
	}
	return nil
}
