package lang

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
	grammar "github.com/tree-sitter/tree-sitter-javascript/bindings/go"
)

var jsGrammar = sitter.NewLanguage(grammar.Language())

type javascript struct{}

func (javascript) Name() string                    { return "javascript" }
func (javascript) Extensions() []string            { return []string{".js", ".jsx", ".mjs", ".cjs"} }
func (javascript) Grammar(string) *sitter.Language { return jsGrammar }
func (javascript) Query() string                   { return jsImportQuery }

func (javascript) Visit(capture string, node *sitter.Node, src []byte, facts *FileFacts) {
	visitJSImport(capture, node, src, facts)
}

// jsImportQuery and visitJSImport are shared with TypeScript, whose grammar
// extends the JavaScript one.
const jsImportQuery = `
(import_statement) @import
(export_statement source: (string)) @reexport
(call_expression function: (import)) @dynamic
((call_expression function: (identifier) @_callee) @require (#eq? @_callee "require"))
`

func visitJSImport(capture string, node *sitter.Node, src []byte, facts *FileFacts) {
	imp := Import{Line: line(node)}
	var specifier *sitter.Node
	switch capture {
	case "import":
		imp.Kind = ImportStatic
		specifier = node.ChildByFieldName("source")
		for _, c := range children(node) {
			switch c.Kind() {
			case "type", "typeof":
				imp.TypeOnly = true
			case "import_clause":
				var allTypes bool
				imp.Bindings, allTypes = importClause(&c, src)
				imp.TypeOnly = imp.TypeOnly || allTypes
			case "import_require_clause": // import x = require("y")
				imp.Kind = ImportRequire
				specifier = c.ChildByFieldName("source")
				if id := childOfKind(&c, "identifier"); id != nil {
					imp.Bindings = []Binding{{Name: "*", Local: text(id, src)}}
				}
			}
		}
	case "reexport":
		imp.Kind = ImportReexport
		specifier = node.ChildByFieldName("source")
		for _, c := range children(node) {
			switch c.Kind() {
			case "type":
				imp.TypeOnly = true
			case "ERROR": // the grammar does not know `export type * from` yet
				imp.TypeOnly = text(&c, src) == "type"
			case "*":
				imp.Bindings = []Binding{{Name: "*"}}
			case "namespace_export":
				if n := c.NamedChildCount(); n > 0 {
					imp.Bindings = []Binding{{Name: "*", Local: text(c.NamedChild(n-1), src)}}
				}
			case "export_clause":
				var allTypes bool
				imp.Bindings, allTypes = specifiers(&c, "export_specifier", src)
				imp.TypeOnly = imp.TypeOnly || allTypes
			}
		}
	case "dynamic", "require":
		imp.Kind = ImportDynamic
		if capture == "require" {
			imp.Kind = ImportRequire
		}
		specifier = firstArgument(node)
		imp.Bindings = callBindings(node, src)
	}
	raw, ok := stringLiteral(specifier, src)
	if !ok || raw == "" {
		return
	}
	imp.Raw = raw
	facts.Imports = append(facts.Imports, imp)
}

// importClause returns the bindings of an import clause and whether all of
// them are marked as types.
func importClause(clause *sitter.Node, src []byte) ([]Binding, bool) {
	var bindings []Binding
	allTypes := false
	for _, c := range children(clause) {
		switch c.Kind() {
		case "identifier":
			bindings = append(bindings, Binding{Name: "default", Local: text(&c, src)})
		case "namespace_import":
			if id := childOfKind(&c, "identifier"); id != nil {
				bindings = append(bindings, Binding{Name: "*", Local: text(id, src)})
			}
		case "named_imports":
			named, types := specifiers(&c, "import_specifier", src)
			allTypes = types && len(bindings) == 0
			bindings = append(bindings, named...)
		}
	}
	return bindings, allTypes
}

// specifiers reads {a, b as c, type d} and reports whether it is non-empty and
// every entry is marked as a type.
func specifiers(list *sitter.Node, kind string, src []byte) (bindings []Binding, allTypes bool) {
	allTypes = true
	for _, s := range children(list) {
		if s.Kind() != kind {
			continue
		}
		name := s.ChildByFieldName("name")
		if name == nil {
			continue
		}
		b := Binding{Name: exportName(name, src)}
		b.Local = b.Name
		if alias := s.ChildByFieldName("alias"); alias != nil {
			b.Local = exportName(alias, src)
		}
		bindings = append(bindings, b)
		allTypes = allTypes && childOfKind(&s, "type") != nil
	}
	return bindings, allTypes && len(bindings) > 0
}

// exportName reads an identifier or, for `import {"a-b" as c}`, a string.
func exportName(n *sitter.Node, src []byte) string {
	if s, ok := stringLiteral(n, src); ok {
		return s
	}
	return text(n, src)
}

// callBindings returns what `const <pattern> = [await] <call>[.member]` binds.
func callBindings(call *sitter.Node, src []byte) []Binding {
	member := ""
	n := call
	for {
		parent := n.Parent()
		if parent == nil {
			return nil
		}
		switch parent.Kind() {
		case "await_expression", "parenthesized_expression":
		case "member_expression":
			property := parent.ChildByFieldName("property")
			if member != "" || property == nil {
				return nil
			}
			member = text(property, src)
		case "variable_declarator":
			return declaratorBindings(parent.ChildByFieldName("name"), member, src)
		default:
			return nil
		}
		n = parent
	}
}

func declaratorBindings(pattern *sitter.Node, member string, src []byte) []Binding {
	if pattern == nil {
		return nil
	}
	switch pattern.Kind() {
	case "identifier":
		if member == "" {
			member = "*"
		}
		return []Binding{{Name: member, Local: text(pattern, src)}}
	case "object_pattern":
		if member != "" {
			return nil // names of a nested object, not of the module
		}
		var bindings []Binding
		for _, c := range children(pattern) {
			switch c.Kind() {
			case "shorthand_property_identifier_pattern":
				bindings = append(bindings, Binding{Name: text(&c, src), Local: text(&c, src)})
			case "object_assignment_pattern": // {a = 1}
				if left := c.ChildByFieldName("left"); left != nil && left.Kind() == "shorthand_property_identifier_pattern" {
					bindings = append(bindings, Binding{Name: text(left, src), Local: text(left, src)})
				}
			case "pair_pattern": // {a: b}
				key, value := c.ChildByFieldName("key"), c.ChildByFieldName("value")
				if key != nil && value != nil && value.Kind() == "identifier" {
					bindings = append(bindings, Binding{Name: exportName(key, src), Local: text(value, src)})
				}
			}
		}
		return bindings
	}
	return nil
}

func firstArgument(call *sitter.Node) *sitter.Node {
	args := call.ChildByFieldName("arguments")
	if args == nil {
		return nil
	}
	for i := range args.NamedChildCount() {
		if c := args.NamedChild(i); c.Kind() != "comment" {
			return c
		}
	}
	return nil
}

// stringLiteral returns the value of a string, or of a template without
// substitutions. Escape sequences are kept as written.
func stringLiteral(n *sitter.Node, src []byte) (string, bool) {
	if n == nil || n.Kind() != "string" && n.Kind() != "template_string" {
		return "", false
	}
	if childOfKind(n, "template_substitution") != nil {
		return "", false
	}
	s := text(n, src)
	if len(s) < 2 {
		return "", false
	}
	return strings.TrimSpace(s[1 : len(s)-1]), true
}

func children(n *sitter.Node) []sitter.Node {
	cursor := n.Walk()
	defer cursor.Close()
	return n.Children(cursor)
}

func childOfKind(n *sitter.Node, kind string) *sitter.Node {
	for i := range n.ChildCount() {
		if c := n.Child(i); c != nil && c.Kind() == kind {
			return c
		}
	}
	return nil
}
