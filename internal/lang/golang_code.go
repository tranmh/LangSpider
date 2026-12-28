package lang

import "strings"

// goCode extracts definitions and calls from Go.
type goCode struct{ builder }

func (golang) code(root *syn, src []byte, facts *FileFacts) {
	v := goCode{newBuilder(root, src, facts)}
	v.walk(root)
}

func (v *goCode) children(n *syn) {
	for c := range n.children() {
		v.walk(c)
	}
}

func (v *goCode) walk(n *syn) {
	if n == nil {
		return
	}
	switch n.kind {
	case "comment", "import_declaration", "package_clause":
	case "function_declaration":
		if nm := n.child("name"); nm != nil {
			v.function(n, Definition{Kind: DefFunction, Name: v.text(nm)}, n)
		}
	case "method_declaration":
		v.method(n)
	case "type_spec", "type_alias":
		v.typeSpec(n)
	case "func_literal":
		v.block(n, func() {
			v.parameters(n)
			v.children(n.child("body"))
		})
	case "block", "for_statement", "if_statement", "expression_case", "default_case", "communication_case",
		"expression_switch_statement", "select_statement":
		v.block(n, func() { v.children(n) })
	case "type_switch_statement":
		v.typeSwitch(n)
	case "var_spec":
		v.varSpec(n)
	case "short_var_declaration":
		v.assign(n.child("left"), n.child("right"))
		v.children(n.child("right"))
	case "range_clause":
		if left := n.child("left"); left != nil {
			element := over(ExprIndex, v.expr(n.child("right")), "")
			first, second := left.at(0), left.at(1)
			if second != nil {
				v.declare(first, nil, nil)
				v.declare(second, nil, element)
			} else { // the index, or what comes out of a channel
				v.declare(first, nil, nil)
			}
		}
		v.walk(n.child("right"))
	case "call_expression", "type_conversion_expression":
		v.invocation(n)
	default:
		v.children(n)
	}
}

// function defines a function whose parameters and body are in fn.
func (v *goCode) function(n *syn, d Definition, fn *syn) {
	params := fn.child("parameters")
	d.MinArgs, d.MaxArgs = v.arity(params)
	d.Type = v.results(fn.child("result"))
	d.Declared = fn.child("body") == nil
	d.Signature = v.signature(fn)
	v.within(v.define(n, d, "."), func() {
		if receiver := n.child("receiver"); receiver != nil {
			if p := receiver.at(0); p != nil && p.child("name") != nil {
				v.declare(p.child("name"), v.typ(p.child("type")), nil)
				v.facts.Variables[len(v.facts.Variables)-1].Receiver = true
			}
		}
		v.parameters(fn)
		v.children(fn.child("body"))
	})
}

func (v *goCode) method(n *syn) {
	nm := n.child("name")
	if nm == nil {
		return
	}
	d := Definition{Kind: DefMethod, Name: v.text(nm), QualifiedName: v.text(nm)}
	if p := n.child("receiver").at(0); p != nil {
		if t := v.typ(p.child("type")); t != nil {
			d.Owner = t.Name
			d.QualifiedName = t.Name + "." + d.Name
		}
	}
	v.function(n, d, n)
}

func (v *goCode) typeSpec(n *syn) {
	nm, t := n.child("name"), n.child("type")
	if nm == nil || t == nil {
		return
	}
	d := Definition{Kind: DefNamed, Name: v.text(nm)}
	switch {
	case n.kind == "type_alias":
		d.Kind, d.Type = DefAlias, v.typ(t)
	case t.kind == "struct_type":
		d.Kind = DefStruct
		for f := range t.find("field_declaration_list").children() {
			if f.kind == "field_declaration" && f.child("name") == nil {
				if embedded := v.typ(f.child("type")); embedded != nil {
					d.Bases = append(d.Bases, Base{Type: embedded})
				}
			}
		}
	case t.kind == "interface_type":
		d.Kind = DefInterface
		for e := range t.children() {
			if e.kind == "type_elem" && e.at(1) == nil {
				if embedded := v.typ(e.at(0)); embedded != nil {
					d.Bases = append(d.Bases, Base{Type: embedded})
				}
			}
		}
	default:
		d.Type = v.typ(t)
	}
	v.within(v.define(n, d, "."), func() {
		switch t.kind {
		case "struct_type":
			for f := range t.find("field_declaration_list").children() {
				ft := v.typ(f.child("type"))
				named := false
				for c := range f.children() {
					if c.field == "name" {
						named = true
						v.declare(c, ft, nil)
					}
				}
				if !named && ft != nil {
					last := f.child("type")
					for last.kind != "type_identifier" { // *pkg.T[A]: the field is T
						switch last.kind {
						case "qualified_type":
							last = last.child("name")
						case "generic_type":
							last = last.child("type")
						default:
							last = last.at(0)
						}
						if last == nil {
							break
						}
					}
					v.declare(last, ft, nil)
				}
			}
		case "interface_type":
			for e := range t.children() {
				if nm := e.child("name"); e.kind == "method_elem" && nm != nil {
					v.function(e, Definition{Kind: DefMethod, Name: v.text(nm)}, e)
				}
			}
		}
	})
}

func (v *goCode) varSpec(n *syn) {
	t := v.typ(n.child("type"))
	values := n.child("value")
	i := 0
	for c := n.first; c != nil; c = c.next {
		if c.field != "name" || !c.named {
			continue
		}
		init := values.at(i)
		if v.def < 0 && init.is("func_literal") {
			v.function(c, Definition{Kind: DefFunction, Name: v.text(c)}, init)
			// The definition is as long as the function.
			v.facts.Definitions[v.indexAt(c)].EndLine = v.lastLine(init)
		} else {
			if t == nil {
				v.declare(c, nil, v.valueOf(values, i))
			} else {
				v.declare(c, t, nil)
			}
			if init != nil {
				v.walk(init)
			}
		}
		i++
	}
}

// indexAt returns the index of the definition that starts at n.
func (v *goCode) indexAt(n *syn) int {
	for i := len(v.facts.Definitions) - 1; ; i-- {
		if d := &v.facts.Definitions[i]; d.StartLine == n.line && d.Name == v.text(n) {
			return i
		}
	}
}

// valueOf returns the i-th of the values, which may all come from one call.
func (v *goCode) valueOf(values *syn, i int) *Expr {
	if values.at(1) == nil {
		e := v.expr(values.at(0))
		if i > 0 && (e == nil || e.Kind != ExprCall) {
			return nil // the ok in v, ok := m[k]
		}
		if i > 0 {
			e.N = i
		}
		return e
	}
	return v.expr(values.at(i))
}

func (v *goCode) assign(left, right *syn) {
	i := 0
	for c := range left.children() {
		if c.kind == "identifier" {
			v.declare(c, nil, v.valueOf(right, i))
		}
		i++
	}
}

func (v *goCode) typeSwitch(n *syn) {
	v.block(n, func() {
		alias := n.child("alias").at(0)
		for c := range n.children() {
			if c.kind != "type_case" {
				if c.field != "alias" {
					v.walk(c)
				}
				continue
			}
			v.block(c, func() {
				if alias != nil {
					var t *Type
					types := 0
					for ct := range c.children() {
						if ct.field == "type" {
							types++
							t = v.typ(ct)
						}
					}
					if types != 1 {
						t = nil
					}
					at := *alias
					at.line = c.line
					v.declare(&at, t, nil)
				}
				for s := range c.children() {
					if s.field != "type" {
						v.walk(s)
					}
				}
			})
		}
	})
}

func (v *goCode) parameters(fn *syn) {
	for _, field := range []string{"parameters", "result"} {
		list := fn.child(field)
		if !list.is("parameter_list") {
			continue
		}
		for p := range list.children() {
			t := v.typ(p.child("type"))
			if p.kind == "variadic_parameter_declaration" && t != nil {
				t = &Type{Name: "[]", Args: []*Type{t}}
			}
			for c := range p.children() {
				if c.field == "name" {
					v.declare(c, t, nil)
				}
			}
		}
	}
}

func (v *goCode) arity(params *syn) (int, int) {
	n, variadic := 0, false
	for p := range params.children() {
		if p.kind == "variadic_parameter_declaration" {
			variadic = true
			continue
		}
		names := 0
		for c := range p.children() {
			if c.field == "name" {
				names++
			}
		}
		n += max(1, names)
	}
	if variadic {
		return n, -1
	}
	return n, n
}

func (v *goCode) results(n *syn) *Type {
	if !n.is("parameter_list") {
		return v.typ(n)
	}
	t := &Type{Name: "()"}
	for p := range n.children() {
		names := 0
		for c := range p.children() {
			if c.field == "name" {
				names++
			}
		}
		for range max(1, names) {
			t.Args = append(t.Args, v.typ(p.child("type")))
		}
	}
	if len(t.Args) == 1 {
		return t.Args[0]
	}
	return t
}

// signature renders types without package names, as the same type is called
// T inside of its package and p.T elsewhere.
func (v *goCode) signature(fn *syn) string {
	var b strings.Builder
	for _, field := range []string{"parameters", "result"} {
		list := fn.child(field)
		b.WriteByte('(')
		if list != nil && list.kind != "parameter_list" {
			b.WriteString(v.typeText(list) + ",")
		} else {
			for p := range list.children() {
				names := 0
				for c := range p.children() {
					if c.field == "name" {
						names++
					}
				}
				for range max(1, names) {
					if p.kind == "variadic_parameter_declaration" {
						b.WriteString("...")
					}
					b.WriteString(v.typeText(p.child("type")) + ",")
				}
			}
		}
		b.WriteByte(')')
	}
	return b.String()
}

func (v *goCode) typeText(n *syn) string {
	if n == nil {
		return ""
	}
	switch n.kind {
	case "qualified_type":
		return v.text(n.child("name"))
	case "function_type":
		return "func" + v.signature(n)
	}
	if n.first == nil {
		if s := v.text(n); s != "interface{}" {
			return s
		}
		return "any"
	}
	if n.kind == "interface_type" && n.at(0) == nil {
		return "any"
	}
	s := ""
	for c := n.first; c != nil; c = c.next {
		s += v.typeText(c)
	}
	return s
}

// invocation handles calls and what looks like one: conversions, which the
// resolver tells apart by knowing that the name is a type.
func (v *goCode) invocation(n *syn) {
	args, spread := 0, false
	for a := range n.child("arguments").children() {
		args++
		spread = spread || a.kind == "variadic_argument"
		if a.kind == "call_expression" && n.child("arguments").at(1) == nil {
			spread = true // f(g()) passes all results of g
		}
	}
	if n.kind == "type_conversion_expression" {
		args = 1
	}
	if spread {
		args = -1
	}
	fn := n.child("function")
	if fn == nil {
		fn = n.child("type") // f[int](x)
	}
	for fn.is("generic_type", "index_expression", "parenthesized_expression", "type_instantiation_expression") {
		inner := fn.child("type")
		if inner == nil {
			inner = fn.child("operand")
		}
		if inner == nil {
			inner = fn.at(0)
		}
		if fn.kind == "index_expression" && !inner.is("identifier", "selector_expression") {
			break
		}
		fn = inner
	}
	switch {
	case fn.is("identifier", "type_identifier"):
		v.call(fn, false, nil, args)
	case fn.is("selector_expression"):
		if field := fn.child("field"); field != nil {
			v.call(field, true, v.expr(fn.child("operand")), args)
			v.walk(fn.child("operand"))
		}
	case fn.is("qualified_type"):
		if nm, pkg := fn.child("name"), fn.child("package"); nm != nil && pkg != nil {
			v.call(nm, true, name(v.text(pkg)), args)
		}
	default:
		v.walk(fn)
	}
	for c := range n.children() {
		if c.field != "function" && c.field != "type" {
			v.walk(c)
		}
	}
}

func (v *goCode) expr(n *syn) *Expr {
	if n == nil {
		return nil
	}
	switch n.kind {
	case "identifier", "type_identifier":
		return name(v.text(n))
	case "selector_expression":
		return member(v.expr(n.child("operand")), v.text(n.child("field")))
	case "call_expression":
		fn := n.child("function")
		if fn.is("identifier") {
			switch v.text(fn) {
			case "new", "make":
				return value(v.typ(n.child("arguments").at(0)))
			}
		}
		if fn.is("parenthesized_expression") { // (*T)(x)
			return nil
		}
		return over(ExprCall, v.expr(fn), "")
	case "index_expression":
		return over(ExprIndex, v.expr(n.child("operand")), "")
	case "slice_expression":
		return v.expr(n.child("operand"))
	case "parenthesized_expression":
		return v.expr(n.at(0))
	case "unary_expression":
		if op := n.child("operator"); op != nil && (op.kind == "&" || op.kind == "*") {
			return v.expr(n.child("operand"))
		} else if op != nil && op.kind == "<-" {
			return over(ExprIndex, v.expr(n.child("operand")), "")
		}
	case "composite_literal", "type_assertion_expression", "type_conversion_expression":
		return value(v.typ(n.child("type")))
	case "interpreted_string_literal", "raw_string_literal", "int_literal", "float_literal", "func_literal", "rune_literal":
		return literal
	}
	return nil
}

func (v *goCode) typ(n *syn) *Type {
	if n == nil {
		return nil
	}
	switch n.kind {
	case "type_identifier", "identifier":
		return &Type{Name: v.text(n)}
	case "qualified_type":
		return &Type{Name: v.text(n.child("package")) + "." + v.text(n.child("name"))}
	case "pointer_type", "parenthesized_type", "type_elem", "type_constraint", "unary_expression":
		return v.typ(n.at(0))
	case "generic_type":
		t := v.typ(n.child("type"))
		if t != nil {
			for a := range n.child("type_arguments").children() {
				t.Args = append(t.Args, v.typ(a))
			}
		}
		return t
	case "slice_type", "array_type", "implicit_length_array_type":
		return &Type{Name: "[]", Args: []*Type{v.typ(n.child("element"))}}
	case "channel_type":
		return &Type{Name: "[]", Args: []*Type{v.typ(n.child("value"))}}
	case "map_type":
		return &Type{Name: "map", Args: []*Type{v.typ(n.child("key")), v.typ(n.child("value"))}}
	}
	return nil
}
