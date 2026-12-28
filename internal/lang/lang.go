// Package lang describes the supported languages: their file extensions,
// tree-sitter grammars and queries, and how query captures become facts.
//
// To add a language, implement Language in its own file and add it to all.
package lang

import (
	"path"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// Language extracts facts from the files of one language. Implementations are
// stateless and safe for concurrent use.
type Language interface {
	// Name is the value stored in File.language.
	Name() string
	// Extensions lists the file extensions, lower case with the leading dot.
	Extensions() []string
	// Grammar returns the grammar for files with the given extension. It must
	// return the same pointer on every call for the same grammar.
	Grammar(ext string) *sitter.Language
	// Query is the tree-sitter query run over every file. It must compile
	// against every grammar of the language. If it is empty, Visit is called
	// once, with the root node and an empty capture name. (A query for the root
	// would miss files with syntax errors, as their root can be an ERROR node.)
	Query() string
	// Visit handles one capture of a query match and adds to facts. Matches
	// arrive in source order. Capture names starting with "_" are not visited.
	// This is for imports; Code extracts definitions and calls.
	Visit(capture string, node *sitter.Node, src []byte, facts *FileFacts)
}

// Preparer is implemented by languages that change a source before it is parsed.
// The result must have the same length and line breaks.
type Preparer interface {
	Prepare(src []byte) []byte
}

var all = []Language{golang{}, javascript{}, typescript{}, python{}, php{}, cLang{}, cpp{}, csharp{}}

var byExt = func() map[string]Language {
	m := map[string]Language{}
	for _, l := range all {
		for _, ext := range l.Extensions() {
			m[ext] = l
		}
	}
	return m
}()

// ForPath returns the language of a file, or nil if it is not supported.
func ForPath(p string) Language {
	return byExt[Ext(p)]
}

// Ecosystem returns the language that stands for all languages whose files can
// import each other and share their package managers: "javascript" also for
// TypeScript, "c" also for C++, and the language itself otherwise. It is the
// value stored in Package.language.
func Ecosystem(language string) string {
	switch language {
	case "typescript":
		return "javascript"
	case "cpp":
		return "c"
	}
	return language
}

// OfEcosystem returns the languages of an ecosystem, none if it is unknown.
func OfEcosystem(ecosystem string) []string {
	var names []string
	for _, l := range all {
		if Ecosystem(l.Name()) == ecosystem {
			names = append(names, l.Name())
		}
	}
	return names
}

// Ext returns the lower-case extension of p with its dot.
func Ext(p string) string {
	return strings.ToLower(path.Ext(p))
}

// text returns the source of a node as valid UTF-8, which Neo4j requires.
func text(n *sitter.Node, src []byte) string {
	return strings.ToValidUTF8(n.Utf8Text(src), "\uFFFD")
}

func line(n *sitter.Node) int {
	return int(n.StartPosition().Row) + 1
}

// walker visits a syntax tree with a single cursor, which is much cheaper than
// asking each node for its children.
type walker struct {
	cursor *sitter.TreeCursor
	src    []byte
}

// children calls visit for every named child of the current node. The cursor is
// on that child during the call and must be there again when it returns.
func (w *walker) children(visit func(n *sitter.Node, field string)) {
	if !w.cursor.GotoFirstChild() {
		return
	}
	for {
		if n := w.cursor.Node(); n.IsNamed() {
			visit(n, w.cursor.FieldName())
		}
		if !w.cursor.GotoNextSibling() {
			break
		}
	}
	w.cursor.GotoParent()
}
