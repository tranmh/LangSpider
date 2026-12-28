package lang

import "strings"

// pythonCode extracts definitions and calls from Python.
type pythonCode struct{ builder }

func (python) code(root *syn, src []byte, facts *FileFacts) {
	v := pythonCode{newBuilder(root, src, facts)}
	v.walk(root)
}

func (v *pythonCode) children(n *syn) {
	for c := range n.children() {
		v.walk(c)
	}
}

func (v *pythonCode) walk(n *syn) {
	if n == nil {
		return
	}
	switch n.kind {
	case "comment", "import_statement", "import_from_statement", "future_import_statement", "string_content":
	case "class_definition":
		v.class(n)
	case "function_definition":
		v.function(n)
	case "lambda":
		v.block(n, func() {
			v.parameters(n.child("parameters"), false)
			v.walk(n.child("body"))
		})
	case "assignment", "named_expression":
		v.assignment(n)
	case "for_statement", "for_in_clause":
		v.targets(n.child("left"), over(ExprIndex, v.expr(n.child("right")), ""))
		v.children(n)
	case "as_pattern":
		// with a() as x, except E as x
		init := v.expr(n.at(0))
		if n.parent.is("except_clause") {
			init = nil
			if t := v.typ(n.at(0)); t != nil {
				init = value(t)
			}
		}
		v.targets(n.child("alias").at(0), init)
		v.children(n)
	case "return_statement":
		v.result(v.expr(n.at(0)))
		v.children(n)
	case "call":
		v.invocation(n)
	default:
		v.children(n)
	}
}

func (v *pythonCode) class(n *syn) {
	nm := n.child("name")
	if nm == nil {
		return
	}
	d := Definition{Kind: DefClass, Name: v.text(nm)}
	for b := range n.child("superclasses").children() {
		if b.kind != "keyword_argument" && b.kind != "comment" {
			if t := v.typ(b); t != nil {
				d.Bases = append(d.Bases, Base{Type: t})
			}
		}
	}
	v.children(n.child("superclasses"))
	v.within(v.define(n, d, "."), func() { v.children(n.child("body")) })
}

func (v *pythonCode) function(n *syn) {
	nm := n.child("name")
	if nm == nil {
		return
	}
	d := Definition{Kind: DefFunction, Name: v.text(nm), Type: v.typ(n.child("return_type"))}
	receiver := false
	if outer := v.current(); outer != nil && !outer.Kind.IsFunction() {
		d.Kind = DefMethod
		if d.Name == "__init__" {
			d.Kind = DefConstructor
		}
		receiver = true
		if n.parent.is("decorated_definition") {
			for c := range n.parent.children() {
				if c.kind == "decorator" && v.text(c.at(0)) == "staticmethod" {
					receiver, d.Static = false, true
				}
			}
		}
	}
	params := n.child("parameters")
	for p := range params.children() {
		switch p.kind {
		case "identifier", "typed_parameter":
			if inner := p.at(0); p.kind == "typed_parameter" && inner.is("list_splat_pattern", "dictionary_splat_pattern") {
				d.MaxArgs = -1
				continue
			}
			d.MinArgs++
			if d.MaxArgs >= 0 {
				d.MaxArgs++
			}
		case "default_parameter", "typed_default_parameter":
			if d.MaxArgs >= 0 {
				d.MaxArgs++
			}
		case "list_splat_pattern", "dictionary_splat_pattern":
			d.MaxArgs = -1
		}
	}
	if receiver {
		d.MinArgs = max(0, d.MinArgs-1)
		if d.MaxArgs > 0 {
			d.MaxArgs--
		}
	}
	// Defaults, annotations and decorators run where the function is defined.
	for p := range params.children() {
		v.walk(p.child("value"))
	}
	v.within(v.define(n, d, "."), func() {
		v.parameters(params, receiver)
		v.children(n.child("body"))
	})
}

func (v *pythonCode) parameters(params *syn, receiver bool) {
	for p := range params.children() {
		target := p
		if p.kind != "identifier" {
			if target = p.child("name"); target == nil {
				target = p.at(0)
			}
		}
		t := v.typ(p.child("type"))
		if target.is("list_splat_pattern", "dictionary_splat_pattern") || p.is("list_splat_pattern", "dictionary_splat_pattern") {
			if !target.is("identifier") {
				target = target.at(0)
			}
			if t != nil && p.at(0).is("list_splat_pattern") {
				t = &Type{Name: "[]", Args: []*Type{t}}
			} else {
				t = nil
			}
		}
		if !target.is("identifier") {
			continue
		}
		if v.declare(target, t, nil); receiver {
			v.facts.Variables[len(v.facts.Variables)-1].Receiver = true
			receiver = false
		}
	}
}

func (v *pythonCode) assignment(n *syn) {
	left, right := n.child("left"), n.child("right")
	if n.kind == "named_expression" {
		left, right = n.child("name"), n.child("value")
	}
	if t := v.typ(n.child("type")); t != nil {
		v.target(left, t, nil)
	} else if left != nil {
		v.targets(left, v.expr(right))
	}
	v.children(n)
}

// targets declares what an assignment to a pattern binds.
func (v *pythonCode) targets(n *syn, init *Expr) {
	switch {
	case n == nil:
	case n.is("pattern_list", "tuple_pattern", "list_pattern", "tuple", "list_splat_pattern", "as_pattern_target"):
		for c := range n.children() {
			v.targets(c, nil)
		}
	default:
		v.target(n, nil, init)
	}
}

func (v *pythonCode) target(n *syn, t *Type, init *Expr) {
	if n.is("identifier") {
		v.declare(n, t, init)
		return
	}
	// self.x = ... declares a field of the class.
	if object := n.child("object"); n.is("attribute") && object.is("identifier") {
		class := v.enclosing(false)
		for _, variable := range v.facts.Variables {
			if variable.Scope == v.def && variable.Receiver && class >= 0 && variable.Name == v.text(object) {
				v.declareIn(class, n.child("attribute"), t, init)
				return
			}
		}
	}
}

func (v *pythonCode) invocation(n *syn) {
	args := 0
	for a := range n.child("arguments").children() {
		if a.is("list_splat", "dictionary_splat", "generator_expression") {
			args = -1
			break
		}
		if a.kind != "comment" {
			args++
		}
	}
	fn := n.child("function")
	switch {
	case fn.is("identifier"):
		if v.text(fn) != "super" {
			v.call(fn, false, nil, args)
		}
	case fn.is("attribute"):
		if nm := fn.child("attribute"); nm != nil {
			v.call(nm, true, v.expr(fn.child("object")), args)
			v.walk(fn.child("object"))
		}
	default:
		v.walk(fn)
	}
	if n.child("arguments") != nil && n.child("arguments").kind == "argument_list" {
		for a := range n.child("arguments").children() {
			if a.kind == "keyword_argument" {
				a = a.child("value")
			}
			v.walk(a)
		}
	} else {
		v.walk(n.child("arguments"))
	}
}

func (v *pythonCode) expr(n *syn) *Expr {
	if n == nil {
		return nil
	}
	switch n.kind {
	case "identifier":
		return name(v.text(n))
	case "attribute":
		return member(v.expr(n.child("object")), v.text(n.child("attribute")))
	case "call":
		fn := n.child("function")
		if fn.is("identifier") {
			switch v.text(fn) {
			case "super":
				return &Expr{Kind: ExprSuper}
			case "cast":
				return value(v.typ(n.child("arguments").at(0)))
			}
		}
		return over(ExprCall, v.expr(fn), "")
	case "subscript":
		return over(ExprIndex, v.expr(n.child("value")), "")
	case "await":
		return over(ExprAwait, v.expr(n.at(0)), "")
	case "parenthesized_expression":
		return v.expr(n.at(0))
	case "boolean_operator": // x or T()
		if left := v.expr(n.child("left")); left != nil && left.Kind == ExprCall {
			return left
		}
		return v.expr(n.child("right"))
	case "conditional_expression":
		return v.expr(n.at(0))
	case "string", "concatenated_string", "integer", "float", "list", "dictionary", "set", "tuple", "true", "false",
		"list_comprehension", "dictionary_comprehension", "set_comprehension", "generator_expression", "lambda", "binary_operator":
		return literal
	}
	return nil
}

func (v *pythonCode) typ(n *syn) *Type {
	if n == nil {
		return nil
	}
	switch n.kind {
	case "type":
		return v.typ(n.at(0))
	case "identifier", "attribute":
		if s := withoutSpace(v.text(n)); !strings.ContainsAny(s, "()[]") {
			return &Type{Name: s}
		}
	case "string": // a forward reference
		s := strings.Trim(v.text(n), `"'`)
		s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "| None"))
		if inner, ok := strings.CutPrefix(s, "Optional["); ok {
			s = strings.TrimSuffix(inner, "]")
		}
		if s != "" && !strings.ContainsAny(s, " |[](),") {
			return &Type{Name: s}
		}
	case "generic_type":
		return v.generic(v.typ(n.at(0)), n.at(1))
	case "subscript":
		t := v.typ(n.child("value"))
		if t == nil {
			return nil
		}
		for c := range n.children() {
			if c.field == "subscript" {
				t.Args = append(t.Args, v.typ(c))
			}
		}
		return unwrapPython(t)
	case "binary_operator", "union_type":
		left, right := n.child("left"), n.child("right")
		if left == nil {
			left, right = n.at(0), n.at(1)
		}
		if n.is("binary_operator") && n.child("operator").is("|") || n.is("union_type") {
			if v.text(right) == "None" {
				return v.typ(left)
			}
			if v.text(left) == "None" {
				return v.typ(right)
			}
		}
	}
	return nil
}

func (v *pythonCode) generic(t *Type, params *syn) *Type {
	if t == nil {
		return nil
	}
	for c := range params.children() {
		t.Args = append(t.Args, v.typ(c))
	}
	return unwrapPython(t)
}

// unwrapPython reduces a type to the part that has the methods, and containers
// to the common forms.
func unwrapPython(t *Type) *Type {
	short := t.Name[strings.LastIndexByte(t.Name, '.')+1:]
	switch short {
	case "Optional", "Annotated", "Final", "ClassVar", "Type", "type":
		if short != "Type" && short != "type" && len(t.Args) > 0 {
			return t.Args[0]
		}
		return nil
	case "Union":
		return nil
	case "List", "list", "Sequence", "Iterable", "Iterator", "Set", "set", "FrozenSet", "frozenset", "Collection",
		"AsyncIterator", "AsyncIterable", "Generator", "AsyncGenerator", "Deque", "deque":
		if len(t.Args) > 0 {
			return &Type{Name: "[]", Args: t.Args[:1]}
		}
	case "Dict", "dict", "Mapping", "MutableMapping", "DefaultDict", "defaultdict", "OrderedDict":
		if len(t.Args) == 2 {
			return &Type{Name: "map", Args: t.Args}
		}
	}
	return t
}
