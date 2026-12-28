package lang

import (
	"strconv"

	sitter "github.com/tree-sitter/go-tree-sitter"
	grammar "github.com/tree-sitter/tree-sitter-go/bindings/go"
)

var goGrammar = sitter.NewLanguage(grammar.Language())

type golang struct{}

func (golang) Name() string                    { return "go" }
func (golang) Extensions() []string            { return []string{".go"} }
func (golang) Grammar(string) *sitter.Language { return goGrammar }

func (golang) Query() string {
	return `
(package_clause (package_identifier) @package)
(import_spec) @import
`
}

func (golang) Visit(capture string, node *sitter.Node, src []byte, facts *FileFacts) {
	switch capture {
	case "package":
		facts.Package = text(node, src)
	case "import":
		pathNode := node.ChildByFieldName("path")
		if pathNode == nil {
			return
		}
		raw, err := strconv.Unquote(text(pathNode, src))
		if err != nil || raw == "" {
			return
		}
		imp := Import{Raw: raw, Line: line(node), Kind: ImportStatic}
		if name := node.ChildByFieldName("name"); name != nil {
			imp.Bindings = []Binding{{Name: "*", Local: text(name, src)}}
		}
		facts.Imports = append(facts.Imports, imp)
	}
}
