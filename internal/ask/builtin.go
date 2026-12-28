package ask

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"langspider/internal/graph"
	"langspider/internal/questions"
)

// Builtin is a question of the catalogue with its parameters. The model names
// nodes in its own way; in a Result they are ids.
type Builtin struct {
	ID     string         `json:"id"`
	Title  string         `json:"title,omitempty"` // only in a Result
	Params map[string]any `json:"params"`
}

// subject is something that a question names.
type subject struct {
	Kind string `json:"kind"` // file, package, function or type
	Name string `json:"name"` // see find
}

// Candidate is one of several things with the name that the user gave.
type Candidate struct {
	ID       string `json:"id"` // of the node
	Label    string `json:"label"`
	Question string `json:"question"` // the one of the user, but unambiguous
}

const (
	maxMatches    = 200
	maxCandidates = 8
	maxSimilar    = 5
)

var functionID = regexp.MustCompile(`#.+@\d+:\d+$`)

// runBuiltin answers with a question of the catalogue. It is done if result has
// the answer, or a question back because a name stands for several nodes. A
// problem is for the model to solve.
func (s *Service) runBuiltin(ctx context.Context, repo, question string, r *reply, result *Result) (done bool, problem string, err error) {
	id := r.Builtin.ID
	kinds, err := questions.NodeParams(id, r.Builtin.Params)
	if err != nil {
		var ids []string
		for _, q := range questions.Catalogue() {
			ids = append(ids, q.ID)
		}
		return false, fmt.Sprintf("There is no built-in question %q, only %s.", id, strings.Join(ids, ", ")), nil
	}
	params := maps.Clone(r.Builtin.Params)
	explanation := r.Explanation
	for _, name := range slices.Sorted(maps.Keys(kinds)) {
		text, _ := params[name].(string)
		if text == "" || strings.HasPrefix(text, kinds[name]+":") && graph.ValidNodeID(text) {
			continue // questions.Run says if it is missing or does not exist
		}
		if kinds[name] == "function" && functionID.MatchString(text) { // as in the database
			params[name] = "function:" + text
			continue
		}
		about := subject{Kind: kinds[name], Name: text}
		found, err := s.find(ctx, repo, about)
		if err != nil {
			return false, "", err
		}
		switch len(found) {
		case 0:
			similar, err := s.db.Search(ctx, repo, about.Kind, bareName(about), maxSimilar)
			if err != nil {
				return false, "", err
			}
			problem := fmt.Sprintf("There is no %s %q.", about.Kind, text)
			var names []string
			for _, n := range similar {
				names = append(names, reference(n.Kind, n.Path, n.QualifiedName, n.Label))
			}
			if len(names) > 0 {
				problem += " Similar ones are " + strings.Join(names, ", ") + "."
			}
			return false, problem, nil
		case 1:
			params[name] = found[0].nodes[0].ID
			if n := len(found[0].nodes); n > 1 && about.Kind == "function" { // overloads
				explanation = strings.TrimSpace(fmt.Sprintf("%s There are %d of %s; this is about the one in line %v.",
					explanation, n, found[0].reference, found[0].nodes[0].Props["startLine"]))
			}
		default:
			result.Clarify, result.Candidates = whichOne(question, about, found)
			return true, "", nil
		}
	}
	answer, err := questions.Run(ctx, s.db, id, repo, params)
	var invalid *questions.ParamError
	var failed *graph.QueryError
	switch {
	case errors.As(err, &invalid):
		return false, invalid.Message + ".", nil
	case errors.As(err, &failed):
		return false, failed.Message, nil
	case errors.Is(err, graph.ErrNodeNotFound):
		return false, "One of the nodes does not exist.", nil
	case err != nil:
		return false, "", err
	}
	i := slices.IndexFunc(questions.Catalogue(), func(q questions.Question) bool { return q.ID == id })
	result.Builtin = &Builtin{ID: id, Title: questions.Catalogue()[i].Title, Params: params}
	if params == nil {
		result.Builtin.Params = map[string]any{}
	}
	result.Title, result.Explanation, result.Cypher = r.Title, explanation, answer.Cypher
	if result.Title == "" {
		result.Title = result.Builtin.Title
	}
	result.statement, result.totalRows = answer.Summary, answer.TotalRows
	result.Charts, result.Highlight = answer.Charts, &answer.Highlight
	result.Kind = "graph"
	if answer.Graph == nil {
		result.Kind, answer.Graph = "table", &graph.Graph{Nodes: []graph.Node{}, Edges: []graph.Edge{}}
	}
	result.QueryResult = &graph.QueryResult{Columns: answer.Columns, Rows: answer.Rows, Graph: answer.Graph,
		Stats: graph.QueryStats{Rows: len(answer.Rows), Truncated: answer.TotalRows > len(answer.Rows), MS: answer.MS}}
	return true, "", nil
}

// disambiguate asks back if a question is about one thing, but several have its
// name. Things that are not found are left to the query.
func (s *Service) disambiguate(ctx context.Context, repo, question string, about []subject) (clarify string, candidates []Candidate, err error) {
	for _, a := range about[:min(len(about), 4)] {
		found, err := s.find(ctx, repo, a)
		if err != nil {
			return "", nil, err
		}
		if len(found) > 1 {
			clarify, candidates = whichOne(question, a, found)
			return clarify, candidates, nil
		}
	}
	return "", nil, nil
}

// match is a thing with its nodes: overloads of a function count as one.
type match struct {
	reference string
	nodes     []graph.NodeValue
}

// lookups find nodes by the last part of their names.
var lookups = map[string]string{
	"file":     `MATCH (n:File {repo: $repo}) WHERE n.path = $name OR n.path ENDS WITH '/' + $name RETURN n ORDER BY size(n.path), n.path`,
	"package":  `MATCH (n:Package {repo: $repo}) WHERE n.name = $name OR any(s IN ['/', '.', '\\', '::'] WHERE n.name ENDS WITH s + $name) RETURN n ORDER BY size(n.name), n.name`,
	"function": `MATCH (n:Function {repo: $repo}) WHERE n.kind <> 'module' AND (n.name = $name OR n.qualifiedName = $name OR any(s IN ['.', '::', '\\'] WHERE n.qualifiedName ENDS WITH s + $name)) RETURN n ORDER BY COUNT { (n)<-[:CALLS]-() } DESC, n.id`,
	"type":     `MATCH (n:Type {repo: $repo}) WHERE n.name = $name OR n.qualifiedName = $name OR any(s IN ['.', '::', '\\'] WHERE n.qualifiedName ENDS WITH s + $name) RETURN n ORDER BY COUNT { (n)<--() } DESC, n.id`,
}

// find returns what a name stands for. A file can be given by the end of its path,
// "./x.c" being the one in the root; functions and types by the end of their
// qualified name, also as "path#name". A complete name only stands for itself.
func (s *Service) find(ctx context.Context, repo string, a subject) ([]match, error) {
	query, ok := lookups[a.Kind]
	if !ok || a.Name == "" {
		return nil, nil
	}
	file, name := splitName(a)
	r, err := s.db.RunReadOnly(ctx, repo, query+fmt.Sprintf(" LIMIT %d", maxMatches), map[string]any{"name": strings.TrimPrefix(name, "./")}, s.limits)
	if err != nil {
		return nil, err
	}
	var nodes []graph.NodeValue
	for _, row := range r.Rows {
		if n, ok := row[0].(graph.NodeValue); ok {
			nodes = append(nodes, n)
		}
	}
	prop := func(n graph.NodeValue, key string) string { v, _ := n.Props[key].(string); return v }
	if file != "" {
		nodes = slices.DeleteFunc(nodes, func(n graph.NodeValue) bool {
			return prop(n, "file") != file && !strings.HasSuffix(prop(n, "file"), "/"+file)
		})
		nodes = prefer(nodes, func(n graph.NodeValue) bool { return prop(n, "file") == file })
	}
	switch a.Kind {
	case "file":
		if strings.Contains(name, "/") {
			nodes = prefer(nodes, func(n graph.NodeValue) bool { return prop(n, "path") == strings.TrimPrefix(name, "./") })
		}
	case "package":
		nodes = prefer(nodes, func(n graph.NodeValue) bool { return prop(n, "name") == name })
	default:
		if file != "" || strings.ContainsAny(name, `.:\`) {
			nodes = prefer(nodes, func(n graph.NodeValue) bool { return prop(n, "qualifiedName") == name })
		}
	}
	var found []match
	for _, n := range nodes {
		ref := reference(a.Kind, prop(n, "path")+prop(n, "file"), prop(n, "qualifiedName"), prop(n, "name"))
		if i := slices.IndexFunc(found, func(m match) bool { return m.reference == ref }); i >= 0 {
			found[i].nodes = append(found[i].nodes, n)
		} else {
			found = append(found, match{ref, []graph.NodeValue{n}})
		}
	}
	return found, nil
}

// splitName takes "path#name" apart.
func splitName(a subject) (file, name string) {
	if a.Kind == "function" || a.Kind == "type" {
		if i := strings.LastIndexByte(a.Name, '#'); i >= 0 {
			return strings.TrimPrefix(a.Name[:i], "./"), a.Name[i+1:]
		}
	}
	return "", a.Name
}

// bareName is the last part of a name, to search for.
func bareName(a subject) string {
	_, name := splitName(a)
	if a.Kind == "package" {
		return name
	}
	separators := `.:\`
	if a.Kind == "file" {
		separators = "/"
	}
	return name[strings.LastIndexAny(name, separators)+1:]
}

// prefer returns the nodes that are wanted, or all if there are none.
func prefer(nodes []graph.NodeValue, wanted func(graph.NodeValue) bool) []graph.NodeValue {
	if some := slices.DeleteFunc(slices.Clone(nodes), func(n graph.NodeValue) bool { return !wanted(n) }); len(some) > 0 {
		return some
	}
	return nodes
}

// reference is a name that find takes for one thing only.
func reference(kind, path, qualifiedName, name string) string {
	switch kind {
	case "file":
		if !strings.Contains(path, "/") {
			return "./" + path
		}
		return path
	case "package":
		return name
	}
	return path + "#" + qualifiedName
}

// whichOne asks which of several things is meant.
func whichOne(question string, a subject, found []match) (string, []Candidate) {
	clarify := fmt.Sprintf("There are %d %ss named %s. Which one do you mean?", len(found), a.Kind, a.Name)
	if len(found) > maxCandidates {
		clarify = fmt.Sprintf("There are at least %d %ss named %s. Which one do you mean? These are the first %d; you can also ask with the full name of another.",
			len(found), a.Kind, a.Name, maxCandidates)
	}
	var candidates []Candidate
	for _, m := range found[:min(len(found), maxCandidates)] {
		candidates = append(candidates, Candidate{ID: m.nodes[0].ID, Label: m.reference, Question: replaceName(question, a.Name, m.reference)})
	}
	return clarify, candidates
}

// replaceName puts a full name in the place of a short one in a question.
func replaceName(question, name, full string) string {
	at := regexp.MustCompile(`(?i)(^|[^\w/.:#\\])` + regexp.QuoteMeta(name) + `($|[^\w/])`).FindStringSubmatchIndex(question)
	if at == nil {
		return question + " (" + full + ")"
	}
	return question[:at[3]] + full + question[at[4]:]
}
