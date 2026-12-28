package lang

import (
	"regexp"
	"strings"
)

// phpCode extracts definitions and calls from PHP. Local variables keep their $
// in Variable.Name and ExprName, as $f and f are different things; fields have
// none.
type phpCode struct {
	builder
	namespace string
	doc       string // the doc comment before the current node
}

func (php) code(root *syn, src []byte, facts *FileFacts) {
	v := phpCode{builder: newBuilder(root, src, facts)}
	v.walk(root)
}

// GlobalPrefix marks the ExprName of `global $x`: the variable of the file.
const GlobalPrefix = "global:"

func (v *phpCode) children(n *syn) {
	for c := range n.children() {
		if c.kind == "comment" {
			v.comment(c)
			continue
		}
		v.walk(c)
		if c.kind != "attribute_list" {
			v.doc = ""
		}
	}
}

var (
	phpDocVar    = regexp.MustCompile(`@var\s+(\S+)(?:\s+(\$\w+))?`)
	phpDocParam  = regexp.MustCompile(`@param\s+(\S+)\s+(\$\w+)`)
	phpDocReturn = regexp.MustCompile(`@return\s+(\S+)`)
)

func (v *phpCode) comment(n *syn) {
	v.doc = v.text(n)
	if m := phpDocVar.FindStringSubmatch(v.doc); m != nil && m[2] != "" { // of a local variable
		if t := phpDocType(m[1]); t != nil {
			v.facts.Variables = append(v.facts.Variables, Variable{
				Name: m[2], Scope: v.def, Line: v.lastLine(n) + 1, EndLine: v.end, Type: t,
			})
		}
	}
}

// phpDocType reads the type in a doc comment if it is a single class.
func phpDocType(s string) *Type {
	s = strings.TrimPrefix(s, "?")
	var found *Type
	for part := range strings.SplitSeq(s, "|") {
		if strings.EqualFold(part, "null") {
			continue
		}
		if found != nil {
			return nil
		}
		element, list := strings.CutSuffix(part, "[]")
		if strings.ContainsAny(element, "<>{}()[]$&:,") || element == "" {
			return nil
		}
		found = &Type{Name: element}
		if list {
			found = &Type{Name: "[]", Args: []*Type{found}}
		}
	}
	if found != nil && phpNoType[strings.ToLower(found.Name)] {
		return nil
	}
	return found
}

var phpNoType = map[string]bool{"mixed": true, "object": true, "callable": true, "void": true, "never": true}

func (v *phpCode) walk(n *syn) {
	if n == nil {
		return
	}
	doc := v.doc
	switch n.kind {
	case "namespace_use_declaration", "string_content", "text":
	case "namespace_definition":
		outer := v.namespace
		v.namespace = v.text(n.child("name"))
		if body := n.child("body"); body != nil {
			v.children(body)
			v.namespace = outer
		}
	case "ERROR":
		// The grammar rejects old PHP inside of a class by giving up on the
		// class, whose keyword, name and members are then loose children of the
		// error.
		for c := n.first; c != nil; c = c.next {
			if kind := phpTypeKinds[c.kind+"_declaration"]; kind != "" && c.next.is("name") {
				d := Definition{Kind: kind, Name: v.text(c.next), QualifiedName: v.text(c.next), Namespace: v.namespace}
				at := *c
				at.end = n.end
				v.within(v.define(&at, d, "."), func() {
					for m := c.next.next; m != nil; m = m.next {
						if m.named {
							v.walk(m)
						}
					}
				})
				return
			}
		}
		v.children(n)
	case "class_declaration", "interface_declaration", "trait_declaration", "enum_declaration":
		if nm := n.child("name"); nm != nil {
			d := Definition{Kind: phpTypeKinds[n.kind], Name: v.text(nm), QualifiedName: v.text(nm), Namespace: v.namespace}
			d.Bases = v.bases(n)
			v.within(v.define(n, d, "."), func() { v.children(n.child("body")) })
		}
	case "anonymous_class":
		// Its methods belong to the function around it.
		v.children(n)
	case "function_definition":
		if nm := n.child("name"); nm != nil {
			v.function(n, Definition{Kind: DefFunction, Name: v.text(nm), QualifiedName: v.text(nm), Namespace: v.namespace}, doc)
		}
	case "method_declaration":
		nm := n.child("name")
		outer := v.current()
		if nm == nil {
			return
		}
		if outer == nil || outer.Kind.IsFunction() || n.parent.parent.is("anonymous_class") {
			v.anonymous(n)
			return
		}
		d := Definition{Kind: DefMethod, Name: v.text(nm), Namespace: v.namespace, Static: n.find("static_modifier") != nil,
			Declared: n.child("body") == nil}
		if strings.EqualFold(d.Name, "__construct") || outer.Namespace == "" && strings.EqualFold(d.Name, outer.Name) {
			d.Kind = DefConstructor
		}
		v.function(n, d, doc)
	case "anonymous_function", "anonymous_function_creation_expression", "arrow_function":
		v.anonymous(n)
	case "property_declaration":
		t := v.typ(n.child("type"))
		if m := phpDocVar.FindStringSubmatch(doc); t == nil && m != nil {
			t = phpDocType(m[1])
		}
		for c := range n.children() {
			if c.kind == "property_element" {
				v.declareField(c.child("name"), t, v.expr(c.child("default_value")))
			}
		}
	case "assignment_expression", "reference_assignment_expression":
		left, right := n.child("left"), n.child("right")
		switch {
		case left.is("variable_name"):
			v.declare(left, nil, v.expr(right))
		case left.is("member_access_expression") && v.text(left.child("object")) == "$this" && left.child("name").is("name"):
			v.declareField(left.child("name"), nil, v.expr(right))
		case left.is("scoped_property_access_expression") && left.child("scope").is("relative_scope"):
			v.declareField(left.child("name"), nil, v.expr(right))
		case left.is("list_literal", "array_creation_expression"):
			v.names(left)
		}
		v.children(n)
	case "foreach_statement":
		v.block(n, func() {
			target := n.at(1)
			if target.is("pair") {
				v.declare(target.at(0), nil, nil)
				target = target.at(1)
			}
			if target.is("variable_name") {
				v.declare(target, nil, over(ExprIndex, v.expr(n.at(0)), ""))
			}
			v.children(n)
		})
	case "catch_clause":
		v.block(n, func() {
			var t *Type
			if list := n.child("type"); list.at(1) == nil {
				t = v.typ(list.at(0))
			}
			v.declare(n.child("name"), t, nil)
			v.children(n.child("body"))
		})
	case "global_declaration":
		for c := range n.children() {
			if c.kind == "variable_name" {
				v.declare(c, nil, name(GlobalPrefix+v.text(c)))
			}
		}
	case "function_call_expression":
		fn := n.child("function")
		switch {
		case fn.is("name", "qualified_name", "relative_name"):
			v.call(fn, false, nil, v.arguments(n))
		case !fn.is("variable_name"):
			v.walk(fn)
		}
		v.children(n.child("arguments"))
	case "member_call_expression", "nullsafe_member_call_expression":
		if nm := n.child("name"); nm.is("name") {
			v.call(nm, true, v.expr(n.child("object")), v.arguments(n))
		} else {
			v.walk(nm)
		}
		v.walk(n.child("object"))
		v.children(n.child("arguments"))
	case "scoped_call_expression":
		if nm := n.child("name"); nm.is("name") {
			v.call(nm, true, v.scope(n.child("scope")), v.arguments(n))
		}
		v.walk(n.child("scope"))
		v.children(n.child("arguments"))
	case "object_creation_expression":
		args := n.find("arguments")
		if t := v.typ(n.at(0)); t != nil {
			v.create(n.at(0), t, v.count(args))
		}
		if class := n.find("anonymous_class", "declaration_list"); class != nil {
			v.walk(class)
		}
		v.children(args)
	default:
		v.children(n)
	}
}

func (v *phpCode) declareField(nm *syn, t *Type, init *Expr) {
	class := v.enclosing(false)
	if nm == nil || class < 0 {
		return
	}
	v.facts.Variables = append(v.facts.Variables, Variable{
		Name: strings.TrimPrefix(v.text(nm), "$"), Scope: class, Line: nm.line, EndLine: v.end, Type: t, Init: init,
	})
}

func (v *phpCode) bases(n *syn) []Base {
	var bases []Base
	for _, c := range []struct {
		clause     *syn
		implements bool
	}{{n.find("base_clause"), false}, {n.find("class_interface_clause"), true}} {
		for b := range c.clause.children() {
			if t := v.typ(b); t != nil {
				bases = append(bases, Base{t, c.implements})
			}
		}
	}
	for c := range n.child("body").children() { // traits
		if c.kind == "use_declaration" {
			for b := range c.children() {
				if t := v.typ(b); t != nil {
					bases = append(bases, Base{Type: t})
				}
			}
		}
	}
	return bases
}

func (v *phpCode) function(n *syn, d Definition, doc string) {
	params := n.child("parameters")
	for p := range params.children() {
		switch p.kind {
		case "variadic_parameter":
			d.MaxArgs = -1
		case "simple_parameter", "property_promotion_parameter":
			if d.MaxArgs++; p.child("default_value") == nil {
				d.MinArgs = d.MaxArgs
			}
		}
	}
	if d.MaxArgs >= 0 {
		// Superfluous arguments are allowed, and old code passes them.
		d.MaxArgs = -1
	}
	d.Type = v.typ(n.child("return_type"))
	if m := phpDocReturn.FindStringSubmatch(doc); d.Type == nil && m != nil {
		d.Type = phpDocType(m[1])
	}
	v.within(v.define(n, d, "."), func() {
		v.parameters(params, doc)
		v.children(n.child("body"))
	})
}

func (v *phpCode) parameters(params *syn, doc string) {
	documented := map[string]*Type{}
	for _, m := range phpDocParam.FindAllStringSubmatch(doc, -1) {
		documented[m[2]] = phpDocType(m[1])
	}
	for p := range params.children() {
		nm := p.child("name")
		if nm == nil {
			continue
		}
		t := v.typ(p.child("type"))
		if t == nil {
			t = documented[v.text(nm)]
		}
		if p.kind == "property_promotion_parameter" {
			v.declareField(nm, t, nil)
		}
		if p.kind == "variadic_parameter" && t != nil {
			t = &Type{Name: "[]", Args: []*Type{t}}
		}
		v.declare(nm, t, nil)
	}
}

func (v *phpCode) anonymous(n *syn) {
	v.block(n, func() {
		v.parameters(n.child("parameters"), "")
		if body := n.child("body"); body.is("compound_statement") {
			v.children(body)
		} else {
			v.walk(body)
		}
	})
}

func (v *phpCode) names(n *syn) {
	for c := range n.children() {
		if c.kind == "variable_name" {
			v.declare(c, nil, nil)
		} else {
			v.names(c)
		}
	}
}

func (v *phpCode) arguments(n *syn) int { return v.count(n.child("arguments")) }

func (v *phpCode) count(args *syn) int {
	count := 0
	for a := range args.children() {
		if a.at(0).is("variadic_unpacking") {
			return -1
		}
		if a.kind == "argument" {
			count++
		}
	}
	return count
}

// scope reads what is before ::.
func (v *phpCode) scope(n *syn) *Expr {
	switch {
	case n.is("relative_scope"):
		if strings.EqualFold(v.text(n), "parent") {
			return &Expr{Kind: ExprSuper}
		}
		return &Expr{Kind: ExprThis}
	case n.is("name", "qualified_name", "relative_name"):
		return &Expr{Kind: ExprType, Type: v.typ(n)}
	}
	return v.expr(n)
}

func (v *phpCode) expr(n *syn) *Expr {
	if n == nil {
		return nil
	}
	switch n.kind {
	case "variable_name":
		if s := v.text(n); s != "$this" {
			return name(s)
		}
		return &Expr{Kind: ExprThis}
	case "member_access_expression", "nullsafe_member_access_expression":
		if nm := n.child("name"); nm.is("name") {
			return member(v.expr(n.child("object")), v.text(nm))
		}
	case "scoped_property_access_expression":
		if nm := n.child("name"); nm.is("variable_name") {
			return member(v.scope(n.child("scope")), strings.TrimPrefix(v.text(nm), "$"))
		}
	case "function_call_expression":
		if fn := n.child("function"); fn.is("name", "qualified_name", "relative_name") {
			return over(ExprCall, name(v.text(fn)), "")
		}
	case "member_call_expression", "nullsafe_member_call_expression":
		if nm := n.child("name"); nm.is("name") {
			return over(ExprCall, member(v.expr(n.child("object")), v.text(nm)), "")
		}
	case "scoped_call_expression":
		if nm := n.child("name"); nm.is("name") {
			return over(ExprCall, member(v.scope(n.child("scope")), v.text(nm)), "")
		}
	case "object_creation_expression":
		return value(v.typ(n.at(0)))
	case "subscript_expression":
		return over(ExprIndex, v.expr(n.at(0)), "")
	case "parenthesized_expression", "clone_expression":
		return v.expr(n.at(0))
	case "assignment_expression":
		return v.expr(n.child("right"))
	case "binary_expression":
		if op := n.child("operator"); op.is("??") {
			if left := v.expr(n.child("left")); left != nil {
				return left
			}
			return v.expr(n.child("right"))
		}
		return literal
	case "string", "encapsed_string", "integer", "float", "boolean", "array_creation_expression", "heredoc":
		return literal
	}
	return nil
}

func (v *phpCode) typ(n *syn) *Type {
	if n == nil {
		return nil
	}
	switch n.kind {
	case "named_type", "optional_type":
		return v.typ(n.at(0))
	case "name", "qualified_name", "relative_name", "relative_scope", "primitive_type":
		s := v.text(n)
		if rest, ok := cutPrefixFold(s, `namespace\`); ok {
			s = strings.TrimSuffix(`\`+v.namespace, `\`) + `\` + rest
		}
		if phpNoType[strings.ToLower(s)] {
			return nil
		}
		return &Type{Name: s}
	case "union_type":
		if left, right := n.at(0), n.at(1); n.at(2) == nil && v.text(right) == "null" {
			return v.typ(left)
		}
	}
	return nil
}
