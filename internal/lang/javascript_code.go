package lang

import (
	"slices"
	"strings"
)

// jsCode extracts definitions and calls from JavaScript and TypeScript.
//
// A JSX element <Foo/> counts as a call of the component Foo, as it does for the
// TypeScript compiler: without this the components of an application would seem
// unrelated.
type jsCode struct{ builder }

func (javascript) code(root *syn, src []byte, facts *FileFacts) { extractJS(root, src, facts) }
func (typescript) code(root *syn, src []byte, facts *FileFacts) { extractJS(root, src, facts) }

func extractJS(root *syn, src []byte, facts *FileFacts) {
	v := jsCode{newBuilder(root, src, facts)}
	v.walk(root)
}

func (v *jsCode) children(n *syn) {
	for c := range n.children() {
		v.walk(c)
	}
}

var jsFunctionKinds = []string{"arrow_function", "function_expression", "function", "generator_function"}

func (v *jsCode) walk(n *syn) {
	if n == nil {
		return
	}
	switch n.kind {
	case "comment", "import_statement", "string", "type_annotation", "type_arguments", "import_alias":
	case "export_statement":
		v.export(n)
	case "function_declaration", "generator_function_declaration":
		if nm := n.child("name"); nm != nil {
			v.function(n, Definition{Kind: DefFunction, Name: v.text(nm)}, n)
		}
	case "arrow_function", "function_expression", "function", "generator_function":
		v.anonymous(n)
	case "class_declaration", "abstract_class_declaration", "class":
		v.class(n, v.text(n.child("name")))
	case "interface_declaration":
		v.interfaceType(n, DefInterface, n.child("body"))
	case "type_alias_declaration":
		if t := n.child("value"); t.is("object_type") {
			v.interfaceType(n, DefAlias, t)
		} else if nm := n.child("name"); nm != nil {
			v.define(n, Definition{Kind: DefAlias, Name: v.text(nm), Type: v.typ(t)}, ".")
		}
	case "enum_declaration":
		if nm := n.child("name"); nm != nil {
			v.define(n, Definition{Kind: DefEnum, Name: v.text(nm)}, ".")
		}
	case "statement_block", "for_statement", "for_in_statement", "switch_body", "catch_clause":
		v.block(n, func() {
			switch n.kind {
			case "for_in_statement":
				if n.child("left") != nil {
					var element *Expr
					if n.child("operator").is("of") {
						element = over(ExprIndex, v.expr(n.child("right")), "")
					}
					v.pattern(n.child("left"), nil, element)
				}
			case "catch_clause":
				v.pattern(n.child("parameter"), nil, nil)
			}
			v.children(n)
		})
	case "variable_declarator":
		v.declarator(n)
	case "assignment_expression":
		v.assignment(n)
	case "return_statement":
		v.result(v.expr(n.at(0)))
		v.children(n)
	case "object":
		// The functions in an object without a name are anonymous.
		for c := range n.children() {
			switch c.kind {
			case "method_definition":
				v.anonymous(c)
			case "pair":
				v.walk(c.child("value"))
			default:
				v.walk(c)
			}
		}
	case "method_definition":
		v.anonymous(n)
	case "call_expression":
		v.invocation(n)
	case "new_expression":
		if t := v.typ(n.child("constructor")); t != nil {
			v.create(n.child("constructor"), t, v.arguments(n))
		} else {
			v.walk(n.child("constructor"))
		}
		v.children(n.child("arguments"))
	case "jsx_opening_element", "jsx_self_closing_element":
		if nm := n.child("name"); nm != nil {
			if nm.is("identifier") && strings.ToLower(v.text(nm)[:1]) != v.text(nm)[:1] {
				v.call(nm, false, nil, -1)
			} else if nm.is("member_expression", "nested_identifier") {
				if last := nm.child("property"); last != nil {
					v.call(last, true, v.expr(nm.child("object")), -1)
				}
			}
		}
		for c := range n.children() {
			if c.field != "name" {
				v.walk(c)
			}
		}
	default:
		v.children(n)
	}
}

func (v *jsCode) export(n *syn) {
	declaration, val := n.child("declaration"), n.child("value")
	isDefault := false
	for c := n.first; c != nil; c = c.next {
		isDefault = isDefault || c.kind == "default"
	}
	add := func(name, local string) { v.facts.Exports = append(v.facts.Exports, Binding{Name: name, Local: local}) }
	if v.def >= 0 { // in a TypeScript namespace
		v.children(n)
		return
	}
	switch {
	case declaration != nil:
		if declaration.is("lexical_declaration", "variable_declaration") {
			for d := range declaration.children() {
				if nm := d.child("name"); nm.is("identifier") {
					add(v.text(nm), v.text(nm))
				} else if nm != nil {
					for _, name := range v.bound(nm) {
						add(name, name)
					}
				}
			}
		} else if nm := declaration.child("name"); nm != nil {
			if isDefault {
				add("default", v.text(nm))
			} else {
				add(v.text(nm), v.text(nm))
			}
		}
		v.walk(declaration)
	case val != nil:
		switch {
		case val.is("identifier"):
			add("default", v.text(val))
		case v.named(val, "default", n):
			add("default", "default")
		default:
			v.declareDefault(val)
			add("default", "default")
			v.walk(val)
		}
	case n.child("source") == nil:
		for s := range n.find("export_clause").children() {
			if nm := s.child("name"); nm != nil {
				exported := v.text(nm)
				if alias := s.child("alias"); alias != nil {
					exported = strings.Trim(v.text(alias), `"'`)
				}
				add(exported, v.text(nm))
			}
		}
		v.children(n)
	}
}

// declareDefault gives the value of `export default <expression>` a name.
func (v *jsCode) declareDefault(val *syn) {
	v.facts.Variables = append(v.facts.Variables, Variable{
		Name: "default", Scope: -1, Line: val.line, EndLine: v.end, Init: v.expr(val),
	})
}

// wrappers are the functions of React that return what they are given, for the
// purposes of a call graph.
var jsWrappers = []string{"useCallback", "memo", "forwardRef", "observer"}

// functionIn returns the function that an expression evaluates to, or nil.
func (v *jsCode) functionIn(n *syn) *syn {
	switch {
	case n == nil:
	case slices.Contains(jsFunctionKinds, n.kind):
		return n
	case n.is("parenthesized_expression", "as_expression", "satisfies_expression"):
		return v.functionIn(n.at(0))
	case n.is("call_expression"):
		fn := v.text(n.child("function"))
		if slices.Contains(jsWrappers, fn[strings.LastIndexByte(fn, '.')+1:]) {
			return v.functionIn(n.child("arguments").at(0))
		}
	}
	return nil
}

// named defines what a value is if it is bound to a name: a function, a class or
// an object with functions. It returns false for any other value, which is then
// still to be visited.
func (v *jsCode) named(val *syn, name string, at *syn) bool {
	if fn := v.functionIn(val); fn != nil {
		d := Definition{Kind: DefFunction, Name: name}
		if outer := v.current(); outer != nil && !outer.Kind.IsFunction() {
			d.Kind = DefMethod
		}
		v.function(at, d, fn)
		if val.kind == "call_expression" { // the dependencies of useCallback
			for c := range val.child("arguments").children() {
				if c != fn {
					v.walk(c)
				}
			}
		}
		return true
	}
	for val.is("as_expression", "satisfies_expression", "parenthesized_expression") {
		val = val.at(0)
	}
	if val.is("call_expression") && v.text(val.child("function")) == "Object.freeze" {
		val = val.child("arguments").at(0)
	}
	switch {
	case val.is("class"):
		v.class(val, name)
		return true
	case val.is("object"):
		v.object(val, name, at)
		return true
	}
	return false
}

func (v *jsCode) object(n *syn, bound string, at *syn) {
	v.within(v.define(at, Definition{Kind: DefObject, Name: bound}, "."), func() {
		for c := range n.children() {
			switch c.kind {
			case "method_definition":
				v.member(c, false)
			case "pair":
				key, val := c.child("key"), c.child("value")
				if key.is("property_identifier", "string", "identifier") {
					nm := strings.Trim(v.text(key), `"'`)
					if val != nil && v.named(val, nm, c) {
						continue
					}
					k := *key
					if key.kind == "string" {
						k.start, k.end = key.start+1, key.end-1
					}
					v.declare(&k, nil, v.expr(val))
				}
				v.walk(val)
			case "shorthand_property_identifier":
				v.declare(c, nil, name(v.text(c)))
			default:
				v.walk(c)
			}
		}
	})
}

func (v *jsCode) function(n *syn, d Definition, fn *syn) {
	params := fn.child("parameters")
	if params == nil {
		params = fn.child("parameter") // x => ...
	}
	d.MinArgs, d.MaxArgs = v.arity(params)
	d.Type = v.typ(fn.child("return_type"))
	v.within(v.define(n, d, "."), func() {
		v.parameters(params)
		body := fn.child("body")
		if body != nil && body.kind != "statement_block" {
			v.result(v.expr(body))
			v.walk(body)
		} else {
			v.children(body)
		}
	})
}

func (v *jsCode) anonymous(fn *syn) {
	v.block(fn, func() {
		params := fn.child("parameters")
		if params == nil {
			params = fn.child("parameter")
		}
		v.parameters(params)
		// What it returns is not what the function around it returns.
		mark := Expr{}
		d := v.current()
		if d != nil && d.Result == nil {
			d.Result = &mark
		}
		def := v.def
		v.walk(fn.child("body"))
		if d != nil {
			if d = &v.facts.Definitions[def]; d.Result == &mark {
				d.Result = nil
			}
		}
	})
}

func (v *jsCode) arity(params *syn) (int, int) {
	if params.is("identifier") {
		return 0, -1
	}
	// JavaScript does not mind a wrong number of arguments; TypeScript does.
	lo, hi := 0, 0
	for p := range params.children() {
		switch p.kind {
		case "required_parameter":
			if p.child("pattern").is("rest_pattern") {
				hi = -1
			} else if p.child("pattern").is("this") {
				continue
			} else if hi >= 0 {
				if hi++; p.child("value") == nil {
					lo = hi
				}
			}
		case "optional_parameter":
			if hi >= 0 {
				hi++
			}
		case "comment":
		default:
			return 0, -1
		}
	}
	return lo, hi
}

func (v *jsCode) parameters(params *syn) {
	if params.is("identifier") {
		v.declare(params, nil, nil)
		return
	}
	for p := range params.children() {
		target := p
		var t *Type
		var init *Expr
		if p.is("required_parameter", "optional_parameter") {
			target, t = p.child("pattern"), v.typ(p.child("type"))
			init = v.expr(p.child("value"))
			if p.find("accessibility_modifier", "readonly") != nil { // also a field of the class
				if class := v.enclosing(false); class >= 0 {
					v.declareIn(class, target, t, init)
				}
			}
			v.walk(p.child("value"))
		} else if p.is("assignment_pattern") {
			target, init = p.child("left"), v.expr(p.child("right"))
			v.walk(p.child("right"))
		}
		if target.is("rest_pattern") {
			target = target.at(0)
		}
		v.pattern(target, t, init)
	}
}

// pattern declares the names in a binding pattern.
func (v *jsCode) pattern(n *syn, t *Type, init *Expr) {
	if n == nil {
		return
	}
	from := init
	if t != nil {
		from = value(t)
	}
	switch n.kind {
	case "identifier", "shorthand_property_identifier_pattern":
		if t != nil {
			init = nil
		}
		v.declare(n, t, init)
	case "object_pattern":
		for c := range n.children() {
			switch c.kind {
			case "shorthand_property_identifier_pattern":
				v.declare(c, nil, member(from, v.text(c)))
			case "pair_pattern":
				v.pattern(c.child("value"), nil, member(from, strings.Trim(v.text(c.child("key")), `"'`)))
			case "object_assignment_pattern", "assignment_pattern":
				left := c.child("left")
				v.pattern(left, nil, member(from, v.text(left)))
				v.walk(c.child("right"))
			case "rest_pattern":
				v.pattern(c.at(0), nil, nil)
			}
		}
	case "array_pattern":
		for c := range n.children() {
			v.pattern(c, nil, nil)
		}
	case "assignment_pattern":
		v.pattern(n.child("left"), t, init)
		v.walk(n.child("right"))
	case "rest_pattern":
		v.pattern(n.at(0), nil, nil)
	}
}

// bound lists the names in a pattern.
func (v *jsCode) bound(n *syn) []string {
	at := len(v.facts.Variables)
	v.pattern(n, nil, nil)
	var names []string
	for _, x := range v.facts.Variables[at:] {
		names = append(names, x.Name)
	}
	v.facts.Variables = v.facts.Variables[:at]
	return names
}

func (v *jsCode) declarator(n *syn) {
	nm, val := n.child("name"), n.child("value")
	if val.is("call_expression", "await_expression", "member_expression") && v.isImport(val) {
		return // require("x"), import("x")
	}
	if nm.is("identifier") && val != nil && v.named(val, v.text(nm), n) {
		return
	}
	v.pattern(nm, v.typ(n.child("type")), v.expr(val))
	v.walk(val)
}

func (v *jsCode) isImport(n *syn) bool {
	switch {
	case n.is("await_expression", "parenthesized_expression"):
		return v.isImport(n.at(0))
	case n.is("member_expression"):
		return v.isImport(n.child("object"))
	case n.is("call_expression"):
		fn := n.child("function")
		return fn.is("import") || fn.is("identifier") && v.text(fn) == "require" && n.child("arguments").at(0).is("string")
	}
	return false
}

// assignment handles the ways to define functions by assigning them:
//
//	module.exports = f, exports.f = function () {}
//	F.prototype.m = function () {}, F.m = ..., this.m = ...
func (v *jsCode) assignment(n *syn) {
	left, right := n.child("left"), n.child("right")
	if !left.is("member_expression") {
		v.children(n)
		return
	}
	object, property := left.child("object"), v.text(left.child("property"))
	target := v.text(object)
	export := func(name, local string) { v.facts.Exports = append(v.facts.Exports, Binding{Name: name, Local: local}) }
	switch {
	case v.text(left) == "module.exports":
		switch {
		case right.is("identifier"):
			export("module.exports", v.text(right))
		case v.def < 0 && v.named(right, "module.exports", n):
			export("module.exports", "module.exports")
			return
		case right.is("assignment_expression"):
		default:
			v.facts.Variables = append(v.facts.Variables, Variable{
				Name: "module.exports", Scope: -1, Line: n.line, EndLine: v.end, Init: v.expr(right),
			})
			export("module.exports", "module.exports")
		}
	case target == "exports" || target == "module.exports":
		if right.is("identifier") {
			export(property, v.text(right))
		} else if v.def < 0 && right != nil && v.functionIn(right) != nil && v.named(right, property, n) {
			export(property, property)
			return
		}
	case object.is("this"):
		class := v.enclosing(false)
		if class < 0 {
			break
		}
		if fn := v.functionIn(right); fn != nil {
			v.memberOf(class, n, property, fn)
			return
		}
		v.declareIn(class, left.child("property"), nil, v.expr(right))
	case strings.HasSuffix(target, ".prototype") || object.is("identifier"):
		if fn := v.functionIn(right); fn != nil && v.def < 0 {
			owner := strings.TrimSuffix(target, ".prototype")
			d := Definition{Kind: DefMethod, Name: property, Owner: owner, QualifiedName: owner + "." + property}
			v.function(n, d, fn)
			return
		}
	}
	v.children(n)
}

// memberOf defines a method of a class from inside of another method.
func (v *jsCode) memberOf(class int, n *syn, name string, fn *syn) {
	owner := v.facts.Definitions[class].QualifiedName
	v.function(n, Definition{Kind: DefMethod, Name: name, Owner: owner, QualifiedName: owner + "." + name}, fn)
}

func (v *jsCode) class(n *syn, name string) {
	d := Definition{Kind: DefClass, Name: name}
	heritage := n.find("class_heritage")
	if heritage.find("extends_clause", "implements_clause") == nil {
		if t := v.typ(heritage.at(0)); t != nil { // JavaScript
			d.Bases = append(d.Bases, Base{Type: t})
		}
	}
	for clause := range heritage.children() {
		for c := range clause.children() {
			if clause.kind == "extends_clause" && c.field != "value" || clause.kind != "extends_clause" && clause.kind != "implements_clause" {
				continue
			}
			if t := v.typ(c); t != nil {
				d.Bases = append(d.Bases, Base{Type: t, Implements: clause.kind == "implements_clause"})
			}
		}
	}
	body := n.child("body")
	members := func() {
		for c := range body.children() {
			switch c.kind {
			case "method_definition":
				v.member(c, false)
			case "abstract_method_signature", "method_signature":
				v.member(c, true)
			case "public_field_definition", "field_definition":
				nm, val := c.child("name"), c.child("value")
				if nm == nil {
					nm = c.child("property")
				}
				if nm == nil {
					break
				}
				if fn := v.functionIn(val); fn != nil {
					v.function(c, Definition{Kind: DefMethod, Name: v.text(nm), Static: c.find("static") != nil}, fn)
					break
				}
				v.declare(nm, v.typ(c.child("type")), v.expr(val))
				v.walk(val)
			default:
				v.walk(c)
			}
		}
	}
	if name == "" { // the functions of an anonymous class belong to what is around it
		for c := range body.children() {
			if fn := c.child("value"); c.kind == "method_definition" {
				v.anonymous(c)
			} else {
				v.walk(fn)
			}
		}
		return
	}
	v.within(v.define(n, d, "."), members)
}

func (v *jsCode) member(n *syn, declared bool) {
	nm := n.child("name")
	if nm == nil {
		return
	}
	d := Definition{Kind: DefMethod, Name: strings.Trim(v.text(nm), `"'`), Declared: declared, Static: n.find("static") != nil}
	if nm.is("computed_property_name") {
		v.walk(nm)
	}
	if d.Name == "constructor" && v.current() != nil && v.current().Kind == DefClass {
		d.Kind = DefConstructor
	}
	if n.find("get", "set") != nil && nm.kind != "get" && nm.kind != "set" {
		d.Accessor = true
	}
	v.function(n, d, n)
}

// interfaceType defines an interface or an alias of an object type.
func (v *jsCode) interfaceType(n *syn, kind DefinitionKind, body *syn) {
	nm := n.child("name")
	if nm == nil {
		return
	}
	d := Definition{Kind: kind, Name: v.text(nm)}
	for c := range n.find("extends_type_clause", "extends_clause").children() {
		if t := v.typ(c); t != nil {
			d.Bases = append(d.Bases, Base{Type: t})
		}
	}
	v.within(v.define(n, d, "."), func() {
		for c := range body.children() {
			switch c.kind {
			case "method_signature":
				v.member(c, true)
			case "property_signature":
				name, t := c.child("name"), c.child("type")
				if fn := t.at(0); fn.is("function_type") {
					d := Definition{Kind: DefMethod, Name: v.text(name), Declared: true, Type: v.typ(fn.child("return_type"))}
					d.MinArgs, d.MaxArgs = v.arity(fn.child("parameters"))
					v.define(c, d, ".")
				} else {
					v.declare(name, v.typ(t), nil)
				}
			}
		}
	})
}

func (v *jsCode) arguments(n *syn) int {
	args := 0
	for a := range n.child("arguments").children() {
		if a.kind == "spread_element" {
			return -1
		}
		if a.kind != "comment" {
			args++
		}
	}
	return args
}

func (v *jsCode) invocation(n *syn) {
	fn := n.child("function")
	for fn.is("parenthesized_expression", "non_null_expression", "instantiation_expression") {
		fn = fn.at(0)
	}
	args := v.arguments(n)
	if n.child("arguments").is("template_string") {
		args = -1
	}
	switch {
	case fn.is("identifier"):
		if v.text(fn) != "require" || !n.child("arguments").at(0).is("string") {
			v.call(fn, false, nil, args)
		}
	case fn.is("super"):
		v.facts.Calls = append(v.facts.Calls, Call{Name: "super", Receiver: &Expr{Kind: ExprSuper}, New: true, Args: args, Line: fn.line, Caller: v.caller()})
	case fn.is("member_expression"):
		if property := fn.child("property"); property != nil {
			object := fn.child("object")
			receiver := v.expr(object)
			// f.call(x), f.apply(x) and f.bind(x) are about f.
			if s := v.text(property); (s == "call" || s == "apply") && object.is("identifier") {
				v.call(object, false, nil, -1)
			} else if (s == "call" || s == "apply") && object.is("member_expression") {
				v.call(object.child("property"), true, v.expr(object.child("object")), -1)
				object = object.child("object")
			} else {
				v.call(property, true, receiver, args)
			}
			v.walk(object)
		}
	case fn.is("import"):
	default:
		v.walk(fn)
	}
	v.walk(n.child("arguments"))
}

func (v *jsCode) expr(n *syn) *Expr {
	if n == nil {
		return nil
	}
	switch n.kind {
	case "identifier", "shorthand_property_identifier":
		if s := v.text(n); s != "undefined" {
			return name(s)
		}
	case "this":
		return &Expr{Kind: ExprThis}
	case "super":
		return &Expr{Kind: ExprSuper}
	case "member_expression":
		return member(v.expr(n.child("object")), v.text(n.child("property")))
	case "subscript_expression":
		return over(ExprIndex, v.expr(n.child("object")), "")
	case "call_expression":
		return over(ExprCall, v.expr(n.child("function")), "")
	case "await_expression":
		return over(ExprAwait, v.expr(n.at(0)), "")
	case "new_expression":
		return value(v.typ(n.child("constructor")))
	case "parenthesized_expression", "non_null_expression", "satisfies_expression":
		return v.expr(n.at(0))
	case "as_expression", "type_assertion":
		at := 1
		if n.kind == "type_assertion" {
			at = 0
			if a := n.at(0); a.is("type_arguments") {
				return value(v.typ(a.at(0)))
			}
		}
		if t := v.typ(n.at(at)); t != nil {
			return value(t)
		}
		return v.expr(n.at(0)) // x as const
	case "binary_expression":
		if op := n.child("operator"); op.is("??", "||") {
			if left := v.expr(n.child("left")); left != nil {
				return left
			}
			return v.expr(n.child("right"))
		}
		return literal
	case "string", "template_string", "number", "regex", "array", "true", "false",
		"arrow_function", "function_expression", "jsx_element", "jsx_self_closing_element":
		return literal
	}
	return nil
}

func (v *jsCode) typ(n *syn) *Type {
	if n == nil {
		return nil
	}
	switch n.kind {
	case "type_annotation", "parenthesized_type", "readonly_type", "optional_type":
		return v.typ(n.at(0))
	case "identifier", "type_identifier", "predefined_type":
		if s := v.text(n); s != "any" && s != "unknown" && s != "const" {
			return &Type{Name: s}
		}
	case "nested_type_identifier", "member_expression", "nested_identifier":
		if s := withoutSpace(v.text(n)); !strings.ContainsAny(s, "()[]{}?!") {
			return &Type{Name: s}
		}
	case "generic_type":
		t := v.typ(n.child("name"))
		if t == nil {
			return nil
		}
		for a := range n.child("type_arguments").children() {
			t.Args = append(t.Args, v.typ(a))
		}
		switch t.Name {
		case "Array", "ReadonlyArray", "Set", "Iterable", "ReadonlySet":
			return &Type{Name: "[]", Args: t.Args}
		case "Record", "Map", "ReadonlyMap":
			return &Type{Name: "map", Args: t.Args}
		case "Readonly", "Partial", "Required", "NonNullable", "Omit", "Pick":
			if len(t.Args) > 0 {
				return t.Args[0]
			}
		}
		return t
	case "array_type":
		return &Type{Name: "[]", Args: []*Type{v.typ(n.at(0))}}
	case "union_type":
		var only *syn
		for i := range 2 {
			c := n.at(i)
			if s := v.text(c); s == "null" || s == "undefined" {
				continue
			}
			if only != nil {
				return nil
			}
			only = c
		}
		return v.typ(only)
	case "literal_type":
		return &Type{Name: "string"}
	}
	return nil
}
