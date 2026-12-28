package resolve

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"langspider/internal/lang"
)

// Confidence says how a call was resolved.
type Confidence string

const (
	// Exact: determined by syntax and declarations. A function in the same file
	// or scope, a method of the enclosing class or its base classes called
	// through this, Package.Func in Go, Class::method and new Class if exactly
	// one class is meant.
	Exact Confidence = "exact"
	// ViaImport: found through an import, or through the type of the receiver
	// as far as declarations and initialisers tell it.
	ViaImport Confidence = "import"
	// ByName: the type of the receiver is unknown, or it leaves several
	// functions; these have the right name.
	ByName Confidence = "name"
)

func (c Confidence) rank() int {
	switch c {
	case Exact:
		return 2
	case ViaImport:
		return 1
	}
	return 0
}

func weaker(a, b Confidence) Confidence {
	if a.rank() < b.rank() {
		return a
	}
	return b
}

const (
	// maxCandidates is how many functions a call may be linked to if it is not
	// clear which one it calls.
	maxCandidates = 3
	// commonName is the number of functions of one name in a repo from which on
	// the name alone says nothing.
	commonName = 8
	maxDepth   = 12 // of chains of expressions, aliases and re-exports
)

// CallGraph holds the functions and types of a repo and what is known about
// the calls between them.
type CallGraph struct {
	Functions []Function
	Types     []TypeNode
	Inherits  []Inheritance
	Edges     []CallEdge
	Stats     []FileCalls // files with calls
}

// Function is a definition with code, or the top-level code of a file that has
// calls: a synthetic function of the kind "module".
type Function struct {
	ID         string
	Definition *lang.Definition
	File       *lang.FileFacts
	Type       string // id of the type it is a method of, if that is in the repo
	LOC        int
	External   int // calls that leave the repo
}

type TypeNode struct {
	ID         string
	Definition *lang.Definition
	File       *lang.FileFacts
}

// Inheritance links types by id. Go types implement interfaces implicitly.
type Inheritance struct {
	From, To   string
	Implements bool
}

// CallEdge is unique for a caller and callee.
type CallEdge struct {
	Caller, Callee string // ids
	Count          int    // call sites
	Line           int    // of the first one
	Confidence     Confidence
	// Candidates is how many functions fit the call, 1 if it is certain.
	Candidates int
}

// CallCounts counts call sites. What is not counted is not a call of a
// function: conversions, macros, and constructors that are not written out.
type CallCounts struct {
	Exact, Import, Name int
	External            int // of functions outside of the repo
	Unresolved          int // possibly of a function in the repo
}

func (c CallCounts) Total() int { return c.Exact + c.Import + c.Name + c.External + c.Unresolved }

func (c *CallCounts) Add(o CallCounts) {
	c.Exact += o.Exact
	c.Import += o.Import
	c.Name += o.Name
	c.External += o.External
	c.Unresolved += o.Unresolved
}

type FileCalls struct {
	Path string
	CallCounts
}

const (
	ModuleKind = lang.DefinitionKind("module")
	moduleName = "<module>"
)

// The model below mirrors the facts with links between them.

// unit is a file.
type unit struct {
	*lang.FileFacts
	dir       string
	eco       string
	rules     rules
	imports   []ResolvedImport
	functions []*function       // by definition index, nil for types
	types     []*typ            // by definition index, nil for functions
	inside    map[scopeName]int // first definition with a name directly in a scope
	variables map[scopeName][]*lang.Variable
	module    *function
	test      bool
	near      map[*unit]bool // see callResolver.reachable
	cache     any            // of the rules
}

type scopeName struct {
	scope int
	name  string
}

type function struct {
	*lang.Definition
	unit  *unit
	index int
	owner *typ
	id    string
	calls int // external ones
}

// typ is a type with all of its parts: C# has partial types, and methods can be
// apart from their type in Go, C++ and JavaScript.
type typ struct {
	*lang.Definition // of the first part
	unit             *unit
	index            int
	id               string
	parts            []place
	methods          map[string][]*function
	bases            []baseType
	subtypes         []*typ
	constructor      *function // function F() {} in JavaScript, see jsRules.synthetic
	visiting         bool
}

type baseType struct {
	typ        *typ // nil if not in the repo
	written    *lang.Type
	implements bool
}

// place is where a name is looked up.
type place struct {
	unit  *unit
	scope int // definition index, -1 for the file
	line  int
}

type valueKind int

const (
	unknown  valueKind = iota
	external           // something that comes from outside of the repo
	instance           // a value of a type of the repo
	class              // a type of the repo itself
	module             // a file, package or namespace
	callable           // functions
)

// value is what an expression evaluates to.
type value struct {
	kind       valueKind
	typ        *typ
	written    *lang.Type // the type as written at a place, for its arguments
	at         place
	functions  []*function
	module     any // of the rules
	confidence Confidence
	self       bool // this
}

// rules are the differences between languages.
type rules interface {
	// typesNamed finds the types that a name means at a place. If it finds none,
	// known tells that the type should have been in the repo.
	typesNamed(at place, t *lang.Type) (types []*typ, c Confidence, known bool)
	// name evaluates a name that nothing around the place declares, other than
	// possibly the file.
	name(at place, name string) value
	// member evaluates a name in what name or member returned as a module.
	member(at place, m value, name string) value
	traits() traits
}

type traits struct {
	implicitThis      bool // fields and methods are visible in methods without this
	fileScope         bool // functions and types of the file are visible in all of it
	callsConstruct    bool // T(x) creates a T
	constructorsMerge bool // a class without a constructor has that of its base class
	noOuterVariables  bool // functions do not see variables around them
}

type callResolver struct {
	*resolvers
	units  []*unit
	byPath map[string]*unit
	types  []*typ
	// byName has the functions that code outside of their file can call.
	byName map[ecoName][]*function
	// foreign are the names of methods called on values from outside of the repo.
	foreign map[ecoName]bool
	pending []pendingCall
	edges   map[[2]*function]*CallEdge
	order   [][2]*function
	counts  map[*unit]*CallCounts
	keyed   map[any]*typ    // by keys that the rules choose
	goTypes map[*typ][]*typ // interfaces to what implements them
	// active holds the variables and functions being evaluated, to notice when
	// one depends on itself.
	active map[any]bool
}

type ecoName struct{ eco, name string }

type pendingCall struct {
	at   place
	call *lang.Call
}

func (rs *resolvers) calls(imports []ResolvedImport) CallGraph {
	r := &callResolver{
		resolvers: rs, byPath: map[string]*unit{}, byName: map[ecoName][]*function{}, foreign: map[ecoName]bool{},
		edges: map[[2]*function]*CallEdge{}, counts: map[*unit]*CallCounts{}, keyed: map[any]*typ{}, active: map[any]bool{},
	}
	js := &jsRules{callResolver: r}
	c := &cRules{callResolver: r, functions: map[string][]*function{}, types: map[string][]*typ{}}
	byLanguage := map[string]rules{
		"go": newGoRules(r), "javascript": js, "typescript": js, "python": &pythonRules{r}, "php": &phpRules{r},
		"c": c, "cpp": c, "csharp": &csharpRules{callResolver: r},
	}
	for i := range rs.idx.Files {
		f := &rs.idx.Files[i]
		u := &unit{
			FileFacts: f, dir: path.Dir(f.Path), eco: lang.Ecosystem(f.Language), rules: byLanguage[f.Language],
			inside: map[scopeName]int{}, variables: map[scopeName][]*lang.Variable{}, test: isTest(f.Path),
		}
		r.units = append(r.units, u)
		r.byPath[f.Path] = u
	}
	for _, imp := range imports {
		if imp.Import.Kind != lang.ImportReference {
			u := r.byPath[imp.From]
			u.imports = append(u.imports, imp)
		}
	}
	for _, u := range r.units {
		r.model(u)
	}
	r.link()
	c.index()
	for _, u := range r.units {
		r.own(u)
	}
	for _, t := range r.types {
		r.inherit(t)
	}
	byLanguage["go"].(*goRules).implement()
	for _, u := range r.units {
		for i := range u.Calls {
			r.resolve(u, &u.Calls[i])
		}
	}
	for _, p := range r.pending {
		r.guess(p)
	}
	return r.result()
}

var testPath = regexp.MustCompile(`(?i)(^|/)(tests?|__tests__|testing|specs?|testdata|mocks?|__mocks__)/|_test\.|\.test\.|\.spec\.|(^|/)(test_|mock_)[^/]*$|(^|/)[^/]*(Tests?|Mocks?)\.(cs|php)$|\.Tests?/`)

func isTest(p string) bool { return testPath.MatchString(p) }

// model creates the functions and types of a file.
func (r *callResolver) model(u *unit) {
	u.functions = make([]*function, len(u.Definitions))
	u.types = make([]*typ, len(u.Definitions))
	for i := range u.Definitions {
		d := &u.Definitions[i]
		if key := (scopeName{d.Parent, d.Name}); d.Owner == "" || d.Parent >= 0 {
			if first, ok := u.inside[key]; !ok || u.Definitions[first].Declared && !d.Declared {
				u.inside[key] = i
			}
		}
		if d.Kind.IsFunction() {
			u.functions[i] = &function{Definition: d, unit: u, index: i, id: functionID(u.FileFacts, d)}
		} else {
			u.types[i] = &typ{Definition: d, unit: u, index: i, id: typeID(u.FileFacts, d), parts: []place{{unit: u, scope: i}}, methods: map[string][]*function{}}
		}
	}
	for i := range u.Variables {
		v := &u.Variables[i]
		key := scopeName{v.Scope, v.Name}
		u.variables[key] = append(u.variables[key], v)
	}
}

func functionID(f *lang.FileFacts, d *lang.Definition) string {
	return fmt.Sprintf("%s#%s@%d:%d", f.Path, FullName(f, d), d.StartLine, d.StartCol)
}

func typeID(f *lang.FileFacts, d *lang.Definition) string {
	id := f.Path + "#" + FullName(f, d)
	if d.Arity > 0 { // C#: Result and Result<T> are often in one file
		id += fmt.Sprintf("`%d", d.Arity)
	}
	return id
}

// FullName is the name of a definition within its package. In C++ it includes
// the namespace, which the package, a directory, does not tell.
func FullName(f *lang.FileFacts, d *lang.Definition) string {
	if f.Language == "cpp" && d.Namespace != "" {
		return d.Namespace + "::" + d.QualifiedName
	}
	return d.QualifiedName
}

// link merges the parts of types.
func (r *callResolver) link() {
	for _, u := range r.units {
		for i, t := range u.types {
			if t == nil {
				continue
			}
			if u.Language == "csharp" {
				key := csKey{r.csharp.projectDir(u.dir), joinDots(t.Namespace, t.QualifiedName), t.Arity}
				if first := r.keyed[key]; first != nil {
					first.parts = append(first.parts, place{unit: u, scope: i})
					first.Bases = append(first.Bases, t.Bases...)
					u.types[i] = first
					continue
				}
				r.keyed[key] = t
			}
			r.types = append(r.types, t)
		}
	}
}

// own finds the types that functions belong to.
func (r *callResolver) own(u *unit) {
	for _, f := range u.functions {
		if f == nil {
			continue
		}
		if f.Owner != "" {
			if p := f.Parent; p >= 0 && u.types[p] != nil {
				f.owner = u.types[p]
			} else if o, ok := u.rules.(interface {
				ownerOf(*function) *typ
			}); ok {
				f.owner = o.ownerOf(f)
			}
			if f.owner != nil {
				f.owner.methods[f.Name] = append(f.owner.methods[f.Name], f)
			}
		}
		if !f.Declared && !f.Accessor {
			key := ecoName{u.eco, r.fold(u, f.Name)}
			r.byName[key] = append(r.byName[key], f)
		}
	}
}

// fold normalises names, which PHP treats without regard to case.
func (r *callResolver) fold(u *unit, name string) string {
	if u.eco == "php" {
		return strings.ToLower(name)
	}
	return name
}

func (r *callResolver) inherit(t *typ) {
	for _, b := range t.Bases {
		// Bases are looked up from outside of the type.
		at := place{unit: t.unit, scope: t.Parent, line: t.StartLine}
		base := baseType{written: b.Type, implements: b.Implements}
		if v := r.typeValue(at, b.Type, 0); v.kind == instance && v.typ != t {
			base.typ = v.typ
			if v.typ.Kind == lang.DefInterface && t.Kind != lang.DefInterface && t.unit.Language != "go" {
				base.implements = true
			}
			v.typ.subtypes = append(v.typ.subtypes, t)
		}
		t.bases = append(t.bases, base)
	}
}

// Types

var typeParameter = regexp.MustCompile(`^(?:[A-Z][0-9]?|T[A-Z]\w*)$`)

// typeValue evaluates a type to a value of it.
func (r *callResolver) typeValue(at place, t *lang.Type, depth int) value {
	if t == nil || depth > maxDepth {
		return value{}
	}
	switch t.Name {
	case "[]", "map", "()":
		return value{kind: external, written: t, at: at}
	case "self", "static", "this", "Self", "$this":
		if own := r.enclosingType(at); own != nil {
			return value{kind: instance, typ: own, confidence: ViaImport}
		}
		return value{}
	}
	types, c, known := at.unit.rules.typesNamed(at, t)
	switch {
	case len(types) == 0 && (known || typeParameter.MatchString(t.Name)):
		return value{}
	case len(types) == 0:
		return value{kind: external, written: t, at: at}
	case len(types) > 1:
		return value{}
	}
	found := types[0]
	if found.Kind == lang.DefAlias && found.Type != nil {
		return r.typeValue(place{unit: found.unit, scope: found.Parent}, found.Type, depth+1)
	}
	return value{kind: instance, typ: found, written: t, at: at, confidence: c}
}

// enclosingType returns the type whose code a place is in, or nil.
func (r *callResolver) enclosingType(at place) *typ {
	for s := at.scope; s >= 0; s = at.unit.Definitions[s].Parent {
		if t := at.unit.types[s]; t != nil {
			return t
		}
		if f := at.unit.functions[s]; f.owner != nil {
			return f.owner
		}
	}
	return nil
}

// field evaluates a field of a type or its base types.
func (r *callResolver) field(t *typ, name string, depth int) (value, bool) {
	if t.visiting || depth > maxDepth {
		return value{}, false
	}
	t.visiting = true
	defer func() { t.visiting = false }()
	for _, p := range t.parts {
		vars := p.unit.variables[scopeName{p.scope, name}]
		if len(vars) == 0 {
			continue
		}
		// A declaration with a type is worth more than an assignment, and the
		// first assignment more than null in the declaration.
		best := vars[0]
		for _, v := range vars {
			if v.Type != nil {
				best = v
				break
			}
			if best.Init == nil || best.Init.Kind == lang.ExprLiteral {
				best = v
			}
		}
		t.visiting = false
		return r.variable(p, best, depth), true
	}
	for _, f := range t.methods[name] { // properties
		if f.Accessor || f.unit.Language == "python" {
			t.visiting = false
			if v := r.returned(f, 0, depth+1); v.kind != unknown || f.Accessor {
				return v, true
			}
		}
	}
	for _, b := range t.bases {
		if b.typ != nil {
			if v, ok := r.field(b.typ, name, depth+1); ok {
				return v, true
			}
		}
	}
	return value{}, false
}

// methods finds the methods of a type with a name, those of the nearest base
// type if it has none itself. outside means that some base type is not in the
// repo, and could have it.
func (r *callResolver) methods(t *typ, name string, args int) (found []*function, outside bool) {
	name = r.fold(t.unit, name)
	seen := map[*typ]bool{t: true}
	var mismatch []*function
	for level := []*typ{t}; len(level) > 0; {
		var next []*typ
		for _, t := range level {
			candidates := t.methods[name]
			if t.unit.eco == "php" {
				candidates = nil
				for n, ms := range t.methods {
					if strings.EqualFold(n, name) {
						candidates = append(candidates, ms...)
					}
				}
			}
			for _, f := range candidates {
				if f.Accessor || f.Kind == lang.DefConstructor && t.unit.eco != "python" && t.unit.eco != "php" {
					continue
				}
				if accepts(f, args) {
					found = append(found, f)
				} else {
					mismatch = append(mismatch, f)
				}
			}
			for _, b := range t.bases {
				if b.typ == nil {
					outside = true
				} else if !seen[b.typ] {
					seen[b.typ] = true
					next = append(next, b.typ)
				}
			}
		}
		if len(found) > 0 {
			break
		}
		level = next
	}
	if len(found) == 0 {
		found = mismatch
	}
	// The definition of what C++ and TypeScript also declare.
	if defined := slices.DeleteFunc(slices.Clone(found), func(f *function) bool { return f.Declared }); len(defined) > 0 {
		found = defined
	}
	return found, outside
}

func accepts(f *function, args int) bool {
	return args < 0 || args >= f.MinArgs && (f.MaxArgs < 0 || args <= f.MaxArgs)
}

// implementations finds the methods that a call of an abstract method can run.
func (r *callResolver) implementations(at place, t *typ, name string, args int) []*function {
	var found []*function
	seen := map[*typ]bool{t: true}
	queue := r.subtypes(t)
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		if seen[s] {
			continue
		}
		seen[s] = true
		methods, _ := r.methods(s, name, args)
		for _, f := range methods {
			if !f.Declared && !slices.Contains(found, f) {
				found = append(found, f)
			}
		}
		queue = append(queue, r.subtypes(s)...)
	}
	return withoutTests(at, found)
}

func (r *callResolver) subtypes(t *typ) []*typ {
	if t.unit.Language == "go" {
		return r.goTypes[t]
	}
	return t.subtypes
}

// withoutTests drops the functions in test code if there are others and the
// caller is not a test itself.
func withoutTests(at place, functions []*function) []*function {
	if at.unit.test {
		return functions
	}
	if real := slices.DeleteFunc(slices.Clone(functions), func(f *function) bool { return f.unit.test }); len(real) > 0 {
		return real
	}
	return functions
}

// constructors finds the constructors of a type.
func (r *callResolver) constructors(t *typ, args, depth int) []*function {
	if t.constructor != nil {
		return []*function{t.constructor}
	}
	var all, fitting []*function
	for _, ms := range t.methods {
		for _, f := range ms {
			if f.Kind == lang.DefConstructor && !f.Accessor && !f.Declared {
				all = append(all, f)
				if accepts(f, args) {
					fitting = append(fitting, f)
				}
			}
		}
	}
	if len(fitting) > 0 {
		return fitting
	}
	if len(all) == 0 && depth < maxDepth && t.unit.rules.traits().constructorsMerge {
		for _, b := range t.bases {
			if b.typ != nil && !b.implements {
				if found := r.constructors(b.typ, args, depth+1); len(found) > 0 {
					return found
				}
			}
		}
	}
	if args == 1 && t.unit.eco == "c" {
		return nil // a copy
	}
	return all
}

// Expressions

func (r *callResolver) eval(at place, e *lang.Expr, depth int) value {
	if e == nil || depth > maxDepth {
		return value{}
	}
	depth++
	switch e.Kind {
	case lang.ExprLiteral:
		return value{kind: external}
	case lang.ExprName:
		return r.lookup(at, e.Name, depth)
	case lang.ExprMember:
		return r.member(at, r.eval(at, e.X, depth), e.Name, depth)
	case lang.ExprThis:
		if t := r.enclosingType(at); t != nil {
			return value{kind: instance, typ: t, self: true, confidence: Exact}
		}
	case lang.ExprSuper:
		if t := r.enclosingType(at); t != nil {
			return value{kind: instance, typ: superOf(t), self: true, confidence: Exact}
		}
	case lang.ExprType:
		v := r.typeValue(at, e.Type, depth)
		if v.kind == instance {
			v.kind = class
			return v
		}
		if v.kind != unknown {
			// A namespace in C++, a package.
			if m := at.unit.rules.name(at, e.Type.Name); m.kind == module {
				return m
			}
		}
		return v
	case lang.ExprValue:
		return r.typeValue(at, e.Type, depth)
	case lang.ExprIndex:
		return r.element(r.eval(at, e.X, depth), depth)
	case lang.ExprAwait:
		v := r.eval(at, e.X, depth)
		if v.kind == external && v.written != nil && len(v.written.Args) > 0 {
			switch v.written.Name[strings.LastIndexAny(v.written.Name, ".")+1:] {
			case "Promise", "Task", "ValueTask", "Awaitable", "Coroutine":
				return r.typeValue(v.at, v.written.Args[len(v.written.Args)-1], depth)
			}
		}
		return v
	case lang.ExprCall:
		return r.called(at, e, depth)
	}
	return value{}
}

// superOf stands for the base types of t.
func superOf(t *typ) *typ {
	return &typ{Definition: t.Definition, unit: t.unit, index: -1, methods: map[string][]*function{}, bases: t.bases}
}

// element evaluates an index expression or loop.
func (r *callResolver) element(v value, depth int) value {
	if v.kind == instance && v.typ.Kind == lang.DefNamed { // type A []B
		v = r.typeValue(v.typ.parts[0], v.typ.Type, depth)
	}
	if v.written == nil || len(v.written.Args) == 0 || v.kind != external {
		if v.kind == external && v.written == nil {
			return v
		}
		return value{}
	}
	return r.typeValue(v.at, v.written.Args[len(v.written.Args)-1], depth)
}

// variable evaluates a variable declared at a place.
func (r *callResolver) variable(at place, v *lang.Variable, depth int) value {
	if v.Receiver {
		if t := r.enclosingType(at); t != nil {
			return value{kind: instance, typ: t, self: true, confidence: Exact}
		}
		return value{}
	}
	if r.active[v] {
		return value{}
	}
	r.active[v] = true
	defer delete(r.active, v)
	at.line = v.Line
	if v.Type != nil {
		return r.typeValue(at, v.Type, depth+1)
	}
	if v.Init != nil && v.Init.Kind == lang.ExprName && v.Init.Name == v.Name {
		// x := x in a loop, or {x} in an object: another x.
		at.line--
		if v.Scope >= 0 && at.unit.types[v.Scope] != nil {
			at.scope = at.unit.Definitions[v.Scope].Parent
		}
	}
	e := r.eval(at, v.Init, depth+1)
	if e.kind == external && v.Init.Kind == lang.ExprLiteral {
		e.written = nil
	}
	return e
}

// lookup evaluates a name from the inside out.
func (r *callResolver) lookup(at place, name string, depth int) value {
	u := at.unit
	tr := u.rules.traits()
	implicit := func(t *typ) (value, bool) {
		if found, _ := r.methods(t, name, -1); len(found) > 0 {
			return value{kind: callable, functions: found, typ: t, confidence: Exact}, true
		}
		return r.field(t, name, depth)
	}
	for s := at.scope; ; s = u.Definitions[s].Parent {
		if s >= 0 && u.types[s] != nil {
			if tr.implicitThis {
				if v, ok := implicit(u.types[s]); ok {
					return v
				}
			}
			continue
		}
		if s >= 0 || tr.fileScope {
			if i, ok := u.inside[scopeName{s, name}]; ok {
				if f := u.functions[i]; f != nil && !f.Declared {
					return value{kind: callable, functions: []*function{f}, confidence: Exact}
				} else if t := u.types[i]; t != nil {
					return r.classValue(t, Exact, depth)
				}
			}
		}
		if s == at.scope || !tr.noOuterVariables {
			if v := pick(u.variables[scopeName{s, name}], at.line, s != at.scope); v != nil {
				return r.variable(place{unit: u, scope: s, line: at.line}, v, depth)
			}
		}
		if s < 0 {
			break
		}
		if f := u.functions[s]; tr.implicitThis && f.owner != nil && f.Parent < 0 {
			if v, ok := implicit(f.owner); ok {
				return v
			}
		}
	}
	return u.rules.name(at, name)
}

// classValue is the value of the name of a type.
func (r *callResolver) classValue(t *typ, c Confidence, depth int) value {
	if t.Kind == lang.DefAlias && t.Type != nil {
		v := r.typeValue(place{unit: t.unit, scope: t.Parent}, t.Type, depth+1)
		if v.kind == instance {
			v.kind = class
		}
		return v
	}
	if t.Kind == lang.DefObject {
		return value{kind: instance, typ: t, confidence: c, self: c == Exact}
	}
	return value{kind: class, typ: t, confidence: c}
}

// pick chooses the variable that is visible at a line: the last one declared
// before it. In an outer function or the file, code runs after later
// declarations as well.
func pick(vars []*lang.Variable, line int, outer bool) *lang.Variable {
	var best *lang.Variable
	for _, v := range vars {
		if v.Line <= line && line <= v.EndLine {
			best = v
		}
	}
	if best == nil && outer {
		for _, v := range vars {
			if line <= v.EndLine {
				return v
			}
		}
	}
	return best
}

func (r *callResolver) member(at place, x value, name string, depth int) value {
	switch x.kind {
	case module:
		return at.unit.rules.member(at, x, name)
	case external:
		if inner, ok := r.pointee(x, depth); ok {
			return r.member(at, inner, name, depth)
		}
		return value{kind: external}
	case instance, class:
		if v, ok := r.field(x.typ, name, depth); ok {
			return v
		}
		if x.kind == class { // a nested type
			for _, p := range x.typ.parts {
				if i, ok := p.unit.inside[scopeName{p.scope, name}]; ok && p.unit.types[i] != nil {
					return r.classValue(p.unit.types[i], x.confidence, depth)
				}
			}
		}
		if _, outside := r.methods(x.typ, name, -1); outside {
			return value{kind: external}
		}
	}
	return value{}
}

// pointee looks through the smart pointers of C++.
func (r *callResolver) pointee(x value, depth int) (value, bool) {
	if x.written == nil || len(x.written.Args) == 0 || x.at.unit == nil || x.at.unit.eco != "c" {
		return value{}, false
	}
	switch x.written.Name[strings.LastIndexByte(x.written.Name, ':')+1:] {
	case "unique_ptr", "shared_ptr", "optional", "weak_ptr", "reference_wrapper", "atomic":
		return r.typeValue(x.at, x.written.Args[0], depth+1), true
	}
	return value{}, false
}

// called evaluates the result of a call.
func (r *callResolver) called(at place, e *lang.Expr, depth int) value {
	c := lang.Call{Args: -1, Line: at.line}
	switch e.X.Kind {
	case lang.ExprName:
		c.Name = e.X.Name
	case lang.ExprMember:
		c.Name, c.Receiver = e.X.Name, e.X.X
	case lang.ExprType: // f<T>()
		c.Name = e.X.Type.Name
	default:
		return value{}
	}
	o := r.target(at, &c, depth)
	switch {
	case o.created != nil:
		return value{kind: instance, typ: o.created, confidence: ViaImport}
	case len(o.functions) > 0:
		// Overloads and implementations of an interface mostly agree.
		return r.returned(o.functions[0], e.N, depth)
	case o.external:
		if o.receiver.kind == external && c.Name == "get" {
			if v, ok := r.pointee(o.receiver, depth); ok {
				return v
			}
		}
		return value{kind: external}
	}
	return value{}
}

// returned evaluates what a function returns.
func (r *callResolver) returned(f *function, n, depth int) value {
	if depth > maxDepth || r.active[f] {
		return value{}
	}
	r.active[f] = true
	defer delete(r.active, f)
	at := place{unit: f.unit, scope: f.index, line: f.EndLine}
	if f.Type == nil {
		if n > 0 {
			return value{}
		}
		return r.eval(at, f.Result, depth+1)
	}
	t := f.Type
	if t.Name == "()" && len(t.Args) > 0 {
		if n >= len(t.Args) {
			return value{}
		}
		t = t.Args[n]
	} else if n > 0 {
		return value{}
	}
	return r.typeValue(at, t, depth+1)
}

// Calls

// outcome is what a call was resolved to.
type outcome struct {
	functions  []*function
	confidence Confidence
	created    *typ // by a constructor
	external   bool
	notACall   bool
	// known means that the receiver has a type of the repo that lacks the
	// method: a function in a field, or one added at run time.
	known    bool
	receiver value
}

// target resolves a call without guessing by name. The zero outcome means that
// this is still possible.
func (r *callResolver) target(at place, c *lang.Call, depth int) outcome {
	if depth > maxDepth {
		return outcome{}
	}
	if c.New {
		return r.construction(at, c, depth)
	}
	if c.Dynamic {
		return outcome{}
	}
	var v value
	if c.Receiver == nil {
		v = r.lookup(at, c.Name, depth)
		if v.kind == unknown && depth < maxDepth {
			// const f = g, or const {f} = useThings()
			if e, _ := r.initialiser(at, c.Name); e != nil && (e.Kind == lang.ExprMember || e.Kind == lang.ExprName && e.Name != c.Name) {
				call := lang.Call{Name: e.Name, Receiver: e.X, Args: c.Args}
				o := r.target(at, &call, depth+1)
				o.confidence = weaker(cmp.Or(o.confidence, ByName), ViaImport)
				return o
			}
		}
	} else {
		x := r.eval(at, c.Receiver, depth)
		if x.kind == callable { // f.bind(), or f.m() after f.m = function () {}
			f := x.functions[0]
			t := r.keyed[[2]any{f.unit, f.Name}]
			if t == nil {
				return outcome{external: true}
			}
			x = value{kind: class, typ: t, confidence: ViaImport}
		}
		switch x.kind {
		case unknown:
			return outcome{}
		case module:
			v = at.unit.rules.member(at, x, c.Name)
		case external:
			if inner, ok := r.pointee(x, depth); ok && inner.kind == instance {
				x = inner
			} else {
				return outcome{external: true, receiver: x}
			}
			fallthrough
		default:
			return r.methodCall(at, x, c, depth)
		}
	}
	return r.invoke(at, v, c, depth)
}

// initialiser returns what a variable is initialised with, if there is one of
// this name.
func (r *callResolver) initialiser(at place, name string) (e *lang.Expr, found bool) {
	for s := at.scope; ; s = at.unit.Definitions[s].Parent {
		if v := pick(at.unit.variables[scopeName{s, name}], at.line, s != at.scope); v != nil {
			return v.Init, true
		}
		if s < 0 {
			return nil, false
		}
	}
}

// invoke calls a value.
func (r *callResolver) invoke(at place, v value, c *lang.Call, depth int) outcome {
	switch v.kind {
	case external:
		return outcome{external: true}
	case class:
		if !at.unit.rules.traits().callsConstruct {
			return outcome{notACall: true} // a conversion
		}
		return r.construct(v.typ, c.Args, v.confidence)
	case callable:
		found := v.functions
		if fitting := slices.DeleteFunc(slices.Clone(found), func(f *function) bool { return !accepts(f, c.Args) }); len(fitting) > 0 {
			found = fitting
		}
		if v.typ != nil { // unqualified call of a method
			found, _ = r.methods(v.typ, c.Name, c.Args)
		}
		if t := v.typ; t != nil && allDeclared(found) {
			return r.implemented(at, t, c)
		}
		return outcome{functions: found, confidence: v.confidence}
	case module:
		// module.exports = function
		if x, ok := at.unit.rules.(*jsRules); ok {
			if v := x.exported(v.module.(*unit), "module.exports", 0); v.kind != unknown && v.kind != module {
				o := r.invoke(at, v, c, depth+1)
				o.confidence = weaker(cmp.Or(o.confidence, ByName), ViaImport)
				return o
			}
		}
	}
	return outcome{}
}

func allDeclared(functions []*function) bool {
	return !slices.ContainsFunc(functions, func(f *function) bool { return !f.Declared })
}

// implemented links a call of an abstract method to its implementations: to a
// single one without much doubt.
func (r *callResolver) implemented(at place, t *typ, c *lang.Call) outcome {
	found := r.implementations(at, t, c.Name, c.Args)
	if len(found) == 0 {
		return outcome{}
	}
	return outcome{functions: found, confidence: ViaImport}
}

func (r *callResolver) methodCall(at place, x value, c *lang.Call, depth int) outcome {
	found, outside := r.methods(x.typ, c.Name, c.Args)
	confidence := ViaImport
	if x.self || x.kind == class {
		confidence = x.confidence
	}
	if len(found) > 0 {
		if !allDeclared(found) {
			return outcome{functions: found, confidence: confidence, receiver: x}
		}
		if o := r.implemented(at, x.typ, c); len(o.functions) > 0 {
			return o
		}
		return outcome{known: true, receiver: x}
	}
	// A field can hold a function, and has the type of it in Go and C#.
	if v, ok := r.field(x.typ, c.Name, depth); ok {
		if v.kind == callable || v.kind == class {
			o := r.invoke(at, v, c, depth+1)
			o.confidence = weaker(cmp.Or(o.confidence, ByName), ViaImport)
			return o
		}
		return outcome{external: v.kind == external, known: true, receiver: x}
	}
	if x.kind == class {
		if v := r.member(at, x, c.Name, depth); v.kind == class {
			return r.invoke(at, v, c, depth)
		}
	}
	if e, ok := at.unit.rules.(*csharpRules); ok {
		if o := e.extension(at, c); len(o.functions) > 0 {
			return o
		}
	}
	return outcome{external: outside, known: true, receiver: x}
}

func (r *callResolver) construction(at place, c *lang.Call, depth int) outcome {
	if c.Type == nil { // super(), this()
		x := r.eval(at, c.Receiver, depth)
		if x.kind != instance {
			return outcome{notACall: true}
		}
		if c.Receiver.Kind == lang.ExprThis {
			return r.construct(x.typ, c.Args, Exact)
		}
		for _, b := range x.typ.bases {
			if b.typ != nil && !b.implements {
				return r.construct(b.typ, c.Args, Exact)
			}
		}
		return outcome{external: true}
	}
	v := r.typeValue(at, c.Type, depth)
	if v.kind == external || v.kind == unknown {
		if v.kind == unknown || c.Tentative {
			return outcome{notACall: c.Tentative}
		}
		return outcome{external: true}
	}
	return r.construct(v.typ, c.Args, v.confidence)
}

func (r *callResolver) construct(t *typ, args int, c Confidence) outcome {
	found := r.constructors(t, args, 0)
	return outcome{functions: found, created: t, confidence: c, notACall: len(found) == 0}
}

// place of a call site.
func (u *unit) placeOf(c *lang.Call) place { return place{unit: u, scope: c.Caller, line: c.Line} }

func (r *callResolver) resolve(u *unit, c *lang.Call) {
	cr, _ := u.rules.(*cRules)
	at := u.placeOf(c)
	o := r.target(at, c, 0)
	switch {
	case len(o.functions) > 0:
		r.connect(at, c, o)
	case o.notACall:
	case o.external && u.eco == "c" && c.Receiver == nil && c.Type == nil && len(cr.macros[c.Name]) > 0: // a macro
	case o.external:
		if c.Receiver != nil {
			r.foreign[ecoName{u.eco, r.fold(u, c.Name)}] = true
		}
		r.outside(at)
	case o.known:
		r.caller(at)
		r.count(u).Unresolved++
	default:
		r.pending = append(r.pending, pendingCall{at, c})
	}
}

func (r *callResolver) count(u *unit) *CallCounts {
	n := r.counts[u]
	if n == nil {
		n = &CallCounts{}
		r.counts[u] = n
	}
	return n
}

func (r *callResolver) caller(at place) *function {
	if at.scope >= 0 {
		return at.unit.functions[at.scope]
	}
	u := at.unit
	if u.module == nil {
		d := &lang.Definition{Kind: ModuleKind, Name: moduleName, QualifiedName: moduleName, StartLine: 1, StartCol: 1, EndLine: max(1, u.LOC), Parent: -1}
		u.module = &function{Definition: d, unit: u, index: -1, id: functionID(u.FileFacts, d)}
	}
	return u.module
}

func (r *callResolver) outside(at place) {
	r.caller(at).calls++
	r.count(at.unit).External++
}

// connect adds the edges of one call site.
func (r *callResolver) connect(at place, c *lang.Call, o outcome) {
	found := slices.CompactFunc(o.functions, func(a, b *function) bool { return a == b })
	n := len(found)
	if n > 1 && o.confidence != ByName {
		o.confidence = ByName
		if at.unit.Language != "cpp" && sameVariant(found) { // in C++ they are more likely overloads
			o.confidence = ViaImport
		}
	}
	if n > maxCandidates {
		r.caller(at)
		r.count(at.unit).Unresolved++
		return
	}
	counts := r.count(at.unit)
	switch o.confidence {
	case Exact:
		counts.Exact++
	case ViaImport:
		counts.Import++
	default:
		counts.Name++
	}
	caller := r.caller(at)
	for _, f := range found {
		key := [2]*function{caller, f}
		e := r.edges[key]
		if e == nil {
			r.edges[key] = &CallEdge{Caller: caller.id, Callee: f.id, Count: 1, Line: c.Line, Confidence: o.confidence, Candidates: n}
			r.order = append(r.order, key)
			continue
		}
		e.Count++
		e.Line = min(e.Line, c.Line)
		if o.confidence.rank() > e.Confidence.rank() {
			e.Confidence = o.confidence
		}
		e.Candidates = min(e.Candidates, n)
	}
}

// sameVariant reports whether functions are alternatives of which a build has
// only one: functions of the same name for several platforms, in one file
// under #if or in one Go package.
func sameVariant(functions []*function) bool {
	first := functions[0]
	for _, f := range functions[1:] {
		if f.QualifiedName != first.QualifiedName || f.MinArgs != first.MinArgs || f.MaxArgs != first.MaxArgs ||
			f.unit != first.unit && !(f.unit.Language == "go" && f.unit.dir == first.unit.dir) {
			return false
		}
		if f.unit.Language != "c" && f.unit.Language != "go" && f.unit.Language != "python" {
			return false
		}
	}
	return true
}

// guess resolves a call by name alone.
//
// Left out are names that say nothing, which the repo itself tells: those that
// many of its functions have, and those that it also calls on values from
// elsewhere, such as get on a map. Of the functions that remain and take the
// arguments, those are preferred that the file can see. A method in JavaScript
// has to be in this file or, for a module, in one that it depends on; there are
// too many objects from elsewhere. Of copies of a PHP class the one counts that
// an autoloader finds.
// Test code counts for tests only.
func (r *callResolver) guess(p pendingCall) {
	u, c := p.at.unit, p.call
	key := ecoName{u.eco, r.fold(u, c.Name)}
	all := r.byName[key]
	drop := func() {
		r.caller(p.at)
		if len(all) == 0 {
			r.outside(p.at) // the repo has no such function
			return
		}
		r.count(u).Unresolved++
	}
	method := c.Receiver != nil || c.Dynamic
	if len(all) == 0 || c.New || method && (len(all) > commonName || r.foreign[key]) || u.Language == "c" && method {
		drop()
		return
	}
	var found []*function
	for _, f := range all {
		if accepts(f, c.Args) && (f.owner != nil) == method && !(f.Static && f.unit != u && f.unit.Language == "c") &&
			(method || f.Parent < 0 || f.unit.eco == "php") {
			found = append(found, f)
		}
	}
	if !method {
		if _, variable := r.initialiser(p.at, c.Name); variable || !r.seesGlobals(p.at) {
			found = nil
		}
	}
	if !u.test {
		found = slices.DeleteFunc(found, func(f *function) bool { return f.unit.test })
	}
	if method && u.eco == "javascript" {
		if x := c.Receiver; x != nil && x.Kind == lang.ExprMember && x.Name == "prototype" {
			drop() // Base.prototype.run.call(this) is not the method of this name that is known
			return
		}
		near := r.reachable(u)
		found = slices.DeleteFunc(found, func(f *function) bool {
			return f.unit != u && !(isModule(u) && near[f.unit])
		})
	}
	if u.eco == "php" {
		found = slices.DeleteFunc(found, func(f *function) bool {
			return f.owner != nil && !namedAfter(f.unit.Path, f.owner.Name) && slices.ContainsFunc(all, func(o *function) bool {
				return o.owner != nil && o.QualifiedName == f.QualifiedName && namedAfter(o.unit.Path, o.owner.Name)
			})
		})
	}
	if len(found) > 1 {
		near := r.reachable(u)
		if visible := slices.DeleteFunc(slices.Clone(found), func(f *function) bool { return !near[f.unit] }); len(visible) > 0 {
			found = visible
		}
	}
	if len(found) == 0 || len(found) > maxCandidates {
		drop()
		return
	}
	r.connect(p.at, c, outcome{functions: found, confidence: ByName})
}

// seesGlobals reports whether an unqualified name can refer to a function in a
// file that is not imported: in C with a declaration that was not found, in PHP
// always, in JavaScript among scripts that are no modules.
func (r *callResolver) seesGlobals(at place) bool {
	switch at.unit.eco {
	case "c", "php":
		return true
	case "javascript":
		return !isModule(at.unit)
	}
	return false
}

// reachable returns the files that a file depends on, directly or not.
func (r *callResolver) reachable(u *unit) map[*unit]bool {
	if u.near != nil {
		return u.near
	}
	u.near = map[*unit]bool{u: true}
	for queue := []*unit{u}; len(queue) > 0; queue = queue[1:] {
		for _, imp := range queue[0].imports {
			for _, p := range imp.Target.Files {
				if next := r.byPath[p]; next != nil && !u.near[next] {
					u.near[next] = true
					queue = append(queue, next)
				}
			}
		}
	}
	return u.near
}

func (r *callResolver) result() CallGraph {
	var g CallGraph
	for _, u := range r.units {
		covered := 0
		add := func(f *function, loc int) {
			node := Function{ID: f.id, Definition: f.Definition, File: u.FileFacts, LOC: loc, External: f.calls}
			if f.owner != nil && f.owner.Kind != lang.DefObject {
				node.Type = f.owner.id
			}
			g.Functions = append(g.Functions, node)
		}
		end := 0
		for i, f := range u.functions {
			if d := &u.Definitions[i]; d.StartLine > end {
				covered += d.EndLine - d.StartLine + 1
				end = d.EndLine
			}
			if f != nil && !f.Declared {
				add(f, f.EndLine-f.StartLine+1)
			}
		}
		if u.module != nil {
			add(u.module, max(1, u.LOC-covered))
		}
		if c := r.counts[u]; c != nil {
			g.Stats = append(g.Stats, FileCalls{u.Path, *c})
		}
	}
	seen := map[string]bool{}
	for _, t := range r.types {
		if t.Kind == lang.DefAlias || t.Kind == lang.DefObject || seen[t.id] {
			continue
		}
		seen[t.id] = true
		g.Types = append(g.Types, TypeNode{ID: t.id, Definition: t.Definition, File: t.unit.FileFacts})
	}
	linked := map[[2]string]bool{}
	inherit := func(from, to *typ, implements bool) {
		if key := [2]string{from.id, to.id}; seen[from.id] && seen[to.id] && !linked[key] && from != to {
			linked[key] = true
			g.Inherits = append(g.Inherits, Inheritance{from.id, to.id, implements})
		}
	}
	for _, t := range r.types {
		for _, b := range t.bases {
			if b.typ != nil {
				inherit(t, b.typ, b.implements)
			}
		}
		for _, s := range r.goTypes[t] {
			inherit(s, t, true)
		}
	}
	for _, key := range r.order {
		g.Edges = append(g.Edges, *r.edges[key])
	}
	return g
}
