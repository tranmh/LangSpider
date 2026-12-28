// Package questions answers the built-in questions about the dependencies of a
// repo. Most work alike on the graphs of files, packages and calls.
package questions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"langspider/internal/graph"
)

// DB is what the questions need from the database. *graph.Client implements it.
type DB interface {
	ReadLinks(ctx context.Context, repo string, filter graph.LinkFilter) (*graph.Links, error)
	Subgraph(ctx context.Context, repo string, ids []string, minConfidence string) (*graph.Graph, error)
	ExternalPackages(ctx context.Context, repo string, builtin bool) ([]graph.PackageUsage, error)
	ReadEntryHints(ctx context.Context, repo string) (*graph.EntryHints, error)
	CurrentID(ctx context.Context, repo, id string) (string, error)
	RunReadOnly(ctx context.Context, repo, query string, params map[string]any, limits graph.QueryLimits) (*graph.QueryResult, error)
}

// Question is an entry of the catalogue.
type Question struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Group       string `json:"group"`
	// Views are the graphs that it is about: files, packages or calls. If there are
	// several, the parameter "on" selects one.
	Views  []string `json:"views"`
	Params []Param  `json:"params"`

	run func(ctx context.Context, q *query) (*Result, error)
}

// Param is a parameter of a question. The values of a node are node ids.
type Param struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Type  string `json:"type"` // node, int, enum or bool
	// Default is missing for nodes, which are always required.
	Default any      `json:"default,omitempty"`
	Options []Option `json:"options,omitempty"` // of an enum
	Min     int      `json:"min"`               // of an int
	Max     int      `json:"max,omitempty"`
	Zero    string   `json:"zero,omitempty"` // what an int of 0 means
	// Views says for which values of "on" the parameter applies; for others it is
	// ignored. Empty means all.
	Views []string `json:"views,omitempty"`
}

type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Result is an answer. Rows hold values like those of a graph.QueryResult.
type Result struct {
	Summary   string   `json:"summary"`
	Columns   []string `json:"columns"`
	Rows      [][]any  `json:"rows"`
	TotalRows int      `json:"totalRows"` // more than Rows if there were too many
	Charts    []Chart  `json:"charts"`
	// Graph is what to show on the canvas, null if there is nothing.
	Graph     *graph.Graph `json:"graph"`
	Highlight Highlight    `json:"highlight"`
	// Cypher answers the question as well, or shows where the answer comes from. It
	// needs only $repo.
	Cypher string `json:"cypher"`
	// Moved has the new ids of functions that are elsewhere in their file by now
	// than the parameters say, by parameter; see graph.Client.CurrentID.
	Moved map[string]string `json:"moved,omitempty"`
	MS    int64             `json:"ms"`
}

// Highlight says how to draw the graph of a result.
type Highlight struct {
	Groups  []string       `json:"groups"`  // labels
	Ordered bool           `json:"ordered"` // the groups are steps of a scale, after the first
	GroupOf map[string]int `json:"groupOf"` // by node id
	Path    []string       `json:"path"`    // ids of edges to emphasise
	Root    string         `json:"root,omitempty"`
	Chain   []string       `json:"chain,omitempty"` // node ids to lay out one after the other
}

// Chart is a small bar chart of one series.
type Chart struct {
	Title string `json:"title"`
	// Ordered categories, like levels, are drawn as columns and others as bars.
	Ordered bool   `json:"ordered"`
	Axis    string `json:"axis"` // what the labels are
	Unit    string `json:"unit"` // what is counted, in the plural
	Bars    []Bar  `json:"bars"`
}

type Bar struct {
	Label string `json:"label"`
	Value int    `json:"value"`
}

const (
	maxRows  = 1000
	maxShown = 1000 // nodes on the canvas
)

// ParamError is an invalid parameter.
type ParamError struct{ Message string }

func (e *ParamError) Error() string { return e.Message }

// ErrUnknown is returned for a question that does not exist.
var ErrUnknown = fmt.Errorf("unknown question")

// Catalogue lists all questions, those of a group together.
func Catalogue() []Question { return catalogue }

// NodeParams returns the parameters of a question that take a node, with the kind
// of node that they need for the given ones: file, package or function.
func NodeParams(id string, params map[string]any) (map[string]string, error) {
	i := slices.IndexFunc(catalogue, func(q Question) bool { return q.ID == id })
	if i < 0 {
		return nil, ErrUnknown
	}
	on := catalogue[i].Views[0]
	if given, ok := params["on"].(string); ok && slices.Contains(catalogue[i].Views, given) {
		on = given
	}
	nodes := map[string]string{}
	for _, p := range catalogue[i].Params {
		if p.Type == "node" {
			nodes[p.Name] = kinds[on].node
		}
	}
	return nodes, nil
}

// Run answers a question.
func Run(ctx context.Context, db DB, id, repo string, params map[string]any) (*Result, error) {
	i := slices.IndexFunc(catalogue, func(q Question) bool { return q.ID == id })
	if i < 0 {
		return nil, ErrUnknown
	}
	values, err := catalogue[i].parse(params)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	q := &query{db: db, repo: repo, params: values, kind: kinds[values["on"].(string)]}
	r, err := catalogue[i].run(ctx, q)
	if errors.Is(err, graph.ErrNodeNotFound) && q.calls() {
		var moved map[string]string
		if moved, err = q.follow(ctx, catalogue[i].Params); err != nil {
			return nil, err
		}
		if r, err = catalogue[i].run(ctx, q); err == nil {
			r.Moved = moved
		}
	}
	if err != nil {
		return nil, err
	}
	r.TotalRows = max(r.TotalRows, len(r.Rows))
	if len(r.Rows) > maxRows {
		r.Rows = r.Rows[:maxRows]
	}
	if r.Rows == nil {
		r.Rows = [][]any{}
	}
	if r.Charts == nil {
		r.Charts = []Chart{}
	}
	if r.Graph != nil && len(r.Graph.Nodes) == 0 {
		r.Graph = nil
	}
	r.MS = time.Since(start).Milliseconds()
	return r, nil
}

// follow replaces the ids of functions that moved in the parameters, and returns
// the new ones.
func (q *query) follow(ctx context.Context, params []Param) (map[string]string, error) {
	moved := map[string]string{}
	for _, p := range params {
		id, _ := q.params[p.Name].(string)
		if p.Type != "node" {
			continue
		}
		current, err := q.db.CurrentID(ctx, q.repo, id)
		if err != nil {
			return nil, err
		}
		if current != id {
			q.params[p.Name] = current
			moved[p.Name] = current
		}
	}
	return moved, nil
}

// parse checks the parameters and fills in the defaults. The result has "on"
// even if the question has a single view.
func (q *Question) parse(params map[string]any) (map[string]any, error) {
	for name := range params {
		if !slices.ContainsFunc(q.Params, func(p Param) bool { return p.Name == name }) {
			return nil, &ParamError{fmt.Sprintf("%s has no parameter %q", q.ID, name)}
		}
	}
	values := map[string]any{"on": q.Views[0]}
	for _, p := range q.Params { // "on" is the first one
		if on := values["on"].(string); len(p.Views) > 0 && !slices.Contains(p.Views, on) {
			values[p.Name] = p.Default
			continue
		}
		v, given := params[p.Name]
		if v == nil || v == "" {
			given = false
		}
		if !given {
			if p.Type == "node" {
				return nil, &ParamError{fmt.Sprintf("%s: choose a %s", p.Label, kinds[values["on"].(string)].noun)}
			}
			values[p.Name] = p.Default
			continue
		}
		v, err := p.parse(v, values["on"].(string))
		if err != nil {
			return nil, err
		}
		values[p.Name] = v
	}
	return values, nil
}

func (p *Param) parse(v any, on string) (any, error) {
	switch p.Type {
	case "bool":
		if b, ok := v.(bool); ok {
			return b, nil
		}
		return nil, &ParamError{p.Name + " must be true or false"}
	case "int":
		n := -1
		switch v := v.(type) {
		case json.Number:
			if i, err := v.Int64(); err == nil {
				n = int(i)
			}
		case float64:
			if v == float64(int(v)) {
				n = int(v)
			}
		case int:
			n = v
		}
		if n < p.Min || n > p.Max {
			return nil, &ParamError{fmt.Sprintf("%s must be a whole number from %d to %d", p.Name, p.Min, p.Max)}
		}
		return n, nil
	case "enum":
		s, _ := v.(string)
		var names []string
		for _, o := range p.Options {
			if o.Value == s {
				return s, nil
			}
			names = append(names, o.Value)
		}
		return nil, &ParamError{fmt.Sprintf("%s must be one of %s", p.Name, strings.Join(names, ", "))}
	default: // node
		s, _ := v.(string)
		if kind := kinds[on]; !graph.ValidNodeID(s) || !strings.HasPrefix(s, kind.node+":") {
			return nil, &ParamError{fmt.Sprintf("%s must be the id of a %s", p.Name, kind.noun)}
		}
		return s, nil
	}
}
