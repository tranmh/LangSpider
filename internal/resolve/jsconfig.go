package resolve

import (
	"bytes"
	"encoding/json"
	"path"
	"strings"
)

// tsconfig is the part of tsconfig.json/jsconfig.json that affects module
// resolution, with all paths made repo-relative.
type tsconfig struct {
	baseURL  string // "" if not set
	paths    map[string][]string
	pathsDir string // directory the paths are relative to
}

func (c *tsconfig) empty() bool { return c.baseURL == "" && c.paths == nil }

type rawTSConfig struct {
	Extends         json.RawMessage `json:"extends"` // string or array
	CompilerOptions struct {
		BaseURL *string             `json:"baseUrl"`
		Paths   map[string][]string `json:"paths"`
	} `json:"compilerOptions"`
	References []struct {
		Path string `json:"path"`
	} `json:"references"`
}

// configFor returns the config governing the files in dir: the nearest one
// walking up. It may be nil.
func (r *jsResolver) configFor(dir string) *tsconfig {
	if c, ok := r.configs[dir]; ok {
		return c
	}
	var c *tsconfig
	if p := path.Join(dir, "tsconfig.json"); r.idx.paths[p] {
		c = r.loadConfig(p)
	} else if p := path.Join(dir, "jsconfig.json"); r.idx.paths[p] {
		c = r.loadConfig(p)
	} else if dir != "." {
		c = r.configFor(path.Dir(dir))
	}
	r.configs[dir] = c
	return c
}

// loadConfig reads a config and what it extends (one level). A "solution"
// config that only references others, as Vite generates, takes the settings of
// the first reference that has any.
func (r *jsResolver) loadConfig(p string) *tsconfig {
	c, raw := r.readConfig(p)
	if raw == nil {
		return c
	}
	for _, base := range stringOrList(raw.Extends) {
		if !isRelative(base) {
			continue // an npm package
		}
		if bp, ok := r.configPath(path.Join(path.Dir(p), base)); ok {
			b, _ := r.readConfig(bp)
			if c.baseURL == "" {
				c.baseURL = b.baseURL
			}
			if c.paths == nil {
				c.paths, c.pathsDir = b.paths, b.pathsDir
			}
		}
	}
	for _, ref := range raw.References {
		if !c.empty() {
			break
		}
		if rp, ok := r.configPath(path.Join(path.Dir(p), ref.Path)); ok {
			c, _ = r.readConfig(rp)
		}
	}
	if c.baseURL != "" {
		c.pathsDir = c.baseURL
	}
	return c
}

// configPath completes a config reference, which may omit ".json" or name a
// directory.
func (r *jsResolver) configPath(p string) (string, bool) {
	for _, candidate := range []string{p, p + ".json", path.Join(p, "tsconfig.json")} {
		if r.idx.paths[candidate] {
			return candidate, true
		}
	}
	return "", false
}

func (r *jsResolver) readConfig(p string) (*tsconfig, *rawTSConfig) {
	c := &tsconfig{}
	data, err := r.idx.Read(p)
	if err != nil {
		return c, nil
	}
	var raw rawTSConfig
	if err := json.Unmarshal(stripJSONC(data), &raw); err != nil {
		return c, nil
	}
	dir := path.Dir(p)
	c.pathsDir = dir
	c.paths = raw.CompilerOptions.Paths
	if base := raw.CompilerOptions.BaseURL; base != nil {
		c.baseURL = path.Join(dir, *base)
	}
	return c, &raw
}

func stringOrList(raw json.RawMessage) []string {
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" {
		return []string{s}
	}
	var list []string
	json.Unmarshal(raw, &list) // anything else counts as absent
	return list
}

// stripJSONC turns JSON with comments, trailing commas and a BOM into JSON.
func stripJSONC(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); i++ {
		switch c := data[i]; {
		case c == '"':
			start := i
			for i++; i < len(data) && data[i] != '"'; i++ {
				if data[i] == '\\' {
					i++
				}
			}
			out = append(out, data[start:min(i+1, len(data))]...)
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			end := bytes.Index(data[i+2:], []byte("*/"))
			if end < 0 {
				return out
			}
			i += 2 + end + 1
		case c == ']' || c == '}':
			if trimmed := bytes.TrimRight(out, " \t\r\n"); bytes.HasSuffix(trimmed, []byte{','}) {
				out = trimmed[:len(trimmed)-1]
			}
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return out
}

// jsPackage is a package.json inside the repo.
type jsPackage struct {
	dir     string
	entries []string // entry file candidates, best first
	exports map[string]json.RawMessage
}

func (r *jsResolver) loadPackages() {
	for _, p := range r.idx.Paths {
		if path.Base(p) != "package.json" {
			continue
		}
		data, err := r.idx.Read(p)
		if err != nil {
			continue
		}
		var name string
		var raw map[string]json.RawMessage
		if json.Unmarshal(stripJSONC(data), &raw) != nil || json.Unmarshal(raw["name"], &name) != nil || name == "" {
			continue
		}
		// On duplicate names (examples, fixtures) the one closest to the root wins.
		if old := r.packages[name]; old != nil && depth(old.dir) <= depth(path.Dir(p)) {
			continue
		}
		pkg := &jsPackage{dir: path.Dir(p)}
		pkg.entries = appendExportPaths(pkg.entries, raw["source"])
		if exports := raw["exports"]; len(exports) > 0 {
			var byPath map[string]json.RawMessage
			if json.Unmarshal(exports, &byPath) == nil && hasSubpaths(byPath) {
				pkg.exports = byPath
				exports = byPath["."]
			}
			pkg.entries = appendExportPaths(pkg.entries, exports)
		}
		for _, field := range []string{"module", "main", "types", "typings"} {
			pkg.entries = appendExportPaths(pkg.entries, raw[field])
		}
		r.packages[name] = pkg
	}
}

// hasSubpaths tells {"./sub": ...} from a plain conditions object.
func hasSubpaths(exports map[string]json.RawMessage) bool {
	for key := range exports {
		if strings.HasPrefix(key, ".") {
			return true
		}
	}
	return false
}

// appendExportPaths collects the file paths of a package.json entry: a string,
// a list, or an object of conditions.
func appendExportPaths(paths []string, raw json.RawMessage) []string {
	if len(raw) == 0 {
		return paths
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s != "" {
			paths = append(paths, s)
		}
		return paths
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		for _, item := range list {
			paths = appendExportPaths(paths, item)
		}
		return paths
	}
	var conditions map[string]json.RawMessage
	if json.Unmarshal(raw, &conditions) == nil {
		// Known conditions only, in a fixed order: map order is random.
		for _, key := range []string{"source", "development", "import", "module", "default", "node", "browser", "require", "types"} {
			paths = appendExportPaths(paths, conditions[key])
		}
	}
	return paths
}
