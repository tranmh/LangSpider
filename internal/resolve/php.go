package resolve

import (
	"encoding/json"
	"path"
	"slices"
	"strings"

	"langspider/internal/lang"
	"langspider/internal/manifest"
)

// phpResolver finds classes the way Composer's autoloader does, and otherwise by
// their declaration. Class names are case-insensitive in PHP, so all keys are
// lower case.
type phpResolver struct {
	idx        *index
	autoload   []phpAutoload       // longest prefix first
	classes    map[string][]string // full name -> declaring files
	functions  map[string][]string
	namespaces map[string][]string   // declared namespace -> files
	parents    map[string]bool       // namespaces and everything above them
	installed  map[string]string     // namespace prefix -> Composer package, from composer.lock
	required   []manifest.Dependency // of all composer.json files
}

// phpAutoload is an entry of "psr-4" or "psr-0" in a composer.json of the repo.
type phpAutoload struct {
	prefix string // lower case
	dir    string
	psr0   bool
}

type composerAutoload struct {
	PSR4 map[string]json.RawMessage `json:"psr-4"`
	PSR0 map[string]json.RawMessage `json:"psr-0"`
}

func newPHPResolver(idx *index) *phpResolver {
	r := &phpResolver{
		idx: idx, classes: map[string][]string{}, functions: map[string][]string{},
		namespaces: map[string][]string{}, parents: map[string]bool{}, installed: map[string]string{},
	}
	for _, f := range idx.Files {
		if f.Language != "php" {
			continue
		}
		spaces := []string{f.Package}
		for _, d := range f.Definitions {
			m := r.classes
			if d.Kind == lang.DefFunction {
				m = r.functions
			} else if d.Kind.IsFunction() {
				continue
			}
			key := phpKey(d.Namespace, d.Name)
			if !slices.Contains(m[key], f.Path) {
				m[key] = append(m[key], f.Path)
			}
			spaces = append(spaces, d.Namespace)
		}
		slices.Sort(spaces)
		for _, ns := range slices.Compact(spaces) {
			ns = strings.ToLower(ns)
			r.namespaces[ns] = append(r.namespaces[ns], f.Path)
			for ns != "" && !r.parents[ns] {
				r.parents[ns] = true
				ns = ns[:max(0, strings.LastIndexByte(ns, '\\'))]
			}
		}
	}
	if len(r.namespaces) == 0 {
		return r
	}
	for _, p := range idx.Paths {
		switch path.Base(p) {
		case "composer.json":
			r.readComposer(p)
		case "composer.lock":
			r.readLock(p)
		}
	}
	slices.SortStableFunc(r.autoload, func(a, b phpAutoload) int { return len(b.prefix) - len(a.prefix) })
	for _, m := range idx.Manifests {
		if m.Ecosystem == manifest.Composer {
			r.required = append(r.required, m.Dependencies...)
		}
	}
	return r
}

func phpKey(namespace, name string) string {
	return strings.ToLower(strings.TrimPrefix(namespace+`\`+name, `\`))
}

func (r *phpResolver) readComposer(p string) {
	data, err := r.idx.Read(p)
	if err != nil {
		return
	}
	var raw struct {
		Autoload json.RawMessage
		Dev      json.RawMessage `json:"autoload-dev"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return
	}
	for _, section := range []json.RawMessage{raw.Autoload, raw.Dev} {
		var a composerAutoload
		json.Unmarshal(section, &a) // an empty object is often written as []
		add := func(entries map[string]json.RawMessage, psr0 bool) {
			for prefix, dirs := range entries {
				for _, dir := range append(stringOrList(dirs), emptyString(dirs)...) {
					r.autoload = append(r.autoload, phpAutoload{strings.ToLower(prefix), path.Join(path.Dir(p), dir), psr0})
				}
			}
		}
		add(a.PSR4, false)
		add(a.PSR0, true)
	}
	slices.SortFunc(r.autoload, func(a, b phpAutoload) int { return strings.Compare(a.prefix+"\x00"+a.dir, b.prefix+"\x00"+b.dir) })
}

// emptyString returns the "" that stringOrList drops: here it is a directory.
func emptyString(raw json.RawMessage) []string {
	if string(raw) == `""` {
		return []string{""}
	}
	return nil
}

// readLock learns which package provides which namespace.
func (r *phpResolver) readLock(p string) {
	data, err := r.idx.Read(p)
	if err != nil {
		return
	}
	type pkg struct {
		Name     string
		Autoload json.RawMessage
	}
	var lock struct {
		Packages []pkg
		Dev      []pkg `json:"packages-dev"`
	}
	json.Unmarshal(data, &lock)
	for _, pkg := range append(lock.Packages, lock.Dev...) {
		var a composerAutoload
		json.Unmarshal(pkg.Autoload, &a)
		for _, entries := range []map[string]json.RawMessage{a.PSR4, a.PSR0} {
			for prefix := range entries {
				if prefix = strings.ToLower(strings.Trim(prefix, `\`)); prefix != "" {
					r.installed[prefix] = pkg.Name
				}
			}
		}
	}
}

func (r *phpResolver) Resolve(from *lang.FileFacts, imp lang.Import) Target {
	dir := path.Dir(from.Path)
	switch imp.Kind {
	case lang.ImportInclude:
		return r.include(dir, imp.Raw)
	case lang.ImportFunction, lang.ImportConst:
		if files := r.functions[strings.ToLower(imp.Raw)]; imp.Kind == lang.ImportFunction && len(files) > 0 {
			return nearestTarget(files, dir)
		}
		if ns := imp.Raw[:max(0, strings.LastIndexByte(imp.Raw, '\\'))]; ns != "" && r.parents[strings.ToLower(ns)] {
			// Constants are not indexed, but often there is just one file.
			if files := r.namespaces[strings.ToLower(ns)]; len(files) == 1 {
				return Target{Files: files}
			}
			return Target{Namespace: ns}
		}
		return r.external(imp.Raw)
	}
	if t := r.class(dir, imp.Raw); t.Resolved() {
		return t
	}
	if key := strings.ToLower(imp.Raw); r.parents[key] {
		return Target{Namespace: imp.Raw}
	} else if ns := key[:max(0, strings.LastIndexByte(key, '\\'))]; ns != "" && r.parents[ns] {
		return Target{} // a missing class of a namespace in the repo
	}
	return r.external(imp.Raw)
}

func (r *phpResolver) ResolveReferences(from *lang.FileFacts) []ResolvedImport {
	dir := path.Dir(from.Path)
	aliases := map[string]string{}
	for _, imp := range from.Imports {
		if imp.Kind == lang.ImportStatic {
			for _, b := range imp.Bindings {
				aliases[strings.ToLower(b.Local)] = imp.Raw
			}
		}
	}
	var out []ResolvedImport
	seen := map[string]bool{}
	for _, ref := range from.References {
		full, explicit := strings.CutPrefix(ref.Name, `\`)
		if !explicit {
			first, rest, qualified := strings.Cut(full, `\`)
			if target, ok := aliases[strings.ToLower(first)]; !ok {
				full = strings.TrimPrefix(ref.Scope+`\`+full, `\`)
			} else if qualified {
				full, explicit = target+`\`+rest, true
			} else {
				continue // the use statement is the dependency already
			}
		}
		key := strings.ToLower(full)
		if seen[key] {
			continue
		}
		seen[key] = true
		t := r.class(dir, full)
		if !t.Resolved() {
			ns := key[:max(0, strings.LastIndexByte(key, '\\'))]
			if !explicit || ns != "" && r.parents[ns] {
				continue
			}
			t = r.external(full)
		}
		out = append(out, ResolvedImport{From: from.Path, Language: from.Language, Target: t,
			Import: lang.Import{Raw: full, Line: ref.Line, Kind: lang.ImportReference}})
	}
	return out
}

func (r *phpResolver) class(dir, name string) Target {
	key := strings.ToLower(name)
	var files []string
	matched := -1
	for _, a := range r.autoload {
		if len(a.prefix) < matched {
			break
		}
		if !strings.HasPrefix(key, a.prefix) {
			continue
		}
		rest := name[len(a.prefix):]
		if a.psr0 { // the prefix is part of the path, and underscores in the class are directories
			ns, class := "", name
			if i := strings.LastIndexByte(name, '\\'); i >= 0 {
				ns, class = name[:i+1], name[i+1:]
			}
			rest = ns + strings.ReplaceAll(class, "_", "/")
		}
		p := path.Join(a.dir, strings.ReplaceAll(rest, `\`, "/")+".php")
		if r.idx.files[p] && !slices.Contains(files, p) {
			files = append(files, p)
			matched = len(a.prefix)
		}
	}
	if len(files) == 0 {
		files = r.classes[key]
		if own := slices.DeleteFunc(slices.Clone(files), func(p string) bool { return !namedAfter(p, name) }); len(own) > 0 {
			files = own
		}
	}
	return nearestTarget(files, dir)
}

// namedAfter reports whether a file has the name of a class, as autoloaders
// want it. Copies such as cart.bak.php do not.
func namedAfter(file, class string) bool {
	class = class[strings.LastIndexByte(class, '\\')+1:]
	name := strings.TrimSuffix(path.Base(file), ".php")
	return strings.EqualFold(name, class) || strings.EqualFold(name, class[strings.LastIndexByte(class, '_')+1:])
}

// external names the Composer package that provides a class. Without a lock
// file this is a guess from the names of the required packages, or else the
// first two segments of the namespace. Classes without a namespace are taken
// for PHP's own.
func (r *phpResolver) external(name string) Target {
	key := strings.ToLower(name)
	for prefix := key; prefix != ""; prefix = prefix[:max(0, strings.LastIndexByte(prefix, '\\'))] {
		if pkg := r.installed[prefix]; pkg != "" {
			return Target{External: pkg}
		}
	}
	segments := strings.Split(name, `\`)
	if len(segments) == 1 {
		if prefix, _, ok := strings.Cut(name, "_"); ok && prefix != "" { // PHPUnit_Framework_TestCase
			return Target{External: prefix}
		}
		return Target{External: "php", Builtin: true}
	}
	best, score := "", 0
	flat := strings.NewReplacer("-", "", "_", "", ".", "")
	for _, d := range r.required {
		vendor, pkg, _ := strings.Cut(flat.Replace(strings.ToLower(d.Name)), "/")
		s := 0
		if strings.ToLower(segments[0]) == vendor {
			s = 1
			for _, segment := range segments[1 : len(segments)-1] {
				if strings.ToLower(segment) == pkg { // Symfony\Component\Console: symfony/console
					s = 3
				}
			}
			if s == 1 && pkg == vendor { // Monolog\Logger: monolog/monolog
				s = 2
			}
		} else if strings.ToLower(segments[0]) == pkg { // Carbon\Carbon: nesbot/carbon
			s = 2
		}
		if s > score {
			best, score = d.Name, s
		}
	}
	if best != "" {
		return Target{External: best}
	}
	return Target{External: strings.Join(segments[:min(2, len(segments)-1)], `\`)}
}

// include resolves the path of an include or require, see lang.phpInclude.
func (r *phpResolver) include(dir, raw string) Target {
	if strings.Contains(raw, "://") {
		return Target{}
	}
	if rest, ok := strings.CutPrefix(raw, "__DIR__"); ok {
		return r.file(path.Join(dir, rest))
	}
	if strings.HasPrefix(raw, "{") {
		// Below an unknown directory such as the document root: in practice this
		// is one above the including file.
		return r.above(dir, raw[strings.LastIndexByte(raw, '}')+1:])
	}
	if strings.HasPrefix(raw, "/") {
		// The path on some server. Its end may still be a path in the repo.
		for rest := raw[1:]; strings.Contains(rest, "/"); {
			if t := r.file(path.Clean(rest)); t.Resolved() {
				return t
			}
			_, rest, _ = strings.Cut(rest, "/")
		}
		return Target{}
	}
	if t := r.file(path.Join(dir, raw)); t.Resolved() || isRelative(raw) {
		return t
	}
	return r.above(dir, raw) // via include_path
}

// above looks for a path relative to dir and its parents, innermost first.
func (r *phpResolver) above(dir, rel string) Target {
	var found Target
	for d := range ancestors(dir) {
		t := r.file(path.Join(d, rel))
		if !t.Resolved() {
			continue
		}
		if found.Resolved() {
			found.Ambiguous = true
			break
		}
		found = t
	}
	return found
}

func (r *phpResolver) file(p string) Target {
	if r.idx.files[p] {
		return Target{Files: []string{p}}
	}
	if r.idx.paths[p] {
		return Target{Asset: p}
	}
	return Target{}
}
