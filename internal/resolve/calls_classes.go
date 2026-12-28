package resolve

import (
	"slices"
	"strings"

	"langspider/internal/lang"
)

// phpRules: names are resolved with the namespace and the use statements of the
// file; class and function names are case-insensitive.
//
//   - self::m(), static::m(), parent::m() and $this->m() are exact, also if a
//     base class or a trait has the method. A::m() and new A() are exact if
//     there is one class A, else import: the nearest one.
//   - f() is exact in the same file. Elsewhere it is import if there is one such
//     function in the repo or among the files that are included, else name.
//   - $x->m() needs the class of $x: a declared or documented type, new A(), or
//     what is assigned to a property of the class. A method of an interface
//     leads to its implementations.
type phpRules struct{ *callResolver }

func (*phpRules) traits() traits { return traits{constructorsMerge: true, noOuterVariables: true} }

// fullPHPName applies the use statements to a class name.
func (r *phpRules) fullName(at place, name string) string {
	if rest, ok := strings.CutPrefix(name, `\`); ok {
		return rest
	}
	first, rest, qualified := strings.Cut(name, `\`)
	for _, imp := range at.unit.Imports {
		if imp.Kind == lang.ImportStatic && len(imp.Bindings) > 0 && strings.EqualFold(imp.Bindings[0].Local, first) {
			if qualified {
				return imp.Raw + `\` + rest
			}
			return imp.Raw
		}
	}
	return strings.TrimPrefix(r.namespace(at)+`\`+name, `\`)
}

func (r *phpRules) namespace(at place) string {
	if at.scope >= 0 {
		return at.unit.Definitions[at.scope].Namespace
	}
	return at.unit.Package
}

func (r *phpRules) typesNamed(at place, t *lang.Type) ([]*typ, Confidence, bool) {
	if strings.EqualFold(t.Name, "parent") {
		if own := r.enclosingType(at); own != nil {
			for _, b := range own.bases {
				if b.typ != nil && !b.implements {
					return []*typ{b.typ}, Exact, true
				}
			}
		}
		return nil, "", true
	}
	full := r.fullName(at, t.Name)
	target := r.php.class(at.unit.dir, full)
	if len(target.Files) == 0 {
		return nil, "", false
	}
	u := r.byPath[target.Files[0]]
	short := full[strings.LastIndexByte(full, '\\')+1:]
	for i, d := range u.Definitions {
		if u.types[i] != nil && strings.EqualFold(d.Name, short) && strings.EqualFold(strings.TrimPrefix(d.Namespace+`\`+d.Name, `\`), full) {
			if target.Ambiguous && u != at.unit {
				return []*typ{u.types[i]}, ViaImport, true
			}
			return []*typ{u.types[i]}, Exact, true
		}
	}
	return nil, "", true
}

func (r *phpRules) name(at place, name string) value {
	if global, ok := strings.CutPrefix(name, lang.GlobalPrefix); ok {
		if v := pick(at.unit.variables[scopeName{-1, global}], 0, true); v != nil {
			return r.variable(place{unit: at.unit, scope: -1}, v, 1)
		}
		return value{}
	}
	if strings.HasPrefix(name, "$") {
		return value{}
	}
	var keys []string
	if rest, ok := strings.CutPrefix(name, `\`); ok {
		keys = append(keys, rest)
	} else {
		for _, imp := range at.unit.Imports {
			if imp.Kind == lang.ImportFunction && len(imp.Bindings) > 0 && strings.EqualFold(imp.Bindings[0].Local, name) {
				keys = append(keys, imp.Raw)
			}
		}
		if len(keys) == 0 && strings.Contains(name, `\`) {
			keys = append(keys, r.fullName(at, name))
		} else if len(keys) == 0 {
			keys = append(keys, strings.TrimPrefix(r.namespace(at)+`\`+name, `\`), name)
		}
	}
	for _, key := range keys {
		var own, near, all []*function
		short := key[strings.LastIndexByte(key, '\\')+1:]
		for _, p := range r.php.functions[strings.ToLower(key)] {
			u := r.byPath[p]
			for i, d := range u.Definitions {
				if u.functions[i] == nil || d.Kind != lang.DefFunction || !strings.EqualFold(d.Name, short) {
					continue
				}
				if u == at.unit {
					own = append(own, u.functions[i])
				}
				all = append(all, u.functions[i])
			}
		}
		if len(own) > 0 {
			return value{kind: callable, functions: own[:1], confidence: Exact} // others are behind function_exists
		}
		if len(all) > 1 {
			reachable := r.reachable(at.unit)
			for _, f := range all {
				if reachable[f.unit] {
					near = append(near, f)
				}
			}
			if len(near) == 1 {
				all = near
			}
		}
		if len(all) > 0 {
			return value{kind: callable, functions: all, confidence: ViaImport}
		}
	}
	return value{kind: external}
}

func (r *phpRules) member(place, value, string) value { return value{} }

// csharpRules: types are found as csharpResolver does it, through namespaces and
// usings.
//
//   - M() of the enclosing class, its base classes and the classes around it is
//     exact, and so are this.M(), base.M(), C.M() and new C().
//   - x.M() needs the type of x: a declaration, new, a cast, a pattern, or what a
//     method of the repo returns, also awaited or as an element of a collection.
//     Interfaces lead to their implementations.
//   - An extension method is linked if the repo has one of this name in a
//     namespace that the file opens, and the type of x has no such method.
//   - Of overloads those count that take the number of arguments. If there are
//     still several, all are linked with the confidence name.
type csharpRules struct {
	*callResolver
	extensions map[string][]*function
}

type csKey struct {
	project, name string
	arity         int
}

func (*csharpRules) traits() traits { return traits{implicitThis: true} }

func (r *csharpRules) imports(u *unit) *csImports {
	own, _ := u.cache.(*csImports)
	if own == nil {
		own = r.csharp.visible(u.FileFacts)
		u.cache = own
	}
	return own
}

// scope is the namespace and the types around a place, in dots.
func (r *csharpRules) scope(at place) string {
	for s := at.scope; s >= 0; s = at.unit.Definitions[s].Parent {
		if d := &at.unit.Definitions[s]; !d.Kind.IsFunction() {
			return joinDots(d.Namespace, d.QualifiedName)
		} else if d.Parent < 0 {
			return d.Namespace
		}
	}
	return at.unit.Package
}

func (r *csharpRules) typesNamed(at place, t *lang.Type) ([]*typ, Confidence, bool) {
	return r.find(at, lang.Reference{Name: t.Name, Scope: r.scope(at), Arity: len(t.Args)})
}

func (r *csharpRules) find(at place, ref lang.Reference) ([]*typ, Confidence, bool) {
	full, types := r.csharp.lookup(r.imports(at.unit), ref, ref.Name)
	if len(types) == 0 || !ref.Access && !strings.HasSuffix("."+full, "."+ref.Name) && len(r.imports(at.unit).aliases) == 0 {
		return nil, "", false
	}
	target := r.csharp.declaring(at.unit.FileFacts, types)
	for _, t := range types {
		if slices.Contains(target.Files, t.file) {
			if target.Ambiguous {
				return []*typ{r.byPath[t.file].types[t.def]}, ViaImport, true
			}
			return []*typ{r.byPath[t.file].types[t.def]}, Exact, true
		}
	}
	return nil, "", true
}

// csNamespace is the beginning of a qualified name, before the type.
type csNamespace string

func (r *csharpRules) name(at place, name string) value {
	if types, c, _ := r.find(at, lang.Reference{Name: name, Scope: r.scope(at)}); len(types) == 1 {
		return r.classValue(types[0], c, 1)
	}
	for _, opened := range r.imports(at.unit).opened { // using static
		for _, t := range r.csharp.types[opened] {
			if v := r.byPath[t.file].types[t.def]; v != nil {
				if found, _ := r.methods(v, name, -1); len(found) > 0 {
					return value{kind: callable, functions: found, typ: v, confidence: Exact}
				}
			}
		}
	}
	if r.csharp.namespaces[name] {
		return value{kind: module, module: csNamespace(name)}
	}
	// A type of a framework, or a method of a base class that is not in the repo.
	if own := r.enclosingType(at); own != nil {
		if _, outside := r.methods(own, name, -1); outside {
			return value{kind: external}
		}
	}
	if len(r.byName[ecoName{"csharp", name}]) == 0 || !r.declaresVariable(at.unit, name) {
		return value{kind: external}
	}
	return value{}
}

func (r *csharpRules) declaresVariable(u *unit, name string) bool {
	for _, v := range u.Variables {
		if v.Name == name {
			return true
		}
	}
	return false
}

func (r *csharpRules) member(at place, m value, name string) value {
	full := string(m.module.(csNamespace)) + "." + name
	if types, c, _ := r.find(at, lang.Reference{Name: full}); len(types) == 1 {
		return r.classValue(types[0], c, 1)
	}
	if r.csharp.namespaces[full] {
		return value{kind: module, module: csNamespace(full)}
	}
	return value{kind: external}
}

// extension finds the extension methods that x.M() can mean.
func (r *csharpRules) extension(at place, c *lang.Call) outcome {
	if r.extensions == nil {
		r.extensions = map[string][]*function{}
		for _, u := range r.units {
			for _, f := range u.functions {
				if f != nil && f.Extension {
					r.extensions[f.Name] = append(r.extensions[f.Name], f)
				}
			}
		}
	}
	var found []*function
	for _, f := range r.extensions[c.Name] {
		if !accepts(f, c.Args) {
			continue
		}
		scope := r.scope(at)
		if slices.Contains(r.imports(at.unit).opened, f.Namespace) || scope == f.Namespace || strings.HasPrefix(scope, f.Namespace+".") {
			found = append(found, f)
		}
	}
	return outcome{functions: found, confidence: ViaImport}
}

// cRules: C and C++.
//
//   - A function of the same file is exact. One in a file that is included,
//     directly or not, is import, and so is one that an included header declares
//     if it is defined once in the repo. A function defined elsewhere without
//     such a declaration is name. Static functions stay in their file.
//   - A macro is not a call, unless a function has the same name. Calls through
//     function pointers are not resolved, and in C that is all of x->f().
//
// In C++ also:
//
//   - m() in a method, this->m() and C::m() are exact, in base classes as well.
//   - x.m() and p->m() need the type of x, from its declaration, also in a smart
//     pointer or container. A method that is only declared pure virtual leads to
//     the overrides.
//   - new C(), C(x), C c(x), make_unique<C>() and base class initialisers call a
//     constructor.
//   - Of functions in several namespaces those of the enclosing ones win.
type cRules struct {
	*callResolver
	functions map[string][]*function // defined outside of classes
	declared  map[string][]*function
	types     map[string][]*typ
	macros    map[string][]*unit
	spaces    map[string]bool
}

func (r *cRules) traits() traits { return traits{implicitThis: true, callsConstruct: true} }

func (r *cRules) index() {
	r.declared, r.macros, r.spaces = map[string][]*function{}, map[string][]*unit{}, map[string]bool{}
	for _, u := range r.units {
		if u.eco != "c" {
			continue
		}
		for _, m := range u.Macros {
			r.macros[m] = append(r.macros[m], u)
		}
		for i := range u.Definitions {
			d := &u.Definitions[i]
			for ns := d.Namespace; ns != ""; ns = ns[:max(0, strings.LastIndex(ns, "::"))] {
				r.spaces[ns] = true
			}
			if t := u.types[i]; t != nil {
				r.types[d.Name] = append(r.types[d.Name], t)
			}
		}
	}
	for _, u := range r.units {
		if u.eco != "c" {
			continue
		}
		for _, f := range u.functions {
			if f == nil || f.Parent >= 0 {
				continue
			}
			if f.Owner != "" && len(r.typesIn(place{unit: u, scope: -1}, f.Namespace, f.Owner)) > 0 {
				continue // a method, see ownerOf
			}
			if f.Declared {
				r.declared[f.Name] = append(r.declared[f.Name], f)
			} else {
				r.functions[f.Name] = append(r.functions[f.Name], f)
			}
		}
	}
}

func joinColons(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + "::" + b
}

// typesIn finds the types that a possibly qualified name means in a namespace.
func (r *cRules) typesIn(at place, namespace, name string) []*typ {
	short := name[strings.LastIndexByte(name, ':')+1:]
	all := r.types[short]
	if len(all) == 0 {
		return nil
	}
	match := func(t *typ) int { // the length of the common namespace, -1 for no match
		full := joinColons(t.Namespace, t.QualifiedName)
		for ns := namespace; ; ns = ns[:max(0, strings.LastIndex(ns, "::"))] {
			if full == joinColons(ns, strings.TrimPrefix(name, "::")) {
				return len(ns) + 1
			}
			if ns == "" {
				break
			}
		}
		if strings.HasSuffix(full, "::"+name) { // opened by using, or in an inline namespace
			return 0
		}
		return -1
	}
	var found []*typ
	best := -1
	for _, t := range all {
		m := match(t)
		if m < 0 || m < best {
			continue
		}
		if m > best {
			found, best = nil, m
		}
		found = append(found, t)
	}
	if len(found) > 1 {
		if own := filter(found, func(t *typ) bool { return t.unit == at.unit }); len(own) > 0 {
			found = own
		} else {
			near := r.reachable(at.unit)
			if visible := filter(found, func(t *typ) bool { return near[t.unit] }); len(visible) > 0 {
				found = visible
			}
		}
	}
	if len(found) > 1 && sameUnit(found) { // specialisations; the primary template comes first
		found = found[:1]
	}
	return found
}

func filter[T any](items []T, keep func(T) bool) []T {
	var out []T
	for _, item := range items {
		if keep(item) {
			out = append(out, item)
		}
	}
	return out
}

func sameUnit(types []*typ) bool {
	for _, t := range types[1:] {
		if t.unit != types[0].unit {
			return false
		}
	}
	return true
}

func (r *cRules) ownerOf(f *function) *typ {
	if types := r.typesIn(place{unit: f.unit, scope: -1}, f.Namespace, f.Owner); len(types) == 1 {
		return types[0]
	}
	return nil
}

// namespaceAt returns the namespace of a place, with the classes around it.
func (r *cRules) namespaceAt(at place) string {
	if at.scope < 0 {
		return ""
	}
	d := &at.unit.Definitions[at.scope]
	if d.Kind.IsFunction() {
		return joinColons(d.Namespace, d.Owner)
	}
	return joinColons(d.Namespace, d.QualifiedName)
}

func (r *cRules) typesNamed(at place, t *lang.Type) ([]*typ, Confidence, bool) {
	name, _, _ := strings.Cut(t.Name, "<")
	found := r.typesIn(at, r.namespaceAt(at), name)
	if len(found) == 1 {
		return found, Exact, true
	}
	return nil, "", len(found) > 0
}

// cNamespace is a namespace in C++.
type cNamespace string

func (r *cRules) name(at place, name string) value {
	if at.unit.Language == "cpp" {
		if types := r.typesIn(at, r.namespaceAt(at), name); len(types) == 1 {
			// struct stat and stat(): a function hides a type.
			if v := r.function(at, "", name); v.kind == callable {
				return v
			}
			return r.classValue(types[0], Exact, 1)
		}
	}
	v := r.function(at, "", name)
	if v.kind == callable {
		return v
	}
	for ns := range r.spaces {
		if name != "" && (ns == name || strings.HasSuffix(ns, "::"+name)) {
			return value{kind: module, module: cNamespace(name)}
		}
	}
	if name == "" {
		return value{kind: module, module: cNamespace("")}
	}
	return v
}

// function finds the functions with a name that code at a place can call, in a
// namespace if it names one.
func (r *cRules) function(at place, namespace, name string) value {
	all := r.functions[name]
	if namespace != "" {
		all = filter(all, func(f *function) bool {
			full := joinColons(f.Namespace, f.Owner)
			return full == namespace || strings.HasSuffix(full, "::"+namespace) || strings.HasPrefix(full, namespace+"::")
		})
	}
	if len(all) == 0 {
		return value{kind: external}
	}
	narrow := func(found []*function) []*function {
		if len(found) < 2 || at.unit.Language != "cpp" {
			return found
		}
		own := r.namespaceAt(at)
		best, length := []*function(nil), -1
		for _, f := range found {
			if ns := joinColons(f.Namespace, f.Owner); strings.HasPrefix(own+"::", ns+"::") || ns == "" {
				if len(ns) > length {
					best, length = nil, len(ns)
				}
				if len(ns) == length {
					best = append(best, f)
				}
			}
		}
		if best != nil && namespace == "" {
			return best
		}
		return found
	}
	if own := filter(all, func(f *function) bool { return f.unit == at.unit }); len(own) > 0 {
		return value{kind: callable, functions: narrow(own), confidence: Exact}
	}
	near := r.reachable(at.unit)
	if visible := filter(all, func(f *function) bool { return near[f.unit] }); len(visible) > 0 {
		return value{kind: callable, functions: narrow(visible), confidence: ViaImport}
	}
	all = filter(all, func(f *function) bool { return !f.Static })
	if !slices.ContainsFunc(r.declared[name], func(f *function) bool { return near[f.unit] }) {
		return value{}
	}
	all = narrow(withoutTests(at, all))
	if len(all) == 0 {
		return value{kind: external}
	}
	if len(all) > 1 {
		// Several programs in one repo: the nearest definition.
		dirs := map[int][]*function{}
		best := 1 << 30
		for _, f := range all {
			d := distance(f.unit.dir, at.unit.dir)
			dirs[d] = append(dirs[d], f)
			best = min(best, d)
		}
		return value{kind: callable, functions: dirs[best], confidence: ByName}
	}
	return value{kind: callable, functions: all, confidence: ViaImport}
}

func (r *cRules) member(at place, m value, name string) value {
	ns := string(m.module.(cNamespace))
	if v := r.function(at, ns, name); v.kind == callable {
		return v
	}
	full := joinColons(ns, name)
	if types := r.typesIn(at, r.namespaceAt(at), full); len(types) == 1 {
		return r.classValue(types[0], Exact, 1)
	}
	if r.spaces[full] {
		return value{kind: module, module: cNamespace(full)}
	}
	return value{kind: external}
}
