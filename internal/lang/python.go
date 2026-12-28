package lang

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
	grammar "github.com/tree-sitter/tree-sitter-python/bindings/go"
)

var pythonGrammar = sitter.NewLanguage(grammar.Language())

type python struct{}

func (python) Name() string                    { return "python" }
func (python) Extensions() []string            { return []string{".py", ".pyi"} }
func (python) Grammar(string) *sitter.Language { return pythonGrammar }

func (python) Query() string {
	return `
(import_statement) @import
(import_from_statement) @from
(future_import_statement) @future
`
}

func (python) Visit(capture string, node *sitter.Node, src []byte, facts *FileFacts) {
	imp := Import{Line: line(node), Kind: ImportStatic, TypeOnly: underTypeChecking(node, src)}
	switch capture {
	case "import": // one statement can import several modules
		for _, c := range children(node) {
			module, local := importedName(&c, src)
			if module == "" {
				continue
			}
			one := imp
			one.Raw = module
			one.Bindings = []Binding{{Name: "*", Local: local}}
			facts.Imports = append(facts.Imports, one)
		}
		return
	case "future":
		imp.Raw = "__future__"
	case "from":
		module := node.ChildByFieldName("module_name")
		if module == nil {
			return
		}
		imp.Raw = withoutSpace(text(module, src))
	}
	cursor := node.Walk()
	defer cursor.Close()
	for _, c := range node.ChildrenByFieldName("name", cursor) {
		if name, local := importedName(&c, src); name != "" {
			imp.Bindings = append(imp.Bindings, Binding{Name: name, Local: local})
		}
	}
	if childOfKind(node, "wildcard_import") != nil {
		imp.Bindings = []Binding{{Name: "*", Local: "."}}
	}
	if imp.Raw != "" {
		facts.Imports = append(facts.Imports, imp)
	}
}

// importedName reads `a.b` and `a.b as c`; name is empty for other nodes.
func importedName(n *sitter.Node, src []byte) (name, local string) {
	switch n.Kind() {
	case "dotted_name":
		name = withoutSpace(text(n, src))
		return name, name
	case "aliased_import":
		target, alias := n.ChildByFieldName("name"), n.ChildByFieldName("alias")
		if target != nil && alias != nil {
			return withoutSpace(text(target, src)), text(alias, src)
		}
	}
	return "", ""
}

// withoutSpace normalises the odd but legal `import a . b`.
func withoutSpace(s string) string { return strings.Join(strings.Fields(s), "") }

// underTypeChecking reports whether an import runs only for type checkers.
func underTypeChecking(n *sitter.Node, src []byte) bool {
	for child, p := n, n.Parent(); p != nil; child, p = p, p.Parent() {
		if p.Kind() != "if_statement" {
			continue
		}
		condition, body := p.ChildByFieldName("condition"), p.ChildByFieldName("consequence")
		if condition == nil || body == nil || body.Id() != child.Id() {
			continue
		}
		if c := text(condition, src); c == "TYPE_CHECKING" || strings.HasSuffix(c, ".TYPE_CHECKING") {
			return true
		}
	}
	return false
}
