package ask

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"langspider/internal/graph"
	"langspider/internal/questions"
)

// DB is what answering needs from the database. *graph.Client implements it.
type DB interface {
	questions.DB
	ReadSchema(ctx context.Context) (*graph.Schema, error)
	RepoStats(ctx context.Context, repo string) (*graph.Stats, error)
	NodesByID(ctx context.Context, repo string, ids []string, minConfidence string) ([]graph.Node, error)
	Search(ctx context.Context, repo, kind, text string, limit int) ([]graph.Node, error)
}

const (
	maxConcurrent = 3 // questions at a time
	maxAttempts   = 2
	schemaMaxAge  = 5 * time.Minute

	maxQuestion     = 4000 // bytes, like the following
	maxHistory      = 6    // turns
	maxHistoryQuery = 3000
	maxHistoryText  = 600

	maxSummaryRows = 40
	maxSummaryCell = 300
	maxSummaryData = 8000
	maxSummary     = 1200
)

// Service answers questions.
type Service struct {
	db        DB
	providers []Provider // the default one first
	limits    graph.QueryLimits
	slots     chan struct{}

	mu         sync.Mutex
	schema     *graph.Schema
	schemaRead time.Time
}

// NewService returns a service with the given providers, of which one is the
// default.
func NewService(db DB, limits graph.QueryLimits, standard string, providers ...Provider) (*Service, error) {
	i := slices.IndexFunc(providers, func(p Provider) bool { return p.ID() == standard })
	if i < 0 {
		var ids []string
		for _, p := range providers {
			ids = append(ids, p.ID())
		}
		return nil, fmt.Errorf("there is no provider %q, only %s", standard, strings.Join(ids, ", "))
	}
	sorted := append([]Provider{providers[i]}, slices.Delete(slices.Clone(providers), i, i+1)...)
	return &Service{db: db, providers: sorted, limits: limits, slots: make(chan struct{}, maxConcurrent)}, nil
}

// ProviderInfo describes a provider for the user interface.
type ProviderInfo struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"` // why it is not
	Hint      string `json:"hint,omitempty"`
	Model     string `json:"model"` // empty if the provider decides
	Default   bool   `json:"default"`
}

// Providers lists all providers, the default one first.
func (s *Service) Providers() []ProviderInfo {
	infos := make([]ProviderInfo, len(s.providers))
	for i, p := range s.providers {
		infos[i] = ProviderInfo{ID: p.ID(), Label: p.Label(), Available: true, Model: p.Model(), Default: i == 0}
		if err := p.Available(); err != nil {
			infos[i].Available, infos[i].Reason, infos[i].Hint = false, err.Message, err.Hint
		}
	}
	return infos
}

// Request is a question about a repo.
type Request struct {
	Repo     string  `json:"repo"`
	Question string  `json:"question"`
	Provider string  `json:"provider"` // empty for the default one
	History  []Turn  `json:"history"`  // oldest first
	Context  Context `json:"context"`
	// Summarise asks for an answer in words, for which the model gets the first
	// rows of the result. Missing means yes.
	Summarise *bool `json:"summarise"`
}

// Turn is an earlier question with what came of it.
type Turn struct {
	Question string   `json:"question"`
	Cypher   string   `json:"cypher,omitempty"`
	Builtin  *Builtin `json:"builtin,omitempty"`
	Result   string   `json:"result,omitempty"` // a short description, or the answer in words
}

// Context is what the user has on the screen.
type Context struct {
	View     string `json:"view"`     // files, packages or calls
	Selected string `json:"selected"` // a node id
}

// Phases of an answer.
const (
	PhaseThinking    = "thinking"
	PhaseQuerying    = "querying"
	PhaseCorrecting  = "correcting" // the first query did not work
	PhaseSummarising = "summarising"
)

// Result has either a query or a built-in question with its result, or Clarify, or
// Cannot.
type Result struct {
	Clarify string `json:"clarify,omitempty"` // a question back
	// Candidates are what the user may have meant, if Clarify asks which.
	Candidates []Candidate `json:"candidates,omitempty"`
	Cannot     string      `json:"cannot,omitempty"` // why there is no answer

	Title       string `json:"title,omitempty"`
	Kind        string `json:"kind,omitempty"` // graph, table or number
	Cypher      string `json:"cypher,omitempty"`
	Explanation string `json:"explanation,omitempty"`
	*graph.QueryResult
	// Builtin is set if a question of the catalogue has the answer. Cypher is then
	// what that question shows as its query, and may be only a part of the answer.
	Builtin   *Builtin             `json:"builtin,omitempty"`
	Charts    []questions.Chart    `json:"charts,omitempty"`
	Highlight *questions.Highlight `json:"highlight,omitempty"`
	statement string               // the answer of the built-in question in words
	totalRows int                  // more than Rows if they were cut off

	Summary string `json:"summary,omitempty"`
	// Corrected is what was wrong with the first query, if there were two.
	Corrected string `json:"corrected,omitempty"`
	Attempts  int    `json:"attempts"`

	Provider string `json:"provider"`
	Model    string `json:"model"`
	MS       int64  `json:"ms"`
	Usage    Usage  `json:"usage"`
}

// Ask answers a question and reports the phases in which it is. What goes wrong
// is an *Error, an error of the database or that of the context.
func (s *Service) Ask(ctx context.Context, r Request, progress func(phase string)) (*Result, error) {
	question := strings.TrimSpace(r.Question)
	switch {
	case r.Repo == "":
		return nil, errorf(CodeInvalid, "", "repo is missing")
	case question == "":
		return nil, errorf(CodeInvalid, "", "question is missing")
	case len(question) > maxQuestion:
		return nil, errorf(CodeInvalid, "", "The question is too long; %d characters are allowed.", maxQuestion)
	}
	provider := s.providers[0]
	if r.Provider != "" {
		i := slices.IndexFunc(s.providers, func(p Provider) bool { return p.ID() == r.Provider })
		if i < 0 {
			return nil, errorf(CodeInvalid, "", "there is no provider %q", r.Provider)
		}
		provider = s.providers[i]
	}
	if err := provider.Available(); err != nil {
		return nil, err
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return nil, errorf(CodeBusy, "Try again in a moment.", "LangSpider is answering %d other questions.", maxConcurrent)
	}

	start := time.Now()
	progress(PhaseThinking)
	schema, err := s.readSchema(ctx)
	if err != nil {
		return nil, err
	}
	message, err := s.questionMessage(ctx, r, question)
	if err != nil {
		return nil, err
	}
	result := &Result{Provider: provider.ID()}
	if err := s.answer(ctx, provider, schema, r.Repo, question, message, result, progress); err != nil {
		return nil, err
	}
	result.Summary = result.statement
	// The rest of a result that was cut off could change the answer, unless a
	// built-in question has already given it.
	if result.QueryResult != nil && (!result.Stats.Truncated || result.statement != "") && (r.Summarise == nil || *r.Summarise) {
		progress(PhaseSummarising)
		if err := summarise(ctx, provider, question, result); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			log.Printf("summarise: %v", err) // the result is there and good without
		}
	}
	result.MS = time.Since(start).Milliseconds()
	return result, nil
}

// answer has the model write a query and runs it, twice if the first one does not
// work.
func (s *Service) answer(ctx context.Context, provider Provider, schema *graph.Schema, repo, question, message string, result *Result, progress func(string)) error {
	system := systemPrompt(schema)
	messages := []Message{{Text: message}}
	var last string // query
	var previous *Result
	for result.Attempts = 1; ; result.Attempts++ {
		answer, err := provider.Generate(ctx, system, messages)
		if err != nil {
			if previous != nil && ctx.Err() == nil { // better than nothing
				previous.Usage = result.Usage
				*result = *previous
				return nil
			}
			return err
		}
		result.Usage.add(answer.Usage)
		// Nothing of the first try, which is in previous.
		*result = Result{Provider: result.Provider, Model: answer.Model, Usage: result.Usage, Attempts: result.Attempts, Corrected: result.Corrected}
		parsed, err := parseReply(answer.Text)
		problem := ""
		if err != nil {
			problem = "Your reply could not be read: " + err.Error() + "."
		} else {
			if parsed.Builtin == nil && (parsed.Clarify != "" || parsed.Cannot != "") {
				result.Clarify, result.Cannot = parsed.Clarify, parsed.Cannot
				if result.Clarify != "" {
					result.Cannot = ""
				}
				return nil
			}
			last = parsed.Cypher
			progress(PhaseQuerying)
			var found *graph.QueryResult
			if parsed.Builtin != nil {
				last = ""
				var done bool
				if done, problem, err = s.runBuiltin(ctx, repo, question, parsed, result); err != nil || done {
					return err
				}
			} else if result.Clarify, result.Candidates, err = s.disambiguate(ctx, repo, question, parsed.About); err != nil || result.Clarify != "" {
				return err
			} else if found, problem, err = s.run(ctx, repo, parsed.Cypher); err != nil {
				return err
			}
			if found != nil {
				result.Title, result.Kind, result.Cypher, result.Explanation = parsed.Title, parsed.Kind, parsed.Cypher, parsed.Explanation
				result.QueryResult, result.totalRows = found, len(found.Rows)
				unknown := []string{}
				if hollow(found) {
					unknown = unknownNames(parsed.Cypher, schema)
				}
				if len(unknown) == 0 || result.Attempts == maxAttempts {
					return nil
				}
				problem = "The query ran, but found nothing in at least one column, probably because of names that do not exist. " + strings.Join(unknown, " ")
				kept := *result
				previous = &kept
			}
		}
		if result.Attempts == maxAttempts {
			if previous != nil {
				attempts, usage := result.Attempts, result.Usage
				*result = *previous
				result.Attempts, result.Usage = attempts, usage
				return nil
			}
			hint := "Put the question in other words."
			if last != "" {
				hint = "Put the question in other words, or open the query in the console and correct it."
			}
			return &Error{Code: CodeQuery, Message: "The model did not find a way to answer that works. " + problem, Hint: hint, Cypher: last, Attempts: result.Attempts}
		}
		result.Corrected = problem
		progress(PhaseCorrecting)
		messages = append(messages, Message{Assistant: true, Text: answer.Text},
			Message{Text: "That did not work.\n<problem>\n" + data(problem) + "\n</problem>\nReply again with one complete JSON object. Correct it, or answer in another way."})
	}
}

// run runs a query of the model. What is wrong with the query itself is a problem
// that the model can solve.
func (s *Service) run(ctx context.Context, repo, query string) (found *graph.QueryResult, problem string, err error) {
	if problem := unscoped(query); problem != "" {
		return nil, problem, nil
	}
	found, err = s.db.RunReadOnly(ctx, repo, query, nil, s.limits)
	var wrong *graph.QueryError
	if errors.As(err, &wrong) {
		if wrong.Line > 0 {
			return nil, fmt.Sprintf("Line %d, column %d: %s", wrong.Line, wrong.Column, wrong.Message), nil
		}
		return nil, wrong.Message, nil
	}
	return found, "", err
}

func (s *Service) readSchema(ctx context.Context) (*graph.Schema, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.schema == nil || time.Since(s.schemaRead) > schemaMaxAge {
		fresh, err := s.db.ReadSchema(ctx)
		if err != nil {
			return nil, err
		}
		s.schema, s.schemaRead = fresh, time.Now()
	}
	return s.schema, nil
}

// questionMessage collects what the model has to know for this question.
func (s *Service) questionMessage(ctx context.Context, r Request, question string) (string, error) {
	stats, err := s.db.RepoStats(ctx, r.Repo)
	if err != nil {
		return "", err
	}
	const packagesQuery = `MATCH (r:Repo {id: $repo})
RETURN r.name AS name, COLLECT {
  MATCH (p:Package {repo: $repo, kind: 'internal'}) RETURN p.name ORDER BY p.files DESC, p.name LIMIT 12
} AS packages`
	found, err := s.db.RunReadOnly(ctx, r.Repo, packagesQuery, nil, s.limits)
	if err != nil {
		return "", err
	}
	var name string
	var packages []string
	if len(found.Rows) == 1 && len(found.Rows[0]) == 2 {
		name, _ = found.Rows[0][0].(string)
		list, _ := found.Rows[0][1].([]any)
		for _, p := range list {
			packages = append(packages, fmt.Sprint(p))
		}
	}
	var selected *graph.Node
	if graph.ValidNodeID(r.Context.Selected) {
		nodes, err := s.db.NodesByID(ctx, r.Repo, []string{r.Context.Selected}, "")
		if err != nil {
			return "", err
		}
		if len(nodes) == 1 {
			selected = &nodes[0]
		}
	}
	history := slices.Clone(r.History[max(0, len(r.History)-maxHistory):])
	for i, t := range history {
		history[i] = Turn{Question: clip(t.Question, maxHistoryText), Cypher: clip(t.Cypher, maxHistoryQuery), Result: clip(t.Result, maxHistoryText)}
		if t.Builtin != nil && len(data(t.Builtin)) <= maxHistoryText {
			history[i].Builtin, history[i].Cypher = t.Builtin, "" // which would only distract
		}
	}
	return questionMessage(factsOf(name, packages, stats), r.Context.View, selected, history, question), nil
}
