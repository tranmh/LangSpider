package cypher

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

type tokenKind int

const (
	word   tokenKind = iota // an identifier or keyword without quotes
	quoted                  // an identifier in backticks, text without them
	param                   // $name
	literal
	symbol // one character, or ".."
)

type token struct {
	kind   tokenKind
	text   string
	offset int // in bytes
}

// tokenise splits a query the way Neo4j does, or fails where that is in doubt.
// It also returns the query with its comments blanked out, so that nothing can
// hide in a comment that ends elsewhere for Neo4j.
func tokenise(query string) (tokens []token, clean string, err error) {
	if !utf8.ValidString(query) {
		return nil, "", &Error{Message: "The query is not valid UTF-8."}
	}
	var out strings.Builder
	written := 0 // bytes of the query that are in out
	blank := func(from, to int) {
		out.WriteString(query[written:from])
		writeBlank(&out, query[from:to])
		written = to
	}
	fail := func(offset int, format string, args ...any) ([]token, string, error) {
		return nil, "", errorAt(query, offset, fmt.Sprintf(format, args...))
	}
	// Neo4j replaces \uXXXX everywhere before it splits a query into tokens, so
	// an escape can close a string or spell a keyword.
	for i := 0; i+1 < len(query); i++ {
		if query[i] == '\\' && (query[i+1] == 'u' || query[i+1] == 'U') {
			return fail(i, `Unicode escapes (\u…) are not allowed. Type the character itself.`)
		}
	}
	add := func(kind tokenKind, from, to int) {
		tokens = append(tokens, token{kind, query[from:to], from})
	}
	for i := 0; i < len(query); {
		c := query[i]
		next := byte(0)
		if i+1 < len(query) {
			next = query[i+1]
		}
		start := i
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '/' && next == '/':
			for i < len(query) && query[i] != '\n' && query[i] != '\r' {
				i++
			}
			blank(start, i)
		case c == '/' && next == '*':
			end := strings.Index(query[i+2:], "*/")
			if end < 0 {
				return fail(i, "The comment does not end.")
			}
			i += 2 + end + 2
			blank(start, i)
		case c == '\'' || c == '"':
			for i++; i < len(query) && query[i] != c; i++ {
				if query[i] == '\\' {
					i++
				}
			}
			if i >= len(query) {
				return fail(start, "The string does not end.")
			}
			i++
			add(literal, start, i)
		case c == '`':
			name, end, ok := backticked(query, i)
			if !ok {
				return fail(start, "The name in backticks does not end.")
			}
			i = end
			tokens = append(tokens, token{quoted, name, start})
		case c == '$':
			i++
			if next == '`' {
				_, end, ok := backticked(query, i)
				if !ok {
					return fail(start, "The name in backticks does not end.")
				}
				i = end
			} else {
				for i < len(query) && isWordByte(query[i]) {
					i++
				}
			}
			add(param, start, i)
		case isDigit(c) || c == '.' && isDigit(next):
			i = number(query, i)
			add(literal, start, i)
		case isWordByte(c):
			for i < len(query) && isWordByte(query[i]) {
				i++
			}
			add(word, start, i)
		case c == '.' && next == '.':
			i += 2
			add(symbol, start, i)
		case c >= utf8.RuneSelf || c < ' ' || c == 0x7f:
			// Neo4j takes several of these for white space or for part of a name.
			return fail(i, "Special characters are only allowed in strings, comments and names in backticks.")
		default:
			i++
			add(symbol, start, i)
		}
	}
	out.WriteString(query[written:])
	return tokens, out.String(), nil
}

// writeBlank writes a space for every UTF-16 unit of a comment, as Neo4j counts
// in those, so that the positions in its errors stay right.
func writeBlank(b *strings.Builder, comment string) {
	for _, r := range comment {
		switch {
		case r == '\n' || r == '\r':
			b.WriteRune(r)
		case r > 0xffff:
			b.WriteString("  ")
		default:
			b.WriteByte(' ')
		}
	}
}

func backticked(query string, i int) (name string, end int, ok bool) {
	var b strings.Builder
	for i++; i < len(query); i++ {
		if query[i] != '`' {
			b.WriteByte(query[i])
			continue
		}
		if i+1 < len(query) && query[i+1] == '`' {
			b.WriteByte('`')
			i++
			continue
		}
		return b.String(), i + 1, true
	}
	return "", 0, false
}

// number returns the end of a number. It takes "1.SET" for a number followed by
// a keyword: whether Neo4j does or not, the keyword is then seen.
func number(query string, i int) int {
	at := func(i int) byte {
		if i < len(query) {
			return query[i]
		}
		return 0
	}
	digits := func() {
		for isDigit(at(i)) || at(i) == '_' {
			i++
		}
	}
	if at(i) == '0' && (at(i+1)|0x20 == 'x' || at(i+1)|0x20 == 'o') {
		i += 2
		for isDigit(at(i)) || at(i) == '_' || at(i)|0x20 >= 'a' && at(i)|0x20 <= 'f' {
			i++
		}
		return i
	}
	digits()
	if at(i) == '.' && at(i+1) != '.' {
		i++
		digits()
	}
	if at(i)|0x20 == 'e' {
		j := i + 1
		if at(j) == '-' || at(j) == '+' {
			j++
		}
		if isDigit(at(j)) {
			i = j
			digits()
		}
	}
	return i
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isWordByte(c byte) bool {
	return isDigit(c) || c == '_' || c|0x20 >= 'a' && c|0x20 <= 'z'
}
