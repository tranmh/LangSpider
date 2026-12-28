package lang

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
	grammar "github.com/tree-sitter/tree-sitter-c-sharp/bindings/go"
)

var csharpGrammar = sitter.NewLanguage(grammar.Language())

type csharp struct{}

func (csharp) Name() string                    { return "csharp" }
func (csharp) Extensions() []string            { return []string{".cs"} }
func (csharp) Grammar(string) *sitter.Language { return csharpGrammar }
func (csharp) Query() string                   { return "" }

// Visit walks the whole file at once, as the meaning of a name depends on the
// namespace and the types around it.
func (csharp) Visit(_ string, node *sitter.Node, src []byte, facts *FileFacts) {
	v := csVisitor{
		walker: walker{cursor: node.Walk(), src: src}, facts: facts,
		seen: map[Reference]bool{}, values: map[string]bool{}, typeParams: map[string]bool{},
	}
	defer v.cursor.Close()
	v.children(func(n *sitter.Node, field string) { v.visit(n, field, "compilation_unit") })

	// Drop what turned out to be a type parameter, a variable or a property.
	// A property that shares the name of its type, as in `public Color Color`,
	// loses nothing, as its declaration refers to the type.
	kept := facts.References[:0]
	for _, r := range facts.References {
		first, _, _ := strings.Cut(r.Name, ".")
		if !v.typeParams[r.Name] && !(r.Access && v.values[first]) {
			kept = append(kept, r)
		}
	}
	facts.References = kept
}

type csVisitor struct {
	walker
	facts      *FileFacts
	namespace  string
	types      string // enclosing types, joined by dots
	seen       map[Reference]bool
	values     map[string]bool // names of variables, parameters, fields, properties and events
	typeParams map[string]bool
}

var csTypeKinds = map[string]DefinitionKind{
	"class_declaration":     DefClass,
	"record_declaration":    DefClass, // also record struct
	"struct_declaration":    DefStruct,
	"interface_declaration": DefInterface,
	"enum_declaration":      DefEnum,
	"delegate_declaration":  DefDelegate,
}

func (v *csVisitor) visit(n *sitter.Node, field, parent string) {
	kind := n.Kind()
	descend := func() {
		v.children(func(c *sitter.Node, f string) { v.visit(c, f, kind) })
	}
	switch kind {
	case "comment", "predefined_type", "implicit_type", "string_literal", "integer_literal", "modifier":
		return
	case "using_directive":
		v.using(n)
		return
	case "extern_alias_directive":
		return
	case "namespace_declaration", "file_scoped_namespace_declaration":
		outer := v.namespace
		if name := n.ChildByFieldName("name"); name != nil {
			v.namespace = dotted(outer, withoutSpace(text(name, v.src)))
		}
		v.children(func(c *sitter.Node, f string) {
			if f != "name" {
				v.visit(c, f, kind)
			}
		})
		if kind == "namespace_declaration" {
			v.namespace = outer
		}
		return
	case "class_declaration", "record_declaration", "struct_declaration", "interface_declaration",
		"enum_declaration", "delegate_declaration":
		name := n.ChildByFieldName("name")
		if name == nil {
			break
		}
		outer := v.types
		v.types = v.define(n, text(name, v.src))
		v.children(func(c *sitter.Node, f string) {
			if f != "name" {
				v.visit(c, f, kind)
			}
		})
		v.types = outer
		return
	case "type_parameter":
		if name := n.ChildByFieldName("name"); name != nil {
			v.typeParams[text(name, v.src)] = true
		}
		return
	case "variable_declarator", "parameter", "property_declaration", "event_declaration",
		"declaration_pattern", "catch_declaration", "tuple_element":
		if name := n.ChildByFieldName("name"); name != nil {
			v.values[text(name, v.src)] = true
		}
	case "identifier":
		if csTypePosition(field, parent) {
			v.refer(Reference{Name: text(n, v.src), Attribute: parent == "attribute"}, n)
		} else if parent == "constant_pattern" { // `x is not Foo`, or a constant
			v.refer(Reference{Name: text(n, v.src), Access: true}, n)
		}
		return
	case "qualified_name", "alias_qualified_name", "generic_name":
		if name, arity, ok := v.dottedName(n); ok && !(kind == "generic_name" && (field == "function" || field == "name")) {
			v.refer(Reference{Name: name, Arity: arity, Attribute: parent == "attribute"}, n)
		}
		v.typeArguments(n)
		return
	case "invocation_expression":
		if f := n.ChildByFieldName("function"); f != nil && text(f, v.src) == "nameof" {
			if args := n.ChildByFieldName("arguments"); args != nil && args.NamedChildCount() == 1 {
				arg := args.NamedChild(0)
				if id := childOfKind(arg, "identifier"); id != nil && arg.NamedChildCount() == 1 {
					v.refer(Reference{Name: text(id, v.src), Access: true}, id)
				}
			}
		}
	case "member_access_expression":
		// Of a.b.c() only a.b can name a type: the last part is a member.
		if object := n.ChildByFieldName("expression"); object != nil {
			if name, arity, ok := v.dottedName(object); ok {
				v.refer(Reference{Name: name, Arity: arity, Access: true}, object)
				v.typeArguments(object)
				if member := n.ChildByFieldName("name"); member != nil {
					v.typeArguments(member)
				}
				return
			}
		}
	}
	descend()
}

// csTypePosition reports whether an identifier in this place names a type.
func csTypePosition(field, parent string) bool {
	switch parent {
	case "base_list", "type_argument_list", "explicit_interface_specifier", "type_parameter_constraint":
		return true
	case "attribute":
		return field == "name"
	case "is_expression", "as_expression":
		return field == "right"
	case "type_parameter_constraints_clause":
		return false // the constrained parameter
	}
	return field == "type" || field == "returns"
}

// dottedName reads a name made of identifiers only, such as A.B<C>.D, and the
// number of type arguments of its last part. ok is false for anything else.
func (v *csVisitor) dottedName(n *sitter.Node) (name string, arity int, ok bool) {
	var left, right *sitter.Node
	switch n.Kind() {
	case "identifier":
		return text(n, v.src), 0, true
	case "generic_name":
		id := childOfKind(n, "identifier")
		if id == nil {
			return "", 0, false
		}
		arity := 1
		if args := childOfKind(n, "type_argument_list"); args != nil {
			for i := range args.ChildCount() {
				if args.Child(i).Kind() == "," {
					arity++
				}
			}
		}
		return text(id, v.src), arity, true
	case "alias_qualified_name": // global::A
		if right = n.ChildByFieldName("name"); right != nil {
			return v.dottedName(right)
		}
		return "", 0, false
	case "qualified_name":
		left, right = n.ChildByFieldName("qualifier"), n.ChildByFieldName("name")
	case "member_access_expression":
		left, right = n.ChildByFieldName("expression"), n.ChildByFieldName("name")
	}
	if left == nil || right == nil {
		return "", 0, false
	}
	l, _, lok := v.dottedName(left)
	r, arity, rok := v.dottedName(right)
	return l + "." + r, arity, lok && rok
}

// typeArguments visits the type arguments anywhere in a name, whose other parts
// have been dealt with.
func (v *csVisitor) typeArguments(n *sitter.Node) {
	switch n.Kind() {
	case "type_argument_list":
		inner := csVisitor{walker: walker{cursor: n.Walk(), src: v.src}, facts: v.facts, namespace: v.namespace,
			types: v.types, seen: v.seen, values: v.values, typeParams: v.typeParams}
		defer inner.cursor.Close()
		inner.children(func(c *sitter.Node, f string) { inner.visit(c, f, "type_argument_list") })
	case "generic_name", "qualified_name", "alias_qualified_name", "member_access_expression":
		for i := range n.NamedChildCount() {
			v.typeArguments(n.NamedChild(i))
		}
	}
}

func (v *csVisitor) refer(r Reference, n *sitter.Node) {
	r.Scope = dotted(v.namespace, v.types)
	if !v.seen[r] {
		v.seen[r] = true
		r.Line = line(n)
		v.facts.References = append(v.facts.References, r)
	}
}

// define records a type and returns its name within the namespace.
func (v *csVisitor) define(n *sitter.Node, name string) string {
	start := n.StartPosition()
	d := Definition{
		Kind: csTypeKinds[n.Kind()], Name: name, QualifiedName: dotted(v.types, name), Namespace: v.namespace, Owner: v.types,
		StartLine: int(start.Row) + 1, StartCol: int(start.Column) + 1, EndLine: int(n.EndPosition().Row) + 1,
	}
	if n.Kind() == "record_declaration" && childOfKind(n, "struct") != nil {
		d.Kind = DefStruct
	}
	params := childOfKind(n, "type_parameter_list")
	if params == nil {
		params = n.ChildByFieldName("type_parameters")
	}
	if params != nil {
		d.Arity = int(params.NamedChildCount())
	}
	if v.facts.Package == "" {
		v.facts.Package = v.namespace
	}
	v.facts.Definitions = append(v.facts.Definitions, d)
	return d.QualifiedName
}

func (v *csVisitor) using(n *sitter.Node) {
	imp := Import{Line: line(n), Kind: ImportStatic, Global: childOfKind(n, "global") != nil}
	alias := n.ChildByFieldName("name")
	if alias != nil {
		imp.Bindings = []Binding{{Name: "*", Local: text(alias, v.src)}}
	} else if childOfKind(n, "static") != nil {
		imp.Bindings = []Binding{{Name: "*", Local: "."}}
	}
	for _, c := range children(n) {
		if !c.IsNamed() || alias != nil && c.Id() == alias.Id() {
			continue
		}
		if name, _, ok := v.dottedName(&c); ok {
			imp.Raw = name
			v.facts.Imports = append(v.facts.Imports, imp)
			v.typeArguments(&c)
			return
		}
	}
}

func dotted(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + "." + b
}
