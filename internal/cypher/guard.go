// Package cypher checks queries that people or language models have written
// before they reach Neo4j.
//
// The queries also run in a read transaction, where Neo4j itself refuses to
// change the graph or the schema. That does not keep a query from reading files
// and URLs (LOAD CSV, apoc.load), from calling procedures that run other queries
// or from administering the server, which is what this package is for.
package cypher

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"
)

// Error says why a query is refused. Line and Column start at 1, the latter
// counted in UTF-16 units like in the errors of Neo4j; they are zero if no
// position applies.
type Error struct {
	Message string
	Line    int
	Column  int
}

func (e *Error) Error() string { return e.Message }

func errorAt(query string, offset int, message string) *Error {
	before := query[:offset]
	start := strings.LastIndexByte(before, '\n') + 1
	return &Error{message, strings.Count(before, "\n") + 1, len(utf16.Encode([]rune(before[start:]))) + 1}
}

// A query must begin with one of these. All commands that administer the server
// or the schema begin with another word.
var beginnings = []string{"MATCH", "OPTIONAL", "WITH", "UNWIND", "RETURN", "CALL"}

// forbidden are the keywords of everything but reading. They are refused wherever
// Neo4j may take them for a keyword, even where it would see a variable: a
// variable of that name needs backticks.
var forbidden = map[string]string{
	"CREATE":       "changes the graph",
	"INSERT":       "changes the graph",
	"MERGE":        "changes the graph",
	"SET":          "changes the graph",
	"DELETE":       "changes the graph",
	"DETACH":       "changes the graph",
	"NODETACH":     "changes the graph",
	"REMOVE":       "changes the graph",
	"FOREACH":      "changes the graph",
	"DROP":         "changes the schema",
	"LOAD":         "reads files or web addresses",
	"USE":          "leaves the graph",
	"TRANSACTIONS": "opens transactions of its own",
	"SHOW":         "administers the server",
	"TERMINATE":    "administers the server",
	"ALTER":        "administers the server",
	"RENAME":       "administers the server",
	"GRANT":        "administers the server",
	"DENY":         "administers the server",
	"REVOKE":       "administers the server",
}

// CheckReadOnly returns the query in the form in which it may be sent to Neo4j,
// without comments, or an *Error if it does anything but read the graph.
func CheckReadOnly(query string) (string, error) {
	tokens, clean, err := tokenise(query)
	if err != nil {
		return "", err
	}
	refuse := func(t token, format string, args ...any) (string, error) {
		return "", errorAt(query, t.offset, fmt.Sprintf(format, args...))
	}
	// A semicolon at the end is only a habit.
	for len(tokens) > 0 && tokens[len(tokens)-1].text == ";" {
		tokens = tokens[:len(tokens)-1]
		clean = clean[:strings.LastIndexByte(clean, ';')]
	}
	if len(tokens) == 0 {
		return "", &Error{Message: "The query is empty."}
	}
	if first := tokens[0]; first.kind != word || !slices.Contains(beginnings, strings.ToUpper(first.text)) {
		switch strings.ToUpper(first.text) {
		case "EXPLAIN", "PROFILE", "CYPHER":
			return refuse(first, "%s is not supported here. Neo4j Browser can show the plan of a query.", strings.ToUpper(first.text))
		}
		if reason := forbidden[strings.ToUpper(first.text)]; reason != "" && first.kind == word {
			return refuse(first, "%s is not allowed: it %s, and this console only reads.", strings.ToUpper(first.text), reason)
		}
		return refuse(first, "A query must begin with MATCH, OPTIONAL MATCH, WITH, UNWIND, RETURN or CALL.")
	}
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if t.text == ";" && t.kind == symbol {
			return refuse(t, "Only one query can run at a time.")
		}
		if t.kind != word && t.kind != quoted {
			continue
		}
		if t.kind == word && isKeyword(tokens, i) {
			keyword := strings.ToUpper(t.text)
			if reason := forbidden[keyword]; reason != "" {
				return refuse(t, "%s is not allowed: it %s, and this console only reads. (If it is a name, put it in backticks.)", keyword, reason)
			}
			if keyword == "CALL" && i+1 < len(tokens) && isName(tokens[i+1]) {
				name, end := qualifiedName(tokens, i+1)
				if !allowedProcedure(name) {
					return refuse(tokens[i+1], "The procedure %s is not on the list of allowed ones.", name)
				}
				i = end - 1
				continue
			}
		}
		// A name in parts before a parenthesis is a function with a namespace. The
		// parts may be within one pair of backticks.
		name, end := qualifiedName(tokens, i)
		if strings.Contains(name, ".") && end < len(tokens) && tokens[end].text == "(" && tokens[end].kind == symbol && !allowedFunction(name) {
			return refuse(t, "The function %s is not on the list of allowed ones.", name)
		}
		i = end - 1
	}
	return clean, nil
}

// isKeyword reports whether Neo4j may take a word for a keyword. It cannot as a
// property (n.set), a key ({set: 1}), a label or type (:SET), or a variable that
// is given one ([set:CALLS]), as no keyword of a clause is next to a colon.
func isKeyword(tokens []token, i int) bool {
	is := func(i int, texts ...string) bool {
		return i >= 0 && i < len(tokens) && tokens[i].kind == symbol && slices.Contains(texts, tokens[i].text)
	}
	return !is(i-1, ".", ":") && !is(i+1, ":")
}

func isName(t token) bool { return t.kind == word || t.kind == quoted }

// qualifiedName joins the parts of a name that starts at token i, and returns the
// index of the token after it.
func qualifiedName(tokens []token, i int) (name string, end int) {
	name = tokens[i].text
	for i++; i+1 < len(tokens) && tokens[i].kind == symbol && tokens[i].text == "." && isName(tokens[i+1]); i += 2 {
		name += "." + tokens[i+1].text
	}
	return name, i
}

// Procedures that only read the graph.
var procedures = []string{
	"db.labels", "db.relationshipTypes", "db.propertyKeys",
	"db.schema.visualization", "db.schema.nodeTypeProperties", "db.schema.relTypeProperties",
	"apoc.path.expand", "apoc.path.expandConfig", "apoc.path.spanningTree", "apoc.path.subgraphAll", "apoc.path.subgraphNodes",
	"apoc.algo.aStar", "apoc.algo.aStarConfig", "apoc.algo.allSimplePaths", "apoc.algo.cover", "apoc.algo.dijkstra",
	"apoc.neighbors.athop", "apoc.neighbors.athop.count", "apoc.neighbors.byhop", "apoc.neighbors.byhop.count",
	"apoc.neighbors.tohop", "apoc.neighbors.tohop.count",
	"apoc.nodes.cycles",
	"apoc.meta.data", "apoc.meta.graph", "apoc.meta.schema", "apoc.meta.stats",
	"apoc.coll.elements", "apoc.coll.pairWithOffset", "apoc.coll.partition", "apoc.coll.split", "apoc.coll.zipToRows",
}

// Functions that only calculate, or read what they are given. A trailing dot
// stands for everything below. Neo4j's own ones
// without a namespace are all harmless and need no entry.
var functions = []string{
	"date.", "datetime.", "localdatetime.", "localtime.", "time.", "duration.", "point.", "vector.similarity.",
	"apoc.agg.", "apoc.coll.", "apoc.date.", "apoc.map.", "apoc.math.", "apoc.node.", "apoc.number.", "apoc.rel.", "apoc.temporal.", "apoc.text.",
	"apoc.convert.fromJsonList", "apoc.convert.fromJsonMap", "apoc.convert.toJson", "apoc.convert.toList", "apoc.convert.toMap",
	"apoc.convert.toSet", "apoc.convert.toSortedJsonMap",
	"apoc.path.combine", "apoc.path.create", "apoc.path.elements", "apoc.path.slice",
	"apoc.nodes.connected", "apoc.nodes.isDense", "apoc.meta.cypher.isType", "apoc.meta.cypher.type", "apoc.meta.cypher.types",
}

func allowedProcedure(name string) bool { return slices.Contains(procedures, name) }

func allowedFunction(name string) bool {
	// Neo4j ignores the case of its own functions, but not of others.
	own := strings.ToLower(name)
	return slices.ContainsFunc(functions, func(f string) bool {
		n := name
		if !strings.HasPrefix(f, "apoc.") {
			n = own
		}
		return n == f || strings.HasSuffix(f, ".") && strings.HasPrefix(n, f)
	})
}

// String returns a string literal.
func String(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`, "\r", `\r`).Replace(s) + "'"
}
