package resolve

import (
	"path"
	"strings"

	"langspider/internal/lang"
)

// jsRules: JavaScript and TypeScript.
//
//   - A name is a function around the call, one of the file, or an import. The
//     first two are exact; an import is followed through re-exports to the
//     definition, and has the confidence import.
//   - this.m() is exact, also in a class whose base class is imported.
//   - x.m() needs the type of x: an annotation, new C(), a cast, or what a
//     function of the repo returns. Functions in an object literal bound to a
//     name are methods of it, and so are those assigned to F.prototype.
//   - new C() calls the constructor of C or of its base class. If there is
//     none, there is nothing to link to.
//   - Functions of the same name in scripts that are no modules share a global
//     scope, but nothing says which of them a page loads: name.
type jsRules struct{ *callResolver }

func (*jsRules) traits() traits { return traits{fileScope: true, constructorsMerge: true} }

func isModule(u *unit) bool { return len(u.imports) > 0 || len(u.Exports) > 0 }

func (r *jsRules) typesNamed(at place, t *lang.Type) ([]*typ, Confidence, bool) {
	first, rest, _ := strings.Cut(t.Name, ".")
	v := r.typeName(at, first)
	for rest != "" && v.kind != unknown && v.kind != external {
		first, rest, _ = strings.Cut(rest, ".")
		v = r.callResolver.member(at, v, first, 1)
	}
	switch v.kind {
	case class, instance:
		return []*typ{v.typ}, v.confidence, true
	case callable: // function F() {} as a class
		if f := v.functions[0]; len(f.unit.types) > 0 {
			if t := r.synthetic(f.unit, f.Name); t != nil {
				return []*typ{t}, v.confidence, true
			}
		}
		return nil, "", true
	case external:
		return nil, "", false
	}
	return nil, "", v.kind == module
}

// typeName is lookup without variables: types and values have separate names.
func (r *jsRules) typeName(at place, name string) value {
	u := at.unit
	for s := at.scope; ; s = u.Definitions[s].Parent {
		if i, ok := u.inside[scopeName{s, name}]; ok {
			if t := u.types[i]; t != nil {
				return value{kind: class, typ: t, confidence: Exact}
			}
			return value{kind: callable, functions: []*function{u.functions[i]}, confidence: Exact}
		}
		if s < 0 {
			return r.name(at, name)
		}
	}
}

// synthetic returns the type made of the functions assigned to F.prototype and
// F, and of F as its constructor.
func (r *jsRules) synthetic(u *unit, name string) *typ {
	key := [2]any{u, name}
	if t := r.keyed[key]; t != nil {
		return t
	}
	t := &typ{Definition: &lang.Definition{Kind: lang.DefObject, Name: name, QualifiedName: name, Parent: -1}, unit: u, index: -1, methods: map[string][]*function{}}
	r.keyed[key] = t
	if i, ok := u.inside[scopeName{-1, name}]; ok && u.functions[i] != nil {
		t.constructor = u.functions[i]
	}
	return t
}

func (r *jsRules) ownerOf(f *function) *typ {
	if i, ok := f.unit.inside[scopeName{-1, f.Owner}]; ok && f.unit.types[i] != nil {
		return f.unit.types[i]
	}
	return r.synthetic(f.unit, f.Owner)
}

func (r *jsRules) name(at place, name string) value {
	if v, ok := r.imported(at.unit, name, 0); ok {
		return v
	}
	if t := r.keyed[[2]any{at.unit, name}]; t != nil {
		return value{kind: instance, typ: t, confidence: ViaImport}
	}
	if isModule(at.unit) || len(r.byName[ecoName{"javascript", name}]) == 0 {
		return value{kind: external}
	}
	return value{}
}

// imported evaluates a name that an import introduces.
func (r *jsRules) imported(u *unit, name string, depth int) (value, bool) {
	for i := range u.imports {
		imp := &u.imports[i]
		if imp.Import.Kind == lang.ImportReexport {
			continue
		}
		for _, b := range imp.Import.Bindings {
			if b.Local == name {
				return r.binding(imp, b, depth), true
			}
		}
	}
	return value{}, false
}

func (r *jsRules) binding(imp *ResolvedImport, b lang.Binding, depth int) value {
	if imp.Target.External != "" || imp.Target.Asset != "" {
		return value{kind: external}
	}
	if len(imp.Target.Files) == 0 {
		return value{}
	}
	target := r.byPath[imp.Target.Files[0]]
	if b.Name == "*" {
		return value{kind: module, module: target, confidence: ViaImport}
	}
	return r.exported(target, b.Name, depth+1)
}

// exported evaluates an export of a file.
func (r *jsRules) exported(u *unit, name string, depth int) value {
	if depth > maxDepth {
		return value{}
	}
	for _, e := range u.Exports {
		if e.Name != name {
			continue
		}
		at := place{unit: u, scope: -1, line: u.LOC + 1}
		v := value{}
		if i, ok := u.inside[scopeName{-1, e.Local}]; ok && u.functions[i] == nil {
			v = r.classValue(u.types[i], Exact, depth)
		} else if imported, ok := r.imported(u, e.Local, depth); ok {
			v = imported
		} else {
			v = r.lookup(at, e.Local, depth)
		}
		v.confidence, v.self = ViaImport, false
		if v.kind == class {
			v.confidence = Exact
		}
		return v
	}
	for i := range u.imports {
		imp := &u.imports[i]
		if imp.Import.Kind != lang.ImportReexport {
			continue
		}
		for _, b := range imp.Import.Bindings {
			if b.Local == name {
				return r.binding(imp, b, depth)
			}
		}
	}
	for i := range u.imports {
		imp := &u.imports[i]
		if b := imp.Import.Bindings; imp.Import.Kind == lang.ImportReexport && len(b) == 1 && b[0].Name == "*" && b[0].Local == "" && len(imp.Target.Files) > 0 {
			if v := r.exported(r.byPath[imp.Target.Files[0]], name, depth+1); v.kind != unknown {
				return v
			}
		}
	}
	if name != "module.exports" {
		// module.exports = {f}, module.exports = class
		if m := r.exported(u, "module.exports", depth+1); m.kind == instance || m.kind == class {
			if name == "default" {
				return m
			}
			return r.callResolver.member(place{unit: u, scope: -1}, m, name, depth+1)
		} else if name == "default" {
			return m
		}
	}
	return value{}
}

func (r *jsRules) member(at place, m value, name string) value {
	return r.exported(m.module.(*unit), name, 1)
}

// pythonRules: a name is looked up in the functions around, the module, and its
// imports.
//
//   - f() of the module and self.m() are exact, also if a base class of the repo
//     has the method; from m import f and m.f() have the confidence import, and
//     follow names that m itself imports.
//   - C() calls C.__init__ or that of a base class.
//   - x.m() needs the type of x: an annotation, x = C(), a field assigned in the
//     class, or what a function of the repo returns.
type pythonRules struct{ *callResolver }

func (*pythonRules) traits() traits {
	return traits{fileScope: true, callsConstruct: true, constructorsMerge: true}
}

func (r *pythonRules) typesNamed(at place, t *lang.Type) ([]*typ, Confidence, bool) {
	first, rest, _ := strings.Cut(t.Name, ".")
	v := r.lookup(at, first, 1)
	for rest != "" && v.kind != unknown && v.kind != external {
		first, rest, _ = strings.Cut(rest, ".")
		v = r.callResolver.member(at, v, first, 1)
	}
	if v.kind == class {
		return []*typ{v.typ}, v.confidence, true
	}
	return nil, "", v.kind != external
}

// pythonModule is a module, or with a prefix the part of `import a.b.c` that
// the code has named so far.
type pythonModule struct {
	unit   *unit
	prefix string
	from   *unit
}

func (r *pythonRules) name(at place, name string) value {
	if v, ok := r.imported(at.unit, name, 0); ok {
		return v
	}
	if len(r.byName[ecoName{"python", name}]) == 0 {
		return value{kind: external}
	}
	return r.starred(at.unit, name, 0)
}

func (r *pythonRules) starred(u *unit, name string, depth int) value {
	outside := false
	for _, imp := range u.imports {
		if b := imp.Import.Bindings; len(b) != 1 || b[0].Local != "." {
			continue
		}
		outside = outside || imp.Target.External != ""
		for _, f := range imp.Target.Files {
			if v := r.attribute(r.byPath[f], name, depth+1); v.kind != unknown {
				return v
			}
		}
	}
	if outside {
		return value{}
	}
	return value{kind: external} // a builtin, or a mistake
}

func (r *pythonRules) imported(u *unit, name string, depth int) (value, bool) {
	partial := false
	for i := len(u.imports) - 1; i >= 0; i-- { // fallbacks in try blocks come second
		imp := &u.imports[i]
		for _, b := range imp.Import.Bindings {
			if b.Local != name {
				partial = partial || strings.HasPrefix(b.Local, name+".")
				continue
			}
			if imp.Target.External != "" {
				if v, ok := r.alternative(u, i, name, depth); ok {
					return v, true
				}
				return value{kind: external}, true
			}
			if len(imp.Target.Files) == 0 {
				return value{}, true
			}
			if b.Name == "*" {
				return value{kind: module, module: pythonModule{unit: r.byPath[imp.Target.Files[0]]}, confidence: ViaImport}, true
			}
			return r.from(u, imp, b.Name, depth), true
		}
	}
	if partial {
		return value{kind: module, module: pythonModule{prefix: name, from: u}, confidence: ViaImport}, true
	}
	return value{}, false
}

// alternative looks for another import of the same name that is in the repo.
func (r *pythonRules) alternative(u *unit, before int, name string, depth int) (value, bool) {
	for i := before - 1; i >= 0; i-- {
		imp := &u.imports[i]
		for _, b := range imp.Import.Bindings {
			if b.Local == name && b.Name != "*" && len(imp.Target.Files) > 0 {
				return r.from(u, imp, b.Name, depth), true
			}
		}
	}
	return value{}, false
}

// from evaluates `from module import name`: a submodule or something in the
// module.
func (r *pythonRules) from(u *unit, imp *ResolvedImport, name string, depth int) value {
	resolve := func(name string) string {
		one := imp.Import
		one.Bindings = []lang.Binding{{Name: name, Local: name}}
		if files := r.python.Resolve(u.FileFacts, one).Files; len(files) > 0 {
			return files[0]
		}
		return ""
	}
	self, file := resolve("*"), resolve(name)
	if file != "" && file != self {
		return value{kind: module, module: pythonModule{unit: r.byPath[file]}, confidence: ViaImport}
	}
	if self == "" {
		return value{}
	}
	return r.attribute(r.byPath[self], name, depth+1)
}

// attribute evaluates a name in another module.
func (r *pythonRules) attribute(u *unit, name string, depth int) value {
	if u == nil || depth > maxDepth {
		return value{}
	}
	if i, ok := u.inside[scopeName{-1, name}]; ok {
		if t := u.types[i]; t != nil {
			return value{kind: class, typ: t, confidence: Exact}
		}
		return value{kind: callable, functions: []*function{u.functions[i]}, confidence: ViaImport}
	}
	if vars := u.variables[scopeName{-1, name}]; len(vars) > 0 {
		v := r.variable(place{unit: u, scope: -1}, vars[len(vars)-1], depth)
		v.confidence = ViaImport
		return v
	}
	if v, ok := r.imported(u, name, depth); ok {
		return v
	}
	if isInit(u.Path) {
		if f := r.python.moduleFile(path.Join(u.dir, name)); f != "" {
			return value{kind: module, module: pythonModule{unit: r.byPath[f]}, confidence: ViaImport}
		}
	}
	for _, imp := range u.imports {
		if b := imp.Import.Bindings; len(b) == 1 && b[0].Local == "." && len(imp.Target.Files) > 0 {
			if v := r.attribute(r.byPath[imp.Target.Files[0]], name, depth+1); v.kind != unknown {
				return v
			}
		}
	}
	return value{}
}

func (r *pythonRules) member(at place, m value, name string) value {
	p := m.module.(pythonModule)
	if p.from != nil {
		v, ok := r.imported(p.from, p.prefix+"."+name, 1)
		if !ok {
			return value{}
		}
		return v
	}
	return r.attribute(p.unit, name, 1)
}
