package lang

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
)

// cCode extracts definitions and calls from C and C++.
type cCode struct {
	builder
	cpp       bool
	namespace string
}

func (cLang) code(root *syn, src []byte, facts *FileFacts) {
	v := cCode{builder: newBuilder(root, src, facts)}
	v.walk(root)
}

func (cpp) code(root *syn, src []byte, facts *FileFacts) {
	v := cCode{builder: newBuilder(root, src, facts), cpp: true}
	v.walk(root)
}

var (
	// class EXPORT Name {
	cClassMacro = regexp.MustCompile(`\b(?:class|struct)[ \t]+([A-Z][A-Z0-9_]+(?:\([^()\n]*\))?)[ \t]+[A-Za-z_]\w*[ \t\r\n]*(?:final[ \t\r\n]*)?[:{]`)
	// API_MACRO before a declaration that is complete without it.
	cPrefixMacro = regexp.MustCompile(`(?m)^[ \t]*(?:(?:static|inline|extern)[ \t]+)*([A-Z][A-Z0-9_]{2,}(?:\([^()\n]*\))?)[ \t]+(?:(?:const|struct|enum|unsigned|signed|long)[ \t]+)*[A-Za-z_][\w:<>]*[ \t*&]+(?:[A-Za-z_~][\w:~]*|\([A-Za-z_]\w*\))[ \t]*\(`)
	// The annotations for the thread safety analysis of Clang.
	cThreadMacro = regexp.MustCompile(`\b((?:[A-Z]+_)*(?:GUARDED_BY|LOCKS_REQUIRED|LOCKS_EXCLUDED|LOCK_FUNCTION|LOCK_RETURNED|SCOPED_LOCKABLE|REQUIRES|EXCLUDES|NO_THREAD_SAFETY_ANALYSIS)(?:\([^()\n]*\))?)[ \t\r\n]*[;{=]`)
	// MACRO or MACRO(x) alone on a line and without a semicolon, before a line
	// that starts something new.
	cLineMacro = regexp.MustCompile(`(?m)^[ \t]*([A-Z][A-Z0-9_]{2,}(?:\([^()\n]*\))?)[ \t]*\r?$`)
)

// Prepare blanks out macros that a parser without a preprocessor stumbles over,
// keeping all positions. Without this most classes of a library with an export
// macro are lost.
func (cpp) Prepare(src []byte) []byte   { return blankMacros(src) }
func (cLang) Prepare(src []byte) []byte { return blankMacros(src) }

func blankMacros(src []byte) []byte {
	out := src
	blank := func(from, to int) {
		if &out[0] == &src[0] {
			out = bytes.Clone(src)
		}
		for i := from; i < to; i++ {
			if out[i] != '\n' && out[i] != '\r' {
				out[i] = ' '
			}
		}
	}
	cConditions(src, blank)
	for _, re := range []*regexp.Regexp{cClassMacro, cThreadMacro, cThreadMacro, cPrefixMacro, cPrefixMacro} { // there may be two of them
		for _, m := range re.FindAllSubmatchIndex(out, -1) {
			blank(m[2], m[3])
		}
	}
	for _, m := range cLineMacro.FindAllSubmatchIndex(out, -1) {
		if standsAlone(out, m[0], m[1]) {
			blank(m[2], m[3])
		}
	}
	return out
}

// cBranch is the code from an #if or #else to the next directive of the group.
type cBranch struct {
	line, start, end int  // of the directive, of the code and its end
	depth, low       int  // braces and parentheses: balance and lowest balance
	last             byte // last character of the code
	off              bool // #if 0
}

// cConditions blanks out conditional directives where they get in the way of the
// parser, which only understands them around whole statements. The code of an #if
// without #else is taken as it is, and so are alternatives of whole statements;
// of other alternatives only the first remains.
func cConditions(src []byte, blank func(from, to int)) {
	var groups [][]cBranch
	var before []byte // last character of code before each group
	last, comment := byte(';'), false
	for pos := 0; pos < len(src); {
		start := pos
		end := lineEnd(src, pos)
		line := bytes.TrimLeft(src[start:end], " \t")
		if len(line) > 0 && line[0] == '#' && !comment {
			for bytes.HasSuffix(bytes.TrimRight(src[start:end], "\r"), []byte(`\`)) && end < len(src) {
				end = lineEnd(src, end+1)
			}
			pos = end + 1
			directive := bytes.TrimLeft(line[1:], " \t")
			next := cBranch{line: start, start: end}
			n := len(groups)
			switch {
			case bytes.HasPrefix(directive, []byte("if")):
				next.off = bytes.Equal(bytes.TrimSpace(directive[2:]), []byte("0"))
				groups = append(groups, []cBranch{next})
				before = append(before, last)
				last = ';'
			case n > 0 && bytes.HasPrefix(directive, []byte("el")):
				g := groups[n-1]
				g[len(g)-1].end, g[len(g)-1].last = start, last
				groups[n-1] = append(g, next)
				last = ';'
			case n > 0 && bytes.HasPrefix(directive, []byte("endif")):
				g := groups[n-1]
				g[len(g)-1].end, g[len(g)-1].last = start, last
				keep := cCondition(g, before[n-1], start, end, blank)
				groups, before = groups[:n-1], before[:n-1]
				if n > 1 && keep != nil {
					outer := &groups[n-2][len(groups[n-2])-1]
					outer.low = min(outer.low, outer.depth+keep.low)
					outer.depth += keep.depth
				}
			}
			continue
		}
		pos = end + 1
		var b *cBranch
		if n := len(groups); n > 0 {
			b = &groups[n-1][len(groups[n-1])-1]
		}
		var quote byte
		for i := start; i < end; i++ {
			c := src[i]
			pair := i+1 < end
			switch {
			case comment:
				if c == '*' && pair && src[i+1] == '/' {
					comment = false
					i++
				}
				continue
			case quote != 0:
				if c == '\\' {
					i++
				} else if c == quote {
					quote = 0
				}
				continue
			case c == '/' && pair && src[i+1] == '*':
				comment = true
				i++
				continue
			case c == '/' && pair && src[i+1] == '/':
				i = end
				continue
			case c == '"' || c == '\'' && (i == start || !isWord(src[i-1])): // not 1'000
				quote = c
			case b != nil && (c == '{' || c == '('):
				b.depth++
			case b != nil && (c == '}' || c == ')'):
				b.depth--
				b.low = min(b.low, b.depth)
			}
			if c > ' ' {
				last = c
			}
		}
	}
}

// cCondition blanks out what is in the way in one group, up to its #endif, and
// returns the branch that counts for the code around it.
func cCondition(g []cBranch, before byte, endif, end int, blank func(from, to int)) *cBranch {
	off := g[0].off
	if off {
		blank(g[0].line, g[0].end)
		if len(g) == 1 {
			blank(endif, end)
			return nil
		}
		g = g[1:]
	}
	whole := bytes.IndexByte([]byte(";{}:"), before) >= 0
	for _, b := range g {
		whole = whole && b.depth == 0 && b.low == 0 && bytes.IndexByte([]byte(";}:"), b.last) >= 0
	}
	if whole && len(g) > 1 && !off {
		return nil
	}
	for i, b := range g {
		if i == 0 {
			blank(b.line, b.start)
		} else {
			blank(b.line, b.end)
		}
	}
	blank(endif, end)
	return &g[0]
}

func isWord(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func lineEnd(src []byte, from int) int {
	if from >= len(src) {
		return len(src)
	}
	if i := bytes.IndexByte(src[from:], '\n'); i >= 0 {
		return from + i
	}
	return len(src)
}

// standsAlone reports whether a line is not part of an expression or macro that
// spans several lines: the line before ends a statement, block or directive.
func standsAlone(src []byte, start, end int) bool {
	before := bytes.TrimRight(src[:start], " \t\r\n")
	if len(before) == 0 {
		return true
	}
	line := before[bytes.LastIndexByte(before, '\n')+1:]
	trimmed := bytes.TrimSpace(line)
	if bytes.HasSuffix(trimmed, []byte(`\`)) {
		return false
	}
	after := bytes.TrimLeft(src[end:], " \t\r\n")
	if len(after) > 0 && bytes.IndexByte([]byte("|&+-,;)=?.<>*/"), after[0]) >= 0 && !bytes.HasPrefix(after, []byte("//")) && !bytes.HasPrefix(after, []byte("/*")) {
		return false
	}
	return trimmed[0] == '#' || bytes.IndexByte([]byte(";{}:"), trimmed[len(trimmed)-1]) >= 0 ||
		bytes.HasSuffix(trimmed, []byte("*/")) || bytes.HasPrefix(trimmed, []byte("//"))
}

func (v *cCode) children(n *syn) {
	for c := range n.children() {
		v.walk(c)
	}
}

func (v *cCode) separator() string {
	if v.cpp {
		return "::"
	}
	return "."
}

func (v *cCode) walk(n *syn) {
	if n == nil {
		return
	}
	switch n.kind {
	case "comment", "preproc_include", "preproc_def", "using_declaration", "friend_declaration", "preproc_arg", "string_literal":
	case "preproc_function_def":
		if nm := n.child("name"); nm != nil {
			v.facts.Macros = append(v.facts.Macros, v.text(nm))
		}
	case "namespace_definition":
		outer := v.namespace
		for _, part := range strings.Split(withoutSpace(v.text(n.child("name"))), "::") {
			if part != "" {
				v.namespace = scoped(v.namespace, part)
			}
		}
		v.children(n.child("body"))
		v.namespace = outer
	case "class_specifier", "struct_specifier", "union_specifier", "enum_specifier":
		v.record(n, v.text(n.child("name")))
	case "type_definition":
		t := n.child("type")
		nm := n.child("declarator")
		if t.is("struct_specifier", "union_specifier", "enum_specifier") && t.child("body") != nil {
			tag := v.text(t.child("name"))
			if nm.is("type_identifier") && (tag == "" || !v.cpp) {
				tag = v.text(nm) // C code uses the name of the typedef
			}
			v.record(t, tag)
		} else if v.cpp && nm.is("type_identifier") {
			v.define(n, Definition{Kind: DefAlias, Name: v.text(nm), Type: v.typ(t), Namespace: v.namespace}, "::")
		}
	case "alias_declaration":
		if nm := n.child("name"); nm != nil {
			v.define(n, Definition{Kind: DefAlias, Name: v.text(nm), Type: v.typ(n.child("type")), Namespace: v.namespace}, "::")
		}
	case "function_definition":
		v.function(n)
	case "declaration", "field_declaration":
		v.declaration(n)
	case "lambda_expression":
		v.block(n, func() {
			v.parameters(n.child("declarator").child("parameters"))
			v.children(n.child("captures"))
			v.children(n.child("body"))
		})
	case "compound_statement", "for_statement", "if_statement", "while_statement":
		v.block(n, func() { v.children(n) })
	case "for_range_loop":
		v.block(n, func() {
			t := v.typ(n.child("type"))
			var element *Expr
			if t == nil {
				element = over(ExprIndex, v.expr(n.child("right")), "")
			}
			nm, _ := v.declared(n.child("declarator"))
			v.declare(nm, t, element)
			v.walk(n.child("right"))
			v.walk(n.child("body"))
		})
	case "catch_clause":
		v.block(n, func() {
			v.parameters(n.child("parameters"))
			v.walk(n.child("body"))
		})
	case "call_expression":
		v.invocation(n)
	case "new_expression":
		if t := v.typ(n.child("type")); t != nil && v.cpp {
			v.create(n.child("type"), t, v.count(n.child("arguments")))
		}
		v.children(n.child("arguments"))
	default:
		v.children(n)
	}
}

func scoped(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + "::" + b
}

// record defines a class, struct, union or enum if this is its definition.
func (v *cCode) record(n *syn, name string) {
	body := n.child("body")
	if body == nil {
		return
	}
	if name == "" {
		if v.cpp {
			v.children(body)
		}
		return
	}
	d := Definition{Kind: DefStruct, Name: name, Namespace: v.namespace}
	// Specialisations: A<int> is another A.
	d.Name, _, _ = strings.Cut(d.Name, "<")
	if qualifier := strings.LastIndex(d.Name, "::"); qualifier >= 0 { // struct Outer::Inner {}
		d.Owner = d.Name[:qualifier]
		d.QualifiedName = d.Name
		d.Name = d.Name[qualifier+2:]
	}
	switch n.kind {
	case "class_specifier":
		d.Kind = DefClass
	case "enum_specifier":
		d.Kind = DefEnum
	}
	for b := range n.find("base_class_clause").children() {
		if t := v.typ(b); t != nil {
			d.Bases = append(d.Bases, Base{Type: t})
		}
	}
	v.within(v.define(n, d, v.separator()), func() {
		if v.cpp && n.kind != "enum_specifier" {
			v.children(body)
		}
	})
}

// functionDeclarator returns the part of a declarator with the parameters, if
// it declares a function and not a pointer to one.
func functionDeclarator(n *syn) *syn {
	for n != nil {
		switch n.kind {
		case "function_declarator":
			inner := n.child("declarator")
			if inner.is("parenthesized_declarator") {
				if inner.at(0).is("pointer_declarator", "reference_declarator") {
					return nil
				}
				if inner.at(0).is("identifier", "field_identifier") { // int (f)(void)
					return n
				}
			}
			if inner.is("function_declarator") { // MACRO(x) f(y) and the like
				return functionDeclarator(inner)
			}
			return n
		case "pointer_declarator", "reference_declarator", "attributed_declarator":
			next := n.child("declarator")
			if next == nil {
				next = n.at(0)
			}
			n = next
		default:
			return nil
		}
	}
	return nil
}

// path splits a qualified name into its scopes and its last part.
func (v *cCode) path(n *syn) (scopes []string, last *syn) {
	for n.is("qualified_identifier") {
		if scope := n.child("scope"); scope != nil {
			s := withoutSpace(v.text(scope))
			if scope.is("template_type") {
				s = v.text(scope.child("name"))
			}
			scopes = append(scopes, s)
		}
		n = n.child("name")
	}
	return scopes, n
}

func (v *cCode) function(n *syn) {
	fn := functionDeclarator(n.child("declarator"))
	if fn == nil {
		if v.def >= 0 || !v.cpp { // a macro that looks like a loop, FOREACH(x) { ... }
			v.block(n, func() { v.children(n.child("body")) })
			return
		}
		v.children(n)
		return
	}
	body := n.child("body")
	if body == nil {
		body = n.find("try_statement")
	}
	d := v.functionDefinition(n, fn, body == nil)
	if d.Name == "" {
		v.children(body)
		return
	}
	v.within(v.define(n, d, v.separator()), func() {
		v.parameters(fn.child("parameters"))
		for init := range n.find("field_initializer_list").children() {
			nm := init.at(0)
			args := init.find("argument_list", "initializer_list")
			if t := v.typ(nm); t != nil && d.Kind == DefConstructor {
				v.create(nm, t, v.count(args))
				v.facts.Calls[len(v.facts.Calls)-1].Tentative = true
			}
			v.children(args)
		}
		v.children(body)
	})
}

func (v *cCode) functionDefinition(n, fn *syn, declared bool) Definition {
	d := Definition{Kind: DefFunction, Namespace: v.namespace, Declared: declared}
	nm := fn.child("declarator")
	if nm.is("parenthesized_declarator") {
		nm = nm.at(0)
	}
	scopes, last := v.path(nm)
	if last.is("template_function", "template_method") {
		last = last.child("name")
	}
	d.Name = withoutSpace(v.text(last))
	if !last.is("identifier", "field_identifier", "destructor_name", "operator_name", "type_identifier") {
		return Definition{}
	}
	for c := range n.children() {
		if c.kind == "storage_class_specifier" && v.text(c) == "static" {
			d.Static = true
		}
	}
	owner := ""
	if outer := v.current(); outer != nil && !outer.Kind.IsFunction() {
		d.Kind, owner = DefMethod, outer.Name
		d.Owner = outer.QualifiedName
	} else if len(scopes) > 0 {
		d.Kind, owner = DefMethod, scopes[len(scopes)-1]
		d.Owner = strings.Join(scopes, "::")
	}
	if d.Owner != "" {
		d.QualifiedName = d.Owner + "::" + d.Name
	} else {
		d.QualifiedName = d.Name
	}
	switch {
	case last.kind == "operator_name":
		d.Accessor = true
	case last.kind == "destructor_name":
		d.Accessor = true
	case owner != "" && d.Name == owner:
		d.Kind = DefConstructor
	}
	d.MinArgs, d.MaxArgs = v.arity(fn.child("parameters"))
	if t := fn.find("trailing_return_type"); t != nil {
		d.Type = v.typ(t.at(0))
	} else {
		d.Type = v.typ(n.child("type"))
	}
	return d
}

func (v *cCode) arity(params *syn) (lo, hi int) {
	for p := range params.children() {
		switch p.kind {
		case "variadic_parameter", "variadic_parameter_declaration":
			return lo, -1
		case "optional_parameter_declaration":
			hi++
		case "parameter_declaration":
			if p.child("declarator") == nil && v.text(p.child("type")) == "void" {
				return 0, 0
			}
			hi++
			lo = hi
		case "identifier": // K&R
			hi++
			lo = hi
		}
	}
	if params.at(0) == nil && !v.cpp {
		return 0, -1 // f() in C takes anything
	}
	return lo, hi
}

func (v *cCode) parameters(params *syn) {
	for p := range params.children() {
		if d := p.child("declarator"); d != nil {
			nm, array := v.declared(d)
			t := v.typ(p.child("type"))
			if array && t != nil {
				t = &Type{Name: "[]", Args: []*Type{t}}
			}
			v.declare(nm, t, nil)
		}
	}
}

// declared returns the name in a declarator, and whether it is an array.
func (v *cCode) declared(n *syn) (nm *syn, array bool) {
	for n != nil {
		switch n.kind {
		case "identifier", "field_identifier":
			return n, array
		case "array_declarator":
			array = true
		case "structured_binding_declarator":
			return nil, false
		}
		next := n.child("declarator")
		if next == nil {
			next = n.at(0)
		}
		n = next
	}
	return nil, false
}

func (v *cCode) declaration(n *syn) {
	t := n.child("type")
	v.walk(t) // struct S {...} x;
	typ := v.typ(t)
	outer := v.current()
	inFunction := outer != nil && outer.Kind.IsFunction()
	for c := n.first; c != nil; c = c.next {
		if c.field != "declarator" && c.kind != "init_declarator" {
			if c.field == "default_value" {
				v.walk(c)
			}
			continue
		}
		d := c
		var init *syn
		if c.kind == "init_declarator" {
			d, init = c.child("declarator"), c.child("value")
		}
		if fn := functionDeclarator(d); fn != nil {
			if inFunction && v.cpp && typ != nil {
				// S s(a); reads like a function that takes an a.
				nm, _ := v.declared(fn.child("declarator"))
				v.declare(nm, typ, nil)
				v.create(t, typ, v.countParameters(fn.child("parameters")))
				v.facts.Calls[len(v.facts.Calls)-1].Tentative = true
				continue
			}
			if inFunction {
				continue
			}
			if def := v.functionDefinition(n, fn, true); def.Name != "" {
				v.define(n, def, v.separator())
			}
			continue
		}
		nm, array := v.declared(d)
		vt := typ
		if array && vt != nil {
			vt = &Type{Name: "[]", Args: []*Type{vt}}
		}
		if vt != nil {
			v.declare(nm, vt, nil)
		} else {
			v.declare(nm, nil, v.expr(init))
		}
		if v.cpp && inFunction && typ != nil && d.is("identifier") && init.is("argument_list", "initializer_list") {
			v.create(t, typ, v.count(init))
			v.facts.Calls[len(v.facts.Calls)-1].Tentative = true
		}
		v.walk(init)
	}
}

func (v *cCode) countParameters(params *syn) int {
	n := 0
	for range params.children() {
		n++
	}
	return n
}

func (v *cCode) count(args *syn) int {
	n := 0
	for a := range args.children() {
		if a.kind == "parameter_pack_expansion" {
			return -1
		}
		if a.kind != "comment" {
			n++
		}
	}
	return n
}

var cppCasts = []string{"static_cast", "dynamic_cast", "const_cast", "reinterpret_cast", "static_pointer_cast", "dynamic_pointer_cast"}

func (v *cCode) invocation(n *syn) {
	fn := n.child("function")
	args := v.count(n.child("arguments"))
	for fn.is("parenthesized_expression") && fn.at(0).is("identifier") {
		fn = fn.at(0)
	}
	bare := func(n *syn) (*syn, *syn) {
		if n.is("template_function", "template_method") {
			return n.child("name"), n.child("arguments")
		}
		return n, nil
	}
	switch {
	case fn.is("identifier", "template_function"):
		nm, _ := bare(fn)
		if !slices.Contains(cppCasts, v.text(nm)) && v.text(nm) != "defined" {
			v.call(nm, false, nil, args)
		}
	case fn.is("field_expression"):
		field := fn.child("field")
		if field.is("dependent_name") {
			field = field.at(0)
		}
		if nm, _ := bare(field); nm != nil {
			v.call(nm, true, v.expr(fn.child("argument")), args)
		}
		v.walk(fn.child("argument"))
	case fn.is("qualified_identifier"):
		scopes, last := v.path(fn)
		nm, templateArgs := bare(last)
		if nm == nil || nm.is("operator_name") {
			break
		}
		if s := v.text(nm); s == "make_unique" || s == "make_shared" {
			if t := v.typ(templateArgs.at(0)); t != nil {
				v.create(nm, t, args)
			}
			break
		}
		if !slices.Contains(cppCasts, v.text(nm)) {
			v.call(nm, true, &Expr{Kind: ExprType, Type: &Type{Name: strings.Join(scopes, "::")}}, args)
		}
	default:
		v.walk(fn)
	}
	v.children(n.child("arguments"))
}

func (v *cCode) expr(n *syn) *Expr {
	if n == nil || !v.cpp {
		return nil
	}
	switch n.kind {
	case "identifier", "field_identifier":
		return name(v.text(n))
	case "this":
		return &Expr{Kind: ExprThis}
	case "field_expression":
		return member(v.expr(n.child("argument")), v.text(n.child("field")))
	case "pointer_expression", "subscript_expression":
		e := v.expr(n.child("argument"))
		if n.kind == "subscript_expression" {
			return over(ExprIndex, e, "")
		}
		return e
	case "parenthesized_expression":
		return v.expr(n.at(0))
	case "qualified_identifier":
		scopes, last := v.path(n)
		if last.is("identifier") {
			return member(&Expr{Kind: ExprType, Type: &Type{Name: strings.Join(scopes, "::")}}, v.text(last))
		}
	case "call_expression":
		fn := n.child("function")
		if fn.is("qualified_identifier", "template_function") {
			last := fn
			if fn.is("qualified_identifier") {
				_, last = v.path(fn)
			}
			if last.is("template_function") {
				args := last.child("arguments")
				if s := v.text(last.child("name")); s == "make_unique" || s == "make_shared" || slices.Contains(cppCasts, s) {
					return value(v.typ(args.at(0)))
				}
			}
			if s := v.text(last); (s == "move" || s == "forward" || s == "ref") && n.child("arguments").at(1) == nil {
				return v.expr(n.child("arguments").at(0))
			}
		}
		if f := fn.child("field"); fn.is("field_expression") && v.text(f) == "get" && n.child("arguments").at(0) == nil {
			// p.get() of a smart pointer; see the resolver for p->.
			return &Expr{Kind: ExprCall, X: member(v.expr(fn.child("argument")), "get")}
		}
		return over(ExprCall, v.expr(fn), "")
	case "new_expression", "cast_expression", "compound_literal_expression":
		return value(v.typ(n.child("type")))
	case "string_literal", "number_literal", "char_literal", "true", "false", "null", "lambda_expression":
		return literal
	}
	return nil
}

func (v *cCode) typ(n *syn) *Type {
	if n == nil {
		return nil
	}
	switch n.kind {
	case "type_identifier", "namespace_identifier", "identifier", "primitive_type", "sized_type_specifier", "field_identifier":
		return &Type{Name: v.text(n)}
	case "type_descriptor":
		return v.typ(n.child("type"))
	case "struct_specifier", "class_specifier", "enum_specifier", "union_specifier":
		return v.typ(n.child("name"))
	case "template_type", "template_method":
		t := v.typ(n.child("name"))
		if t != nil {
			for a := range n.child("arguments").children() {
				t.Args = append(t.Args, v.typ(a))
			}
			switch t.Name {
			case "vector", "list", "deque", "set", "unordered_set", "array", "span", "initializer_list":
				return &Type{Name: "[]", Args: t.Args}
			}
		}
		return t
	case "qualified_identifier":
		scopes, last := v.path(n)
		t := v.typ(last)
		if t != nil && t.Name != "[]" {
			t.Name = strings.Join(append(scopes, t.Name), "::")
		}
		return t
	}
	return nil
}
