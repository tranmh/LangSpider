package cypher

import (
	"slices"
	"strings"
)

// Names are those that a query uses, for a comparison with the schema: Neo4j
// takes a property that does not exist for null and never finds an unknown label.
type Names struct {
	Patterns []Pattern
	Accesses []Access
	Params   []string // without the $
}

// Pattern is a node or relationship in a pattern that says what it is, like
// (f:File {path: $x}).
type Pattern struct {
	Variable     string // may be empty
	Relationship bool
	Names        []string // labels or types
	Keys         []string // of the map
}

// Access is a property of a variable, like f.path.
type Access struct{ Variable, Property string }

// ReadNames finds the names in a query. It is no parser, and leaves out what it
// does not recognise. A variable that a query gives a new meaning with AS has no
// pattern.
func ReadNames(query string) (*Names, error) {
	tokens, _, err := tokenise(query)
	if err != nil {
		return nil, err
	}
	is := func(i int, text string) bool {
		return i >= 0 && i < len(tokens) && tokens[i].kind == symbol && tokens[i].text == text
	}
	name := func(i int) bool { return i < len(tokens) && isName(tokens[i]) }
	names := &Names{}
	renamed := map[string]bool{}
	for i, t := range tokens {
		switch {
		case t.kind == param:
			if p := strings.Trim(t.text, "$`"); !slices.Contains(names.Params, p) {
				names.Params = append(names.Params, p)
			}
		case t.kind == word && strings.EqualFold(t.text, "AS") && name(i+1):
			renamed[tokens[i+1].text] = true
		case is(i, "(") || is(i, "["):
			p := Pattern{Relationship: t.text == "["}
			at := i + 1
			if name(at) {
				p.Variable = tokens[at].text
				at++
			}
			if !is(at, ":") {
				continue
			}
			for at++; at < len(tokens); at++ {
				if name(at) {
					p.Names = append(p.Names, tokens[at].text)
				} else if !is(at, ":") && !is(at, "|") && !is(at, "&") {
					break
				}
				if name(at) && name(at+1) { // [e:CALLS WHERE …]
					at++
					break
				}
			}
			if is(at, "{") {
				depth := 0
				for ; at < len(tokens); at++ {
					switch {
					case is(at, "{"), is(at, "("), is(at, "["):
						depth++
					case is(at, "}"), is(at, ")"), is(at, "]"):
						depth--
					case depth == 1 && name(at) && is(at+1, ":") && (is(at-1, "{") || is(at-1, ",")):
						p.Keys = append(p.Keys, tokens[at].text)
					}
					if depth == 0 {
						break
					}
				}
			}
			if len(p.Names) > 0 {
				names.Patterns = append(names.Patterns, p)
			}
		case isName(t) && !is(i-1, ".") && is(i+1, ".") && name(i+2) && !is(i+3, ".") && !is(i+3, "("):
			names.Accesses = append(names.Accesses, Access{t.text, tokens[i+2].text})
		}
	}
	names.Patterns = slices.DeleteFunc(names.Patterns, func(p Pattern) bool { return renamed[p.Variable] })
	return names, nil
}

// Procedures and Functions are the namespaced ones that CheckReadOnly allows. A
// trailing dot stands for everything below.
func Procedures() []string { return slices.Clone(procedures) }
func Functions() []string  { return slices.Clone(functions) }
