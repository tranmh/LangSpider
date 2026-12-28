// Package ask answers questions in plain language: a Claude model writes a query,
// which runs under the same restrictions as those that users type.
package ask

import (
	"context"
	"fmt"
	"strings"
)

// Provider is a way to reach a model.
type Provider interface {
	ID() string
	Label() string
	Model() string // the configured one; empty if the provider decides
	// Available returns nil if the provider can be used, as far as that can be told
	// without a request.
	Available() *Error
	// Generate returns the answer of the model to the last message, which is from
	// the user. What goes wrong is an *Error, or the error of the context if that
	// was cancelled.
	Generate(ctx context.Context, system string, messages []Message) (*Reply, error)
}

// Message is a turn in a conversation with a model. The user begins, and the
// turns alternate.
type Message struct {
	Assistant bool // it is from the model
	Text      string
}

type Reply struct {
	Text  string
	Model string // that answered
	Usage Usage
}

// Usage is what requests to a model took.
type Usage struct {
	InputTokens  int64 `json:"inputTokens"` // including cached ones
	OutputTokens int64 `json:"outputTokens"`
	// CostUSD is at the prices of the API, as reported by the claude CLI. With a
	// subscription nobody pays it.
	CostUSD float64 `json:"costUSD,omitempty"`
}

func (u *Usage) add(v Usage) {
	u.InputTokens += v.InputTokens
	u.OutputTokens += v.OutputTokens
	u.CostUSD += v.CostUSD
}

// Codes of an Error.
const (
	CodeInvalid     = "invalid"     // the request
	CodeBusy        = "busy"        // too many questions at once
	CodeUnavailable = "unavailable" // the provider is not set up
	CodeLogin       = "login"       // no or wrong credentials
	CodeModel       = "model"       // there is no such model
	CodeLimit       = "limit"       // the rate or usage limit
	CodeTimeout     = "timeout"
	CodeDeclined    = "declined" // the model did not want to answer
	CodeProvider    = "provider" // anything else about the provider
	CodeQuery       = "query"    // the model wrote no query that works
)

// Error says what went wrong and what to do about it, in words for the user. It
// never holds credentials.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"error"`
	Hint    string `json:"hint,omitempty"`
	// Only with CodeQuery, if there was a query.
	Cypher   string `json:"cypher,omitempty"`
	Attempts int    `json:"attempts,omitempty"`
}

func (e *Error) Error() string { return e.Message }

func errorf(code, hint, format string, args ...any) *Error {
	return &Error{Code: code, Hint: hint, Message: fmt.Sprintf(format, args...)}
}

// clip shortens a text to at most max bytes.
func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return strings.ToValidUTF8(s[:max], "") + "…"
}
