package lang

import (
	sitter "github.com/tree-sitter/go-tree-sitter"
	grammar "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

var (
	tsGrammar  = sitter.NewLanguage(grammar.LanguageTypescript())
	tsxGrammar = sitter.NewLanguage(grammar.LanguageTSX())
)

type typescript struct{}

func (typescript) Name() string         { return "typescript" }
func (typescript) Extensions() []string { return []string{".ts", ".tsx", ".mts", ".cts"} }
func (typescript) Query() string        { return jsImportQuery }

// Grammar distinguishes .tsx because JSX and <T>x casts are ambiguous.
func (typescript) Grammar(ext string) *sitter.Language {
	if ext == ".tsx" {
		return tsxGrammar
	}
	return tsGrammar
}

func (typescript) Visit(capture string, node *sitter.Node, src []byte, facts *FileFacts) {
	visitJSImport(capture, node, src, facts)
}
