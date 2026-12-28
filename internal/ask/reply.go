package ask

import (
	"encoding/json"
	"errors"
	"strings"
)

// reply is what the model has to answer; see the prompt.
type reply struct {
	Title       string `json:"title,omitempty"`
	Kind        string `json:"kind,omitempty"` // graph, table or number
	Cypher      string `json:"cypher,omitempty"`
	Explanation string `json:"explanation,omitempty"`
	// About are the things that the question names, if it is about these alone.
	About []subject `json:"about,omitempty"`
	// Builtin is a question of the catalogue that answers instead of Cypher.
	Builtin *Builtin `json:"builtin,omitempty"`
	Clarify string   `json:"clarify,omitempty"`
	Cannot  string   `json:"cannot,omitempty"`
}

func (r *reply) valid() bool {
	return r.Cypher != "" || r.Builtin != nil || r.Clarify != "" || r.Cannot != ""
}

var errNoReply = errors.New("the reply has no JSON object with builtin, cypher, clarify or cannot")

// parseReply finds the JSON object in the text of a model, which may be in a code
// fence or between sentences.
func parseReply(text string) (*reply, error) {
	for i := strings.IndexByte(text, '{'); i >= 0; {
		for _, candidate := range []string{text[i:], escapeBreaks(text[i:])} {
			var r reply
			if json.NewDecoder(strings.NewReader(candidate)).Decode(&r) != nil {
				continue
			}
			r.Cypher, r.Clarify, r.Cannot = strings.TrimSpace(r.Cypher), strings.TrimSpace(r.Clarify), strings.TrimSpace(r.Cannot)
			if r.Kind != "graph" && r.Kind != "number" {
				r.Kind = "table"
			}
			if r.valid() {
				return &r, nil
			}
		}
		next := strings.IndexByte(text[i+1:], '{')
		if next < 0 {
			break
		}
		i += 1 + next
	}
	return nil, errNoReply
}

// escapeBreaks escapes line breaks and tabs within strings, which JSON does not
// allow and models sometimes write.
func escapeBreaks(s string) string {
	var b strings.Builder
	inside := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case inside && c == '\\' && i+1 < len(s):
			b.WriteByte(c)
			i++
			b.WriteByte(s[i])
		case inside && c == '\n':
			b.WriteString(`\n`)
		case inside && c == '\r':
			b.WriteString(`\r`)
		case inside && c == '\t':
			b.WriteString(`\t`)
		default:
			if c == '"' {
				inside = !inside
			}
			b.WriteByte(c)
		}
	}
	return b.String()
}
