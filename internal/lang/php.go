package lang

import (
	"strconv"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
	grammar "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

var phpGrammar = sitter.NewLanguage(grammar.LanguagePHP())

type php struct{}

func (php) Name() string                    { return "php" }
func (php) Extensions() []string            { return []string{".php"} }
func (php) Grammar(string) *sitter.Language { return phpGrammar }
func (php) Query() string                   { return "" }

// Visit walks the whole file at once, as most facts depend on the namespace
// they are in.
func (php) Visit(_ string, node *sitter.Node, src []byte, facts *FileFacts) {
	v := phpVisitor{walker: walker{cursor: node.Walk(), src: src}, facts: facts, seen: map[Reference]bool{}}
	defer v.cursor.Close()
	v.visit(node, "")
}

type phpVisitor struct {
	walker
	facts     *FileFacts
	namespace string
	owner     string // enclosing class
	inside    bool   // a function or class body, where functions are not top-level
	seen      map[Reference]bool
}

var phpTypeKinds = map[string]DefinitionKind{
	"class_declaration":     DefClass,
	"interface_declaration": DefInterface,
	"trait_declaration":     DefTrait,
	"enum_declaration":      DefEnum,
}

func (v *phpVisitor) visit(n *sitter.Node, field string) {
	switch kind := n.Kind(); kind {
	case "ERROR":
		// The grammar rejects old PHP inside of a class by giving up on the
		// class, whose keyword and name are then loose children of the error.
		siblings := children(n)
		for i := range siblings[:max(0, len(siblings)-1)] {
			if k := siblings[i].Kind(); siblings[i+1].Kind() == "name" && phpTypeKinds[k+"_declaration"] != "" {
				v.define(&siblings[i], phpTypeKinds[k+"_declaration"], text(&siblings[i+1], v.src))
			}
		}
	case "namespace_definition":
		name := ""
		if nameNode := n.ChildByFieldName("name"); nameNode != nil {
			name = text(nameNode, v.src)
		}
		if v.facts.Package == "" {
			v.facts.Package = name
		}
		outer := v.namespace
		v.namespace = name
		if n.ChildByFieldName("body") != nil {
			v.children(v.visit)
			v.namespace = outer
		} // else it applies to the rest of the file
		return
	case "namespace_use_declaration":
		v.use(n)
		return
	case "class_declaration", "interface_declaration", "trait_declaration", "enum_declaration":
		nameNode := n.ChildByFieldName("name")
		if nameNode == nil {
			break
		}
		name := text(nameNode, v.src)
		v.define(n, phpTypeKinds[kind], name)
		outer, inside := v.owner, v.inside
		v.owner, v.inside = name, true
		v.children(v.visit)
		v.owner, v.inside = outer, inside
		return
	case "function_definition":
		if nameNode := n.ChildByFieldName("name"); nameNode != nil && !v.inside {
			v.define(n, DefFunction, text(nameNode, v.src))
		}
		inside := v.inside
		v.inside = true
		v.children(v.visit)
		v.inside = inside
		return
	case "include_expression", "include_once_expression", "require_expression", "require_once_expression":
		if n.NamedChildCount() > 0 {
			if raw, ok := phpInclude(n.NamedChild(0), v.src); ok {
				v.facts.Imports = append(v.facts.Imports, Import{Raw: raw, Line: line(n), Kind: ImportInclude})
			}
		}

	// The nodes that name classes.
	case "base_clause", "class_interface_clause", "use_declaration", "named_type", "attribute",
		"object_creation_expression", "class_constant_access_expression":
		for _, c := range children(n) {
			v.reference(&c)
			if kind == "attribute" || kind == "object_creation_expression" || kind == "class_constant_access_expression" {
				if c.IsNamed() {
					break // only the first child is a class
				}
			}
		}
	case "scoped_call_expression", "scoped_property_access_expression":
		if scope := n.ChildByFieldName("scope"); scope != nil {
			v.reference(scope)
		}
	case "binary_expression":
		if op := n.ChildByFieldName("operator"); op != nil && op.Kind() == "instanceof" {
			if right := n.ChildByFieldName("right"); right != nil {
				v.reference(right)
			}
		}
	}
	v.children(v.visit)
}

func (v *phpVisitor) define(n *sitter.Node, kind DefinitionKind, name string) {
	start := n.StartPosition()
	d := Definition{
		Kind: kind, Name: name, QualifiedName: name, Namespace: v.namespace,
		StartLine: int(start.Row) + 1, StartCol: int(start.Column) + 1, EndLine: int(n.EndPosition().Row) + 1,
	}
	v.facts.Definitions = append(v.facts.Definitions, d)
}

// reference records a class name; other nodes, such as variables, are ignored.
func (v *phpVisitor) reference(n *sitter.Node) {
	switch n.Kind() {
	case "name", "qualified_name", "relative_name":
	default:
		return
	}
	name := text(n, v.src)
	switch strings.ToLower(name) {
	case "self", "static", "parent", "":
		return
	}
	if rest, ok := cutPrefixFold(name, `namespace\`); ok {
		name = strings.TrimSuffix(`\`+v.namespace, `\`) + `\` + rest
	}
	r := Reference{Name: name, Scope: v.namespace}
	if !v.seen[r] {
		v.seen[r] = true
		r.Line = line(n)
		v.facts.References = append(v.facts.References, r)
	}
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// use reads `use A\B, C\D as E;`, `use A\{B, C as D}` and the function and
// const forms. Every imported name becomes one import.
func (v *phpVisitor) use(n *sitter.Node) {
	prefix := ""
	kind := phpUseKind(n)
	clauses := n
	if group := n.ChildByFieldName("body"); group != nil {
		clauses = group
		if p := childOfKind(n, "namespace_name"); p != nil {
			prefix = strings.Trim(text(p, v.src), `\`) + `\`
		}
	}
	for _, c := range children(clauses) {
		if c.Kind() != "namespace_use_clause" {
			continue
		}
		target := childOfKind(&c, "qualified_name")
		if target == nil {
			target = childOfKind(&c, "name")
		}
		if target == nil {
			continue
		}
		raw := prefix + strings.TrimPrefix(text(target, v.src), `\`)
		local := raw[strings.LastIndexByte(raw, '\\')+1:]
		if alias := c.ChildByFieldName("alias"); alias != nil {
			local = text(alias, v.src)
		}
		clauseKind := kind
		if k := phpUseKind(&c); k != ImportStatic {
			clauseKind = k
		}
		v.facts.Imports = append(v.facts.Imports, Import{
			Raw: raw, Line: line(&c), Kind: clauseKind, Bindings: []Binding{{Name: "*", Local: local}},
		})
	}
}

func phpUseKind(n *sitter.Node) ImportKind {
	if childOfKind(n, "function") != nil {
		return ImportFunction
	}
	if childOfKind(n, "const") != nil {
		return ImportConst
	}
	return ImportStatic
}

// phpInclude evaluates the path of an include as far as the syntax allows:
//
//	'a/b.php'                        a/b.php
//	__DIR__ . '/b.php'               __DIR__/b.php        also dirname(__FILE__)
//	dirname(__DIR__) . '/b.php'      __DIR__/../b.php
//	ROOT . '/b.php', "$root/b.php"   {ROOT}/b.php, {$root}/b.php
//
// A path that is unknown other than in its first part gives no import.
func phpInclude(n *sitter.Node, src []byte) (string, bool) {
	parts := phpConcat(n, src, nil)
	var path strings.Builder
	literal := ""
	for i, p := range parts {
		if p.known {
			path.WriteString(p.text)
			literal = p.text
			continue
		}
		if i > 0 || len(parts) == 1 {
			return "", false
		}
		path.WriteString("{" + p.text + "}")
	}
	// After an unknown first part, a mere extension as in "$name.php" is no path.
	if literal == "" || !parts[0].known && strings.HasPrefix(parts[1].text, ".") && !strings.HasPrefix(parts[1].text, "../") {
		return "", false
	}
	return path.String(), true
}

type phpPart struct {
	text  string
	known bool
}

func phpConcat(n *sitter.Node, src []byte, parts []phpPart) []phpPart {
	switch n.Kind() {
	case "parenthesized_expression":
		if n.NamedChildCount() == 1 {
			return phpConcat(n.NamedChild(0), src, parts)
		}
	case "binary_expression":
		op, left, right := n.ChildByFieldName("operator"), n.ChildByFieldName("left"), n.ChildByFieldName("right")
		if op != nil && op.Kind() == "." && left != nil && right != nil {
			return phpConcat(right, src, phpConcat(left, src, parts))
		}
	case "string", "encapsed_string":
		for _, c := range children(n) {
			if !c.IsNamed() {
				continue
			}
			parts = append(parts, phpPart{text(&c, src), c.Kind() == "string_content"})
		}
		return parts
	case "name":
		if strings.EqualFold(text(n, src), "__DIR__") {
			return append(parts, phpPart{"__DIR__", true})
		}
	case "function_call_expression":
		if levels, ok := phpDirname(n, src); ok {
			return append(parts, phpPart{"__DIR__" + strings.Repeat("/..", levels), true})
		}
	}
	return append(parts, phpPart{text(n, src), false})
}

// phpDirname evaluates dirname(__FILE__), dirname(__DIR__, 2) and nested calls
// to the number of levels above __DIR__.
func phpDirname(n *sitter.Node, src []byte) (int, bool) {
	function, args := n.ChildByFieldName("function"), n.ChildByFieldName("arguments")
	if function == nil || args == nil || !strings.EqualFold(strings.TrimPrefix(text(function, src), `\`), "dirname") || args.NamedChildCount() == 0 {
		return 0, false
	}
	levels := 1
	if args.NamedChildCount() > 1 {
		var err error
		if levels, err = strconv.Atoi(text(args.NamedChild(1), src)); err != nil || levels < 1 || levels > 20 {
			return 0, false
		}
	}
	arg := args.NamedChild(0)
	if arg.Kind() == "argument" && arg.NamedChildCount() > 0 {
		arg = arg.NamedChild(0)
	}
	switch arg.Kind() {
	case "name":
		switch strings.ToUpper(text(arg, src)) {
		case "__FILE__":
			return levels - 1, true
		case "__DIR__":
			return levels, true
		}
	case "function_call_expression":
		if inner, ok := phpDirname(arg, src); ok {
			return levels + inner, true
		}
	}
	return 0, false
}
