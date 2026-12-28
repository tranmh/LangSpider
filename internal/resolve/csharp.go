package resolve

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"path"
	"slices"
	"strings"

	"langspider/internal/lang"
	"langspider/internal/manifest"
)

// csharpResolver links files through the types they use, as C# files do not
// import each other. A name is looked up like the compiler does it: in the
// enclosing types, in the enclosing namespaces from the inside out, and then in
// the namespaces opened by usings.
type csharpResolver struct {
	idx        *index
	types      map[string][]csType // by full name without type arguments
	namespaces map[string]bool     // with everything above them
	projects   map[string]*csProject
	imports    map[string]*csImports // of all files of a project, by its directory
	required   []manifest.Dependency
}

type csType struct {
	file  string
	arity int
	def   int // index in the definitions of the file
}

// csProject is a directory with a .csproj.
type csProject struct {
	dir        string
	references []string // project directories
	required   []manifest.Dependency
	reachable  map[string]bool // directories of this and all directly or indirectly referenced projects
}

// csImports is what usings make visible.
type csImports struct {
	opened  []string          // namespaces, and types opened by using static
	aliases map[string]string // to full names of types or namespaces
}

func (i *csImports) add(imp lang.Import) {
	if len(imp.Bindings) == 1 && imp.Bindings[0].Local != "." {
		i.aliases[imp.Bindings[0].Local] = imp.Raw
	} else {
		i.opened = append(i.opened, imp.Raw)
	}
}

func newCSharpResolver(idx *index) *csharpResolver {
	r := &csharpResolver{
		idx: idx, types: map[string][]csType{}, namespaces: map[string]bool{},
		projects: map[string]*csProject{}, imports: map[string]*csImports{},
	}
	for _, f := range idx.Files {
		if f.Language != "csharp" {
			continue
		}
		for i, d := range f.Definitions {
			if d.Kind.IsFunction() {
				continue
			}
			name := joinDots(d.Namespace, d.QualifiedName)
			r.types[name] = append(r.types[name], csType{f.Path, d.Arity, i})
			for ns := d.Namespace; ns != "" && !r.namespaces[ns]; ns = parentName(ns) {
				r.namespaces[ns] = true
			}
		}
	}
	if len(r.types) == 0 {
		return r
	}
	inherited := map[string]*csImports{} // of Directory.Build.props files, by directory
	for _, p := range idx.Paths {
		if strings.EqualFold(path.Base(p), "Directory.Build.props") {
			_, inherited[path.Dir(p)] = r.readProject(p)
		}
	}
	for _, p := range idx.Paths {
		if path.Ext(p) != ".csproj" {
			continue
		}
		dir := path.Dir(p)
		references, imports := r.readProject(p)
		for d := range ancestors(dir) {
			if props := inherited[d]; props != nil {
				imports.merge(props)
				break
			}
		}
		if project := r.projects[dir]; project != nil { // several projects in one directory
			project.references = append(project.references, references...)
			r.imports[dir].merge(imports)
			continue
		}
		r.projects[dir] = &csProject{dir: dir, references: references}
		r.imports[dir] = imports
	}
	for _, m := range idx.Manifests {
		if m.Ecosystem != manifest.NuGet {
			continue
		}
		r.required = append(r.required, m.Dependencies...)
		if project := r.projects[path.Dir(m.Path)]; project != nil {
			project.required = append(project.required, m.Dependencies...)
		}
	}
	for _, f := range idx.Files {
		if f.Language != "csharp" {
			continue
		}
		dir := r.projectDir(path.Dir(f.Path))
		for _, imp := range f.Imports {
			if imp.Global {
				if r.imports[dir] == nil {
					r.imports[dir] = &csImports{aliases: map[string]string{}}
				}
				r.imports[dir].add(imp)
			}
		}
	}
	return r
}

func (i *csImports) merge(other *csImports) {
	i.opened = append(i.opened, other.opened...)
	for alias, name := range other.aliases {
		i.aliases[alias] = name
	}
}

// readProject returns the referenced project directories and the <Using> items.
// A broken file gives what precedes the error.
func (r *csharpResolver) readProject(p string) ([]string, *csImports) {
	var references []string
	imports := &csImports{aliases: map[string]string{}}
	data, err := r.idx.Read(p)
	if err != nil {
		return nil, imports
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	for {
		t, err := d.Token()
		if err != nil {
			return references, imports
		}
		e, ok := t.(xml.StartElement)
		if !ok {
			continue
		}
		attr := func(name string) string {
			for _, a := range e.Attr {
				if a.Name.Local == name {
					return a.Value
				}
			}
			return ""
		}
		include := attr("Include")
		switch {
		case include == "":
		case e.Name.Local == "ProjectReference":
			references = append(references, path.Dir(path.Join(path.Dir(p), strings.ReplaceAll(include, `\`, "/"))))
		case e.Name.Local == "Using":
			if alias := attr("Alias"); alias != "" {
				imports.aliases[alias] = include
			} else {
				imports.opened = append(imports.opened, include)
			}
		}
	}
}

// projectDir returns the directory of the project that a directory belongs to,
// or "" if there is none.
func (r *csharpResolver) projectDir(dir string) string {
	for d := range ancestors(dir) {
		if r.projects[d] != nil {
			return d
		}
	}
	return ""
}

func (r *csharpResolver) reachable(dir string) map[string]bool {
	project := r.projects[dir]
	if project == nil {
		return nil
	}
	if project.reachable == nil {
		project.reachable = map[string]bool{dir: true}
		for queue := []string{dir}; len(queue) > 0; queue = queue[1:] {
			if next := r.projects[queue[0]]; next != nil {
				for _, d := range next.references {
					if !project.reachable[d] {
						project.reachable[d] = true
						queue = append(queue, d)
					}
				}
			}
		}
	}
	return project.reachable
}

func (r *csharpResolver) Resolve(from *lang.FileFacts, imp lang.Import) Target {
	if len(imp.Bindings) > 0 { // using static, or an alias
		for ns := range outward(from.Package) {
			if name := joinDots(ns, imp.Raw); len(r.types[name]) > 0 {
				return r.declaring(from, r.types[name])
			}
		}
	}
	// Repos like to add extension methods to the namespaces of the framework.
	if !platformNamespace(imp.Raw) {
		for ns := range outward(from.Package) {
			if name := joinDots(ns, imp.Raw); r.namespaces[name] {
				return Target{Namespace: name}
			}
		}
	}
	return r.external(from, imp.Raw)
}

func platformNamespace(name string) bool {
	top, _, _ := strings.Cut(name, ".")
	return top == "System" || top == "Microsoft"
}

// external finds the NuGet package of a namespace by its name: the longest
// package id that is a prefix of the namespace, preferably one that the project
// of the file references. System.* and Microsoft.* are otherwise the platform.
func (r *csharpResolver) external(from *lang.FileFacts, namespace string) Target {
	var own []manifest.Dependency
	if project := r.projects[r.projectDir(path.Dir(from.Path))]; project != nil {
		own = project.required
	}
	key := strings.ToLower(namespace) + "."
	for _, required := range [][]manifest.Dependency{own, r.required} {
		best := ""
		for _, d := range required {
			if len(d.Name) > len(best) && strings.HasPrefix(key, strings.ToLower(d.Name)+".") {
				best = d.Name
			}
		}
		if best != "" {
			return Target{External: best}
		}
	}
	if platformNamespace(namespace) {
		return Target{External: namespace, Builtin: true}
	}
	for _, required := range [][]manifest.Dependency{own, r.required} {
		best := ""
		for _, d := range required { // Xunit is in xunit.v3
			if (best == "" || len(d.Name) < len(best)) && strings.HasPrefix(strings.ToLower(d.Name), key) {
				best = d.Name
			}
		}
		if best != "" {
			return Target{External: best}
		}
	}
	parts := strings.Split(namespace, ".")
	return Target{External: strings.Join(parts[:min(2, len(parts))], ".")}
}

// visible returns what the usings of a file and of its project make visible.
func (r *csharpResolver) visible(from *lang.FileFacts) *csImports {
	own := &csImports{aliases: map[string]string{}}
	if project := r.imports[r.projectDir(path.Dir(from.Path))]; project != nil {
		own.merge(project)
	}
	for _, imp := range from.Imports {
		if !imp.Global {
			own.add(imp)
		}
	}
	// Inside namespace A.B, `using C` can also mean A.B.C or A.C.
	for _, name := range own.opened {
		for ns := range outward(from.Package) {
			if full := joinDots(ns, name); ns != "" && (r.namespaces[full] || len(r.types[full]) > 0) {
				own.opened = append(own.opened, full)
			}
		}
	}
	return own
}

func (r *csharpResolver) ResolveReferences(from *lang.FileFacts) []ResolvedImport {
	own := r.visible(from)
	var out []ResolvedImport
	seen := map[string]bool{}
	for _, ref := range from.References {
		names := []string{ref.Name}
		if ref.Attribute {
			names = []string{ref.Name + "Attribute", ref.Name}
		}
		for _, name := range names {
			full, types := r.lookup(own, ref, name)
			if len(types) == 0 {
				continue
			}
			if !seen[full] {
				seen[full] = true
				if t := r.declaring(from, types); len(t.Files) > 0 {
					out = append(out, ResolvedImport{From: from.Path, Language: from.Language, Target: t,
						Import: lang.Import{Raw: full, Line: ref.Line, Kind: lang.ImportReference}})
				}
			}
			break
		}
	}
	return out
}

// lookup returns the full name of the type that a reference means and its
// declarations, or nothing if it is not a type of the repo.
func (r *csharpResolver) lookup(own *csImports, ref lang.Reference, name string) (string, []csType) {
	first, rest, _ := strings.Cut(name, ".")
	if target, ok := own.aliases[first]; ok {
		return r.typeIn("", joinDots(target, rest), ref)
	}
	for scope := range outward(ref.Scope) {
		if full, types := r.typeIn(scope, name, ref); len(types) > 0 {
			return full, types
		}
	}
	// Two opened namespaces with this type would be an error in C#, unless a
	// using belongs to a project that does not see the other type. The first wins.
	for _, ns := range own.opened {
		if len(r.types[joinDots(ns, first)]) == 0 {
			continue // usings open namespaces but not the namespaces within
		}
		if full, types := r.typeIn(ns, name, ref); len(types) > 0 {
			return full, types
		}
	}
	return "", nil
}

// typeIn finds the longest prefix of name that is a type below a namespace or
// type: of Foo.Bar.Baz() that can be the nested type Foo.Bar or just Foo.
func (r *csharpResolver) typeIn(scope, name string, ref lang.Reference) (string, []csType) {
	for n := name; n != ""; n = parentName(n) {
		full := joinDots(scope, n)
		var types []csType
		for _, t := range r.types[full] {
			if n != name || t.arity == ref.Arity {
				types = append(types, t)
			}
		}
		if len(types) > 0 {
			return full, types
		}
	}
	return "", nil
}

// declaring returns the files that declare a type. If several projects declare
// one of this name, it is taken from the project of the file, or a referenced
// one, or else the nearest. Within a project all parts of a partial type count.
func (r *csharpResolver) declaring(from *lang.FileFacts, types []csType) Target {
	byProject := map[string][]string{}
	for _, t := range types {
		if t.file == from.Path {
			return Target{Files: []string{from.Path}}
		}
		dir := r.projectDir(path.Dir(t.file))
		if !slices.Contains(byProject[dir], t.file) {
			byProject[dir] = append(byProject[dir], t.file)
		}
	}
	fromDir := path.Dir(from.Path)
	own := r.projectDir(fromDir)
	if files := byProject[own]; files != nil {
		return Target{Files: files}
	}
	ambiguous := len(byProject) > 1
	if ambiguous {
		reachable := r.reachable(own)
		visible := map[string][]string{}
		for dir, files := range byProject {
			if reachable[dir] {
				visible[dir] = files
			}
		}
		if len(visible) > 0 {
			byProject, ambiguous = visible, len(visible) > 1
		}
	}
	dirs := make([]string, 0, len(byProject))
	for dir := range byProject {
		dirs = append(dirs, dir)
	}
	best := slices.MinFunc(dirs, func(a, b string) int {
		return cmp.Or(cmp.Compare(distance(a, fromDir), distance(b, fromDir)), strings.Compare(a, b))
	})
	return Target{Files: byProject[best], Ambiguous: ambiguous}
}

func joinDots(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + "." + b
}

func parentName(name string) string { return name[:max(0, strings.LastIndexByte(name, '.'))] }

// outward iterates over a dotted name and everything above it, ending with "".
func outward(name string) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for yield(name) && name != "" {
			name = parentName(name)
		}
	}
}
