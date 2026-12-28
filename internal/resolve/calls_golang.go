package resolve

import (
	"path"
	"strings"

	"langspider/internal/lang"
)

// goRules: a name is looked up in the function, its package, and its imports.
//
//   - f() of the package and p.F() of an imported one are exact, and so is a
//     method of the receiver. If a package has several such functions, for
//     different platforms, all are linked.
//   - x.M() needs the type of x: from a declaration, a composite literal, or the
//     result of a function of the repo, in any file. Embedded types count.
//   - A call through an interface goes to the types that implement it. These are
//     the ones with methods of the same names and signatures.
//   - T(x) is a conversion and not a call.
type goRules struct {
	*callResolver
	packages map[goPackage]*goScope
	byDir    map[string]*goScope // without external test packages
}

type goPackage struct{ dir, name string }

type goScope struct {
	name      string
	functions map[string][]*function
	types     map[string]*typ
	units     []*unit
}

func newGoRules(r *callResolver) *goRules {
	return &goRules{r, map[goPackage]*goScope{}, map[string]*goScope{}}
}

func (*goRules) traits() traits { return traits{} }

// scope returns the package of a file.
func (g *goRules) scope(u *unit) *goScope {
	if len(g.packages) == 0 {
		for _, u := range g.units {
			if u.Language != "go" {
				continue
			}
			key := goPackage{u.dir, u.Package}
			s := g.packages[key]
			if s == nil {
				s = &goScope{name: u.Package, functions: map[string][]*function{}, types: map[string]*typ{}}
				g.packages[key] = s
			}
			s.units = append(s.units, u)
			for i, d := range u.Definitions {
				if d.Parent >= 0 {
					continue
				}
				if t := u.types[i]; t != nil {
					if s.types[d.Name] == nil {
						s.types[d.Name] = t
					}
				} else if d.Kind == lang.DefFunction {
					s.functions[d.Name] = append(s.functions[d.Name], u.functions[i])
				}
			}
			// A stray main package next to the real one, for go run, is excluded
			// from builds and must not hide it.
			if best := g.byDir[u.dir]; !strings.HasSuffix(u.Path, "_test.go") && (best == nil || len(s.units) > len(best.units)) {
				g.byDir[u.dir] = s
			}
		}
	}
	return g.packages[goPackage{u.dir, u.Package}]
}

func (g *goRules) ownerOf(f *function) *typ { return g.scope(f.unit).types[f.Owner] }

// imported returns the package that a file knows by a name.
func (g *goRules) imported(u *unit, name string) (s *goScope, outside, found bool) {
	names, _ := u.cache.(map[string]*goScope)
	if names == nil {
		names = map[string]*goScope{}
		for _, imp := range u.imports {
			var s *goScope
			if len(imp.Target.Files) > 0 {
				s = g.byDir[path.Dir(imp.Target.Files[0])]
			}
			local := ""
			if len(imp.Import.Bindings) > 0 {
				local = imp.Import.Bindings[0].Local
			} else if s != nil {
				local = s.name
			} else {
				local = guessPackageName(imp.Import.Raw)
			}
			if local != "." && local != "_" {
				names[local] = s
			}
		}
		u.cache = names
	}
	s, found = names[name]
	return s, found && s == nil, found
}

// guessPackageName guesses the package clause from the import path.
func guessPackageName(raw string) string {
	base := path.Base(raw)
	if majorVersion.MatchString(base) {
		base = path.Base(path.Dir(raw))
	}
	base, _, _ = strings.Cut(base, ".v") // gopkg.in/yaml.v3
	base = strings.TrimPrefix(base, "go-")
	return strings.TrimSuffix(strings.TrimSuffix(base, "-go"), ".go")
}

func (g *goRules) typesNamed(at place, t *lang.Type) ([]*typ, Confidence, bool) {
	if pkg, name, qualified := strings.Cut(t.Name, "."); qualified {
		s, outside, found := g.imported(at.unit, pkg)
		if s != nil {
			if t := s.types[name]; t != nil {
				return []*typ{t}, Exact, true
			}
		}
		return nil, "", found && !outside
	}
	for s := at.scope; s >= 0; s = at.unit.Definitions[s].Parent { // types in functions
		if i, ok := at.unit.inside[scopeName{s, t.Name}]; ok && at.unit.types[i] != nil {
			return []*typ{at.unit.types[i]}, Exact, true
		}
	}
	if found := g.scope(at.unit).types[t.Name]; found != nil {
		return []*typ{found}, Exact, true
	}
	for _, s := range g.dotImports(at.unit) {
		if t := s.types[t.Name]; t != nil {
			return []*typ{t}, Exact, true
		}
	}
	return nil, "", false
}

func (g *goRules) dotImports(u *unit) []*goScope {
	var out []*goScope
	for _, imp := range u.imports {
		if b := imp.Import.Bindings; len(b) > 0 && b[0].Local == "." && len(imp.Target.Files) > 0 {
			if s := g.byDir[path.Dir(imp.Target.Files[0])]; s != nil {
				out = append(out, s)
			}
		}
	}
	return out
}

func (g *goRules) name(at place, name string) value {
	if v := g.inScope(g.scope(at.unit), name); v.kind != unknown {
		return v
	}
	if s, outside, found := g.imported(at.unit, name); found {
		if outside {
			return value{kind: external}
		}
		return value{kind: module, module: s}
	}
	for _, s := range g.dotImports(at.unit) {
		if v := g.inScope(s, name); v.kind != unknown {
			return v
		}
	}
	if goBuiltins[name] || len(g.byName[ecoName{"go", name}]) == 0 {
		return value{kind: external}
	}
	return value{}
}

var goBuiltins = words("append cap clear close complex copy delete imag len make max min new panic print println real recover")

func (g *goRules) inScope(s *goScope, name string) value {
	if fs := s.functions[name]; len(fs) > 0 {
		return value{kind: callable, functions: fs, confidence: Exact}
	}
	if t := s.types[name]; t != nil {
		return g.classValue(t, Exact, 0)
	}
	for _, u := range s.units {
		if vars := u.variables[scopeName{-1, name}]; len(vars) > 0 {
			return g.variable(place{unit: u, scope: -1}, vars[0], 1)
		}
	}
	return value{}
}

func (g *goRules) member(at place, m value, name string) value {
	return g.inScope(m.module.(*goScope), name)
}

// implement fills goTypes: which types implement the interfaces of the repo. A
// type implements an interface if it has methods of all its names with the same
// signature, itself or from embedded types.
func (g *goRules) implement() {
	g.goTypes = map[*typ][]*typ{}
	having := map[string][]*typ{} // by method name
	signatures := map[*typ]map[string]string{}
	for _, t := range g.types {
		if t.unit.Language != "go" || t.Kind == lang.DefAlias {
			continue
		}
		set, complete := map[string]string{}, true
		g.methodSet(t, set, &complete, 0)
		if t.Kind == lang.DefInterface && !complete || len(set) == 0 {
			continue
		}
		signatures[t] = set
		if t.Kind != lang.DefInterface {
			for name := range set {
				having[name] = append(having[name], t)
			}
		}
	}
	for _, t := range g.types {
		set := signatures[t]
		if set == nil || t.Kind != lang.DefInterface {
			continue
		}
		rarest := ""
		for name := range set {
			if n, best := len(having[name]), len(having[rarest]); rarest == "" || n < best || n == best && name < rarest {
				rarest = name
			}
		}
		for _, candidate := range having[rarest] {
			implements := true
			for name, signature := range set {
				if s, ok := signatures[candidate][name]; !ok || s != signature {
					implements = false
					break
				}
			}
			if implements {
				g.goTypes[t] = append(g.goTypes[t], candidate)
			}
		}
	}
}

func (g *goRules) methodSet(t *typ, set map[string]string, complete *bool, depth int) {
	for name, ms := range t.methods {
		if _, ok := set[name]; !ok {
			set[name] = ms[0].Signature
		}
	}
	for _, b := range t.bases {
		if b.typ == nil {
			*complete = false
		} else if depth < maxDepth && b.typ != t {
			g.methodSet(b.typ, set, complete, depth+1)
		}
	}
}
