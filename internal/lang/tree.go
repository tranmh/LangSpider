package lang

import (
	"bytes"
	"iter"
	"slices"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// coder is implemented by languages whose definitions and calls are extracted.
type coder interface {
	// code adds the definitions, calls and variables of a file to facts.
	code(root *syn, src []byte, facts *FileFacts)
}

// Code extracts the definitions and calls of a file, after its imports.
func Code(l Language, root *sitter.Node, src []byte, facts *FileFacts) {
	if c, ok := l.(coder); ok {
		c.code(copyTree(root, src), src, facts)
	}
}

// syn is a node of a syntax tree copied to Go memory. Looking at a tree-sitter
// node costs a cgo call for every property, too much for all nodes of a file
// several times over.
type syn struct {
	kind   string
	field  string // in the parent
	named  bool
	start  int // byte offsets
	end    int
	line   int // 1-based
	parent *syn
	first  *syn
	next   *syn
}

func copyTree(root *sitter.Node, src []byte) *syn {
	cursor := root.Walk()
	defer cursor.Close()
	kinds := map[uint16]string{}
	fields := map[uint16]string{}
	var newlines []int
	for i, b := range src {
		if b == '\n' {
			newlines = append(newlines, i)
		}
	}
	var slab []syn
	read := func(parent *syn) *syn {
		if len(slab) == 0 {
			slab = make([]syn, 512)
		}
		s := &slab[0]
		slab = slab[1:]
		n := cursor.Node()
		id := n.KindId()
		kind, ok := kinds[id]
		if !ok {
			kind = n.Kind()
			kinds[id] = kind
		}
		field := ""
		if f := cursor.FieldId(); f != 0 {
			if field, ok = fields[f]; !ok {
				field = cursor.FieldName()
				fields[f] = field
			}
		}
		start, end := n.ByteRange()
		before, _ := slices.BinarySearch(newlines, int(start))
		*s = syn{kind: kind, field: field, named: n.IsNamed(), start: int(start), end: int(end), line: before + 1, parent: parent}
		return s
	}
	top := read(nil)
	for at := top; ; {
		if cursor.GotoFirstChild() {
			at.first = read(at)
			at = at.first
			continue
		}
		for !cursor.GotoNextSibling() {
			if at = at.parent; at == nil || !cursor.GotoParent() {
				return top
			}
		}
		at.next = read(at.parent)
		at = at.next
	}
}

// children iterates over the named children.
func (n *syn) children() iter.Seq[*syn] {
	return func(yield func(*syn) bool) {
		if n == nil {
			return
		}
		for c := n.first; c != nil; c = c.next {
			if c.named && !yield(c) {
				return
			}
		}
	}
}

// child returns the child in a field, or nil. n may be nil.
func (n *syn) child(field string) *syn {
	if n != nil {
		for c := n.first; c != nil; c = c.next {
			if c.field == field {
				return c
			}
		}
	}
	return nil
}

// find returns the first child of one of the kinds, or nil. n may be nil.
func (n *syn) find(kinds ...string) *syn {
	if n != nil {
		for c := n.first; c != nil; c = c.next {
			if slices.Contains(kinds, c.kind) {
				return c
			}
		}
	}
	return nil
}

// at returns the i-th named child other than comments, or nil.
func (n *syn) at(i int) *syn {
	for c := range n.children() {
		if c.kind == "comment" {
			continue
		}
		if i == 0 {
			return c
		}
		i--
	}
	return nil
}

func (n *syn) is(kinds ...string) bool { return n != nil && slices.Contains(kinds, n.kind) }

// builder collects the facts about the code of one file. The languages embed it.
type builder struct {
	src   []byte
	facts *FileFacts
	def   int // index of the current definition, -1 for none
	// end is the last line of the innermost block.
	end int
}

func newBuilder(root *syn, src []byte, facts *FileFacts) builder {
	b := builder{src: src, facts: facts, def: -1}
	b.end = b.lastLine(root)
	return b
}

func (b *builder) text(n *syn) string {
	if n == nil {
		return ""
	}
	return strings.ToValidUTF8(string(b.src[n.start:n.end]), "\uFFFD")
}

func (b *builder) lastLine(n *syn) int {
	return n.line + bytes.Count(b.src[n.start:n.end], []byte{'\n'})
}

// current returns the current definition, or nil at the top level.
func (b *builder) current() *Definition {
	if b.def < 0 {
		return nil
	}
	return &b.facts.Definitions[b.def]
}

// enclosing returns the innermost definition around the current position that
// is a type, or that is a function, as an index or -1.
func (b *builder) enclosing(function bool) int {
	for i := b.def; i >= 0; i = b.facts.Definitions[i].Parent {
		if b.facts.Definitions[i].Kind.IsFunction() == function {
			return i
		}
	}
	return -1
}

// define adds a definition that spans n and returns its index. The qualified
// name defaults to the names of the definitions around it, joined by separator.
func (b *builder) define(n *syn, d Definition, separator string) int {
	d.Parent = b.def
	d.StartLine, d.EndLine = n.line, b.lastLine(n)
	d.StartCol = n.start - bytes.LastIndexByte(b.src[:n.start], '\n')
	outer := b.current()
	if d.QualifiedName == "" {
		d.QualifiedName = d.Name
		if outer != nil {
			d.QualifiedName = outer.QualifiedName + separator + d.Name
		}
	}
	if outer != nil && !outer.Kind.IsFunction() && d.Owner == "" {
		d.Owner = outer.QualifiedName
	}
	b.facts.Definitions = append(b.facts.Definitions, d)
	return len(b.facts.Definitions) - 1
}

// within runs f with another current definition, which ends at line end.
func (b *builder) within(def int, f func()) {
	outer, end := b.def, b.end
	b.def, b.end = def, b.facts.Definitions[def].EndLine
	f()
	b.def, b.end = outer, end
}

// block runs f for the inside of n, to which the variables in it are confined.
func (b *builder) block(n *syn, f func()) {
	end := b.end
	b.end = b.lastLine(n)
	f()
	b.end = end
}

func (b *builder) declare(name *syn, t *Type, init *Expr) {
	b.declareIn(b.def, name, t, init)
}

func (b *builder) declareIn(scope int, name *syn, t *Type, init *Expr) {
	if name == nil {
		return
	}
	if s := b.text(name); s != "_" && s != "" {
		b.facts.Variables = append(b.facts.Variables, Variable{
			Name: s, Scope: scope, Line: name.line, EndLine: b.end, Type: t, Init: init,
		})
	}
}

// call records a call site. A nil receiver is unknown if there is one at all.
func (b *builder) call(name *syn, hasReceiver bool, receiver *Expr, args int) {
	b.facts.Calls = append(b.facts.Calls, Call{
		Name: b.text(name), Receiver: receiver, Dynamic: hasReceiver && receiver == nil,
		Args: args, Line: name.line, Caller: b.caller(),
	})
}

// create records the construction of a value.
func (b *builder) create(n *syn, t *Type, args int) {
	if t != nil && t.Name != "" {
		b.facts.Calls = append(b.facts.Calls, Call{Name: t.Name, New: true, Type: t, Args: args, Line: n.line, Caller: b.caller()})
	}
}

// caller attributes code in the body of a type to the function around the type,
// or to the file.
func (b *builder) caller() int { return b.enclosing(true) }

// result records the first returned expression of the current function.
func (b *builder) result(e *Expr) {
	if d := b.current(); d != nil && d.Result == nil && d.Type == nil {
		d.Result = e
	}
}

func name(s string) *Expr               { return &Expr{Kind: ExprName, Name: s} }
func member(x *Expr, name string) *Expr { return over(ExprMember, x, name) }

// over wraps x, keeping unknown expressions unknown.
func over(kind ExprKind, x *Expr, name string) *Expr {
	if x == nil {
		return nil
	}
	return &Expr{Kind: kind, X: x, Name: name}
}

func value(t *Type) *Expr {
	if t == nil {
		return nil
	}
	return &Expr{Kind: ExprValue, Type: t}
}

var literal = &Expr{Kind: ExprLiteral}

func (t *Type) String() string {
	if t == nil {
		return ""
	}
	s := t.Name
	if len(t.Args) > 0 {
		var args []string
		for _, a := range t.Args {
			args = append(args, a.String())
		}
		s += "<" + strings.Join(args, ",") + ">"
	}
	return s
}

func (e *Expr) String() string {
	if e == nil {
		return "?"
	}
	switch e.Kind {
	case ExprName:
		return e.Name
	case ExprMember:
		return e.X.String() + "." + e.Name
	case ExprCall:
		return e.X.String() + "()"
	case ExprIndex:
		return e.X.String() + "[]"
	case ExprAwait:
		return "await " + e.X.String()
	case ExprThis:
		return "this"
	case ExprSuper:
		return "super"
	case ExprType:
		return e.Type.String()
	case ExprValue:
		return "(" + e.Type.String() + ")"
	}
	return "literal"
}
