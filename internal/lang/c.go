package lang

import (
	"bytes"
	"regexp"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
	cgrammar "github.com/tree-sitter/tree-sitter-c/bindings/go"
	cppgrammar "github.com/tree-sitter/tree-sitter-cpp/bindings/go"
)

var (
	cGrammar   = sitter.NewLanguage(cgrammar.Language())
	cppGrammar = sitter.NewLanguage(cppgrammar.Language())
)

type cLang struct{}

func (cLang) Name() string                    { return "c" }
func (cLang) Extensions() []string            { return []string{".c", ".h"} }
func (cLang) Grammar(string) *sitter.Language { return cGrammar }
func (cLang) Query() string                   { return "" }

func (cLang) Visit(capture string, node *sitter.Node, src []byte, facts *FileFacts) {
	visitIncludes(node, src, facts)
}

type cpp struct{}

func (cpp) Name() string { return "cpp" }
func (cpp) Extensions() []string {
	return []string{".cc", ".cpp", ".cxx", ".hpp", ".hh", ".hxx", ".h++", ".ipp", ".inl"}
}
func (cpp) Grammar(string) *sitter.Language { return cppGrammar }
func (cpp) Query() string                   { return "" }

func (cpp) Visit(capture string, node *sitter.Node, src []byte, facts *FileFacts) {
	visitIncludes(node, src, facts)
}

// includeLine has the form "x.h" or <x.h> in its first group.
var includeLine = regexp.MustCompile(`(?m)^[ \t]*#[ \t]*(?:include|include_next|import)[ \t]*("[^"\n]+"|<[^>\n]+>)`)

// visitIncludes finds include lines in the text, in all branches of #if, and
// uses the syntax tree only to skip those in comments and raw strings. The
// grammars lose track in conditions such as #if __has_include(<x>), and an
// include is always a line of its own.
func visitIncludes(unit *sitter.Node, src []byte, facts *FileFacts) {
	row, counted := 1, 0
	for _, m := range includeLine.FindAllSubmatchIndex(src, -1) {
		row += bytes.Count(src[counted:m[2]], []byte{'\n'})
		counted = m[2]
		if at := unit.DescendantForByteRange(uint(m[2]), uint(m[2])+1); at != nil && inComment(at) {
			continue
		}
		spec := strings.ReplaceAll(strings.ToValidUTF8(string(src[m[2]:m[3]]), "\uFFFD"), `\`, "/")
		raw := strings.TrimSpace(spec[1 : len(spec)-1])
		if raw == "" {
			continue
		}
		if spec[0] == '<' {
			raw = "<" + raw + ">"
		}
		facts.Imports = append(facts.Imports, Import{Raw: raw, Line: row, Kind: ImportInclude})
	}
}

func inComment(n *sitter.Node) bool {
	for ; n != nil; n = n.Parent() {
		switch n.Kind() {
		case "comment", "raw_string_literal":
			return true
		}
	}
	return false
}

// cppSyntax matches lines that only C++ has. Lines are anchored to stay clear
// of most comments; `extern "C"` does not count, as C headers have it too.
var cppSyntax = regexp.MustCompile(`(?m)^[ \t]*(?:` +
	`(?:inline[ \t]+)?namespace(?:[ \t]+[\w:]+)?[ \t]*(?:\{|$)|` +
	`template[ \t]*<|` +
	`(?:public|private|protected)[ \t]*:|` +
	`using[ \t]+(?:namespace[ \t]+)?[\w:]+[ \t]*[=;]|` +
	`(?:enum[ \t]+)?class[ \t]+(?:\w+[ \t]+)*\w+[ \t]*(?:final[ \t]*)?(?:[:;{]|$)|` +
	`#[ \t]*include[ \t]*<[a-z_]+>` +
	`)|\bstd::\w`)

// ForHeader decides between C and C++ for a .h file, whose extension does not
// tell: it is C++ if it has syntax that C lacks, or if the repo has C++ but no C
// sources. Everything else is C, so a header of plain declarations or macros in
// a mixed repo is C even if only C++ files include it.
func ForHeader(src []byte, cppOnlyRepo bool) Language {
	if cppOnlyRepo || cppSyntax.Match(src) {
		return cpp{}
	}
	return cLang{}
}
