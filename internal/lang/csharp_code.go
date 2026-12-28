package lang

// csharpCode extracts definitions and calls from C#.
type csharpCode struct {
	builder
	namespace string
	bound     *Expr // what ?. was applied to
}

func (csharp) code(root *syn, src []byte, facts *FileFacts) {
	v := csharpCode{builder: newBuilder(root, src, facts)}
	v.children(root)
}

func (v *csharpCode) children(n *syn) {
	for c := range n.children() {
		v.walk(c)
	}
}

func (v *csharpCode) walk(n *syn) {
	if n == nil {
		return
	}
	switch n.kind {
	case "comment", "using_directive", "attribute_list", "string_literal", "extern_alias_directive":
	case "namespace_declaration", "file_scoped_namespace_declaration":
		outer := v.namespace
		v.namespace = dotted(outer, withoutSpace(v.text(n.child("name"))))
		if n.kind == "namespace_declaration" {
			v.children(n.child("body"))
			v.namespace = outer
		} else {
			v.children(n)
		}
	case "class_declaration", "record_declaration", "struct_declaration", "interface_declaration",
		"enum_declaration", "delegate_declaration":
		v.typeDeclaration(n)
	case "method_declaration", "constructor_declaration", "destructor_declaration", "operator_declaration",
		"conversion_operator_declaration", "local_function_statement":
		v.method(n)
	case "property_declaration", "indexer_declaration", "event_declaration":
		v.property(n)
	case "lambda_expression", "anonymous_method_expression":
		v.block(n, func() {
			if p := n.child("parameters"); p.is("implicit_parameter", "identifier") {
				v.declare(p, nil, nil)
			} else {
				v.parameters(p)
			}
			v.children(n)
		})
	case "block", "for_statement", "using_statement", "switch_section", "switch_expression_arm", "catch_clause", "if_statement":
		v.block(n, func() { v.children(n) })
	case "foreach_statement":
		v.block(n, func() {
			t := v.typ(n.child("type"))
			var element *Expr
			if t == nil {
				element = over(ExprIndex, v.expr(n.child("right")), "")
			}
			if left := n.child("left"); left.is("identifier") {
				v.declare(left, t, element)
			} else {
				v.walk(left)
			}
			for c := range n.children() {
				if c.field != "left" && c.field != "type" {
					v.walk(c)
				}
			}
		})
	case "variable_declaration":
		t := v.typ(n.child("type"))
		for d := range n.children() {
			if d.kind != "variable_declarator" {
				continue
			}
			if pattern := d.find("tuple_pattern"); pattern != nil {
				v.names(pattern)
			}
			var init *syn
			for c := range d.children() {
				if c.field != "name" && c.kind != "bracketed_argument_list" && c.kind != "tuple_pattern" {
					init = c
				}
			}
			if init.is("implicit_object_creation_expression") && t != nil {
				v.create(init, t, v.count(init.find("argument_list")))
			}
			if t != nil {
				v.declare(d.child("name"), t, nil)
			} else {
				v.declare(d.child("name"), nil, v.expr(init))
			}
			v.walk(init)
		}
	case "declaration_pattern", "declaration_expression", "catch_declaration", "recursive_pattern":
		if nm := n.child("name"); nm != nil {
			t := v.typ(n.child("type"))
			var init *Expr
			if t == nil && n.parent.is("is_pattern_expression") {
				init = v.expr(n.parent.child("expression"))
			}
			v.declare(nm, t, init)
		}
		for c := range n.children() {
			if c.kind == "parenthesized_variable_designation" {
				v.names(c)
			} else if c.field != "name" && c.field != "type" {
				v.walk(c)
			}
		}
	case "from_clause", "join_clause", "let_clause":
		if nm := n.child("name"); nm != nil {
			v.declare(nm, v.typ(n.child("type")), nil)
		}
		v.children(n)
	case "invocation_expression":
		v.invocation(n)
	case "conditional_access_expression":
		condition := n.child("condition")
		v.walk(condition)
		outer := v.bound
		v.bound = v.expr(condition)
		for c := range n.children() {
			if c != condition {
				v.walk(c)
			}
		}
		v.bound = outer
	case "object_creation_expression":
		if t := v.typ(n.child("type")); t != nil {
			v.create(n.child("type"), t, v.count(n.child("arguments")))
		}
		v.children(n.child("arguments"))
		v.children(n.child("initializer"))
	default:
		v.children(n)
	}
}

func (v *csharpCode) names(n *syn) {
	for c := range n.children() {
		if c.kind == "identifier" {
			v.declare(c, nil, nil)
		} else {
			v.names(c)
		}
	}
}

func (v *csharpCode) typeDeclaration(n *syn) {
	nm := n.child("name")
	if nm == nil {
		return
	}
	d := Definition{Kind: csTypeKinds[n.kind], Name: v.text(nm), Namespace: v.namespace}
	if n.kind == "record_declaration" {
		d.Kind = DefRecord
	}
	params := n.find("type_parameter_list")
	if params == nil {
		params = n.child("type_parameters")
	}
	for range params.children() {
		d.Arity++
	}
	bases := n.find("base_list")
	for b := range bases.children() {
		if b.kind == "primary_constructor_base_type" {
			b = b.child("type")
		}
		if t := v.typ(b); t != nil {
			d.Bases = append(d.Bases, Base{Type: t})
		}
	}
	v.within(v.define(n, d, "."), func() {
		v.parameters(n.find("parameter_list")) // fields, for all we need to know
		if args := bases.find("argument_list"); args != nil {
			v.children(args)
		}
		if n.kind != "enum_declaration" && n.kind != "delegate_declaration" {
			v.children(n.child("body"))
		}
	})
}

func (v *csharpCode) method(n *syn) {
	nm := n.child("name")
	d := Definition{Kind: DefMethod, Name: v.text(nm), Namespace: v.namespace}
	t := n.child("returns")
	if t == nil {
		t = n.child("type")
	}
	switch n.kind {
	case "constructor_declaration":
		d.Kind, d.Static = DefConstructor, false
		for m := range n.children() {
			if m.kind == "modifier" && v.text(m) == "static" {
				d.Accessor = true // run by the runtime
			}
		}
	case "destructor_declaration":
		d.Name, d.Accessor = "~"+d.Name, true
	case "operator_declaration":
		d.Name, d.Accessor = "operator "+v.text(n.child("operator")), true
	case "conversion_operator_declaration":
		d.Name, d.Accessor = "operator "+v.text(n.child("type")), true
	case "local_function_statement":
		d.Kind = DefFunction
	}
	if d.Name == "" {
		v.children(n)
		return
	}
	d.Type = v.typ(t)
	for m := range n.children() {
		if m.kind == "modifier" && v.text(m) == "static" {
			d.Static = true
		}
	}
	params := n.child("parameters")
	d.MinArgs, d.MaxArgs, d.Extension = v.arity(params)
	body := n.child("body")
	d.Declared = body == nil
	v.within(v.define(n, d, "."), func() {
		v.parameters(params)
		if init := n.find("constructor_initializer"); init != nil {
			receiver := &Expr{Kind: ExprSuper}
			for c := init.first; c != nil; c = c.next {
				if c.kind == "this" {
					receiver.Kind = ExprThis
				}
			}
			args := init.find("argument_list")
			v.facts.Calls = append(v.facts.Calls, Call{
				Name: v.text(nm), Receiver: receiver, New: true, Args: v.count(args), Line: init.line, Caller: v.caller(), Tentative: true,
			})
			v.children(args)
		}
		v.children(body)
	})
}

func (v *csharpCode) property(n *syn) {
	t := v.typ(n.child("type"))
	nm := n.child("name")
	if nm != nil {
		v.declare(nm, t, nil)
	}
	d := Definition{Kind: DefMethod, Name: v.text(nm), Namespace: v.namespace, Accessor: true, Type: t}
	if nm == nil {
		d.Name = "this[]"
	}
	hasCode := n.child("value").is("arrow_expression_clause")
	for a := range n.child("accessors").children() {
		hasCode = hasCode || a.child("body") != nil
	}
	if !hasCode {
		v.children(n.child("value")) // = f();
		if val := n.child("value"); val.is("implicit_object_creation_expression") && t != nil {
			v.create(val, t, v.count(val.find("argument_list")))
		} else {
			v.walk(val)
		}
		return
	}
	v.within(v.define(n, d, "."), func() {
		v.parameters(n.child("parameters"))
		v.children(n.child("accessors"))
		v.children(n.child("value"))
	})
}

func (v *csharpCode) arity(params *syn) (lo, hi int, extension bool) {
	for p := range params.children() {
		if p.kind != "parameter" {
			continue
		}
		if hi == 0 && v.text(p.find("modifier")) == "this" && !extension {
			extension = true
			continue
		}
		hi++
		optional := false
		for c := p.first; c != nil; c = c.next {
			optional = optional || c.kind == "="
		}
		if !optional {
			lo = hi
		}
	}
	for c := params.firstChild(); c != nil; c = c.next {
		if c.kind == "params" || c.field == "type" { // params T[] xs is not in a parameter node
			return lo, -1, extension
		}
	}
	return lo, hi, extension
}

func (v *csharpCode) parameters(params *syn) {
	for p := range params.children() {
		if p.kind == "parameter" {
			v.declare(p.child("name"), v.typ(p.child("type")), nil)
		}
	}
	if nm := params.child("name"); nm != nil {
		v.declare(nm, v.typ(params.child("type")), nil)
	}
}

func (v *csharpCode) count(args *syn) int {
	n := 0
	for a := range args.children() {
		if a.kind == "argument" {
			n++
		}
	}
	return n
}

func (v *csharpCode) invocation(n *syn) {
	fn := n.child("function")
	args := v.count(n.child("arguments"))
	identifier := func(n *syn) *syn {
		if n.is("generic_name") {
			return n.find("identifier")
		}
		return n
	}
	switch {
	case fn.is("identifier", "generic_name"):
		if v.text(fn) != "nameof" {
			v.call(identifier(fn), false, nil, args)
		}
	case fn.is("member_access_expression"):
		if nm := identifier(fn.child("name")); nm != nil {
			v.call(nm, true, v.expr(fn.child("expression")), args)
		}
		v.walk(fn.child("expression"))
	case fn.is("member_binding_expression"):
		if nm := identifier(fn.child("name")); nm != nil {
			v.call(nm, true, v.bound, args)
		}
	default:
		v.walk(fn)
	}
	v.children(n.child("arguments"))
}

func (v *csharpCode) expr(n *syn) *Expr {
	if n == nil {
		return nil
	}
	switch n.kind {
	case "identifier":
		return name(v.text(n))
	case "generic_name", "qualified_name", "alias_qualified_name":
		if t := v.typ(n); t != nil {
			return &Expr{Kind: ExprType, Type: t}
		}
	case "predefined_type":
		return literal
	case "this":
		return &Expr{Kind: ExprThis}
	case "base":
		return &Expr{Kind: ExprSuper}
	case "member_access_expression":
		return member(v.expr(n.child("expression")), v.text(n.child("name")))
	case "member_binding_expression":
		return member(v.bound, v.text(n.child("name")))
	case "invocation_expression":
		fn := n.child("function")
		if fn.is("generic_name") {
			return over(ExprCall, name(v.text(fn.find("identifier"))), "")
		}
		if nm := fn.child("name"); nm.is("generic_name") {
			object := v.expr(fn.child("expression"))
			if fn.is("member_binding_expression") {
				object = v.bound
			}
			return over(ExprCall, member(object, v.text(nm.find("identifier"))), "")
		}
		return over(ExprCall, v.expr(fn), "")
	case "conditional_access_expression":
		outer := v.bound
		v.bound = v.expr(n.child("condition"))
		var last *syn
		for c := range n.children() {
			last = c
		}
		e := v.expr(last)
		v.bound = outer
		return e
	case "element_access_expression":
		if object := n.child("expression"); object != nil {
			return over(ExprIndex, v.expr(object), "")
		}
		return over(ExprIndex, v.expr(n.at(0)), "")
	case "await_expression":
		return over(ExprAwait, v.expr(n.at(0)), "")
	case "object_creation_expression", "cast_expression":
		return value(v.typ(n.child("type")))
	case "as_expression":
		return value(v.typ(n.child("right")))
	case "parenthesized_expression", "postfix_unary_expression", "checked_expression":
		return v.expr(n.at(0))
	case "binary_expression":
		if op := n.child("operator"); op.is("??") {
			if left := v.expr(n.child("left")); left != nil {
				return left
			}
			return v.expr(n.child("right"))
		}
		return literal
	case "string_literal", "interpolated_string_expression", "verbatim_string_literal", "raw_string_literal", "integer_literal",
		"real_literal", "boolean_literal", "character_literal", "typeof_expression", "array_creation_expression",
		"implicit_array_creation_expression", "tuple_expression":
		return literal
	}
	return nil
}

func (v *csharpCode) typ(n *syn) *Type {
	if n == nil {
		return nil
	}
	switch n.kind {
	case "identifier":
		if s := v.text(n); s != "var" && s != "dynamic" {
			return &Type{Name: s}
		}
	case "predefined_type":
		return &Type{Name: v.text(n)}
	case "nullable_type", "ref_type", "pointer_type", "scoped_type":
		if t := n.child("type"); t != nil {
			return v.typ(t)
		}
		return v.typ(n.at(0))
	case "array_type":
		return &Type{Name: "[]", Args: []*Type{v.typ(n.child("type"))}}
	case "generic_name":
		t := &Type{Name: v.text(n.find("identifier"))}
		for a := range n.find("type_argument_list").children() {
			t.Args = append(t.Args, v.typ(a))
		}
		switch t.Name {
		case "List", "IList", "IEnumerable", "ICollection", "IReadOnlyList", "IReadOnlyCollection", "HashSet", "ISet", "Queue",
			"Stack", "IQueryable", "IOrderedEnumerable", "IAsyncEnumerable", "ConcurrentBag", "ObservableCollection", "DbSet":
			return &Type{Name: "[]", Args: t.Args}
		case "Dictionary", "IDictionary", "IReadOnlyDictionary", "ConcurrentDictionary", "SortedDictionary":
			if len(t.Args) == 2 {
				return &Type{Name: "map", Args: t.Args}
			}
		}
		return t
	case "qualified_name":
		left, right := v.typ(n.child("qualifier")), v.typ(n.child("name"))
		if left != nil && right != nil {
			return &Type{Name: left.Name + "." + right.Name, Args: right.Args}
		}
	case "alias_qualified_name":
		return v.typ(n.child("name"))
	case "tuple_type":
		return &Type{Name: "()"}
	}
	return nil
}

func (n *syn) firstChild() *syn {
	if n == nil {
		return nil
	}
	return n.first
}
