// Package extract parses source files into per-file facts.
package extract

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"langspider/internal/lang"
)

// Files parses the given files concurrently and returns their facts in the
// same order. Paths without a registered language are not allowed. A file that
// cannot be read or parsed yields facts with Err set; the returned error is
// only ever the context's. progress, if not nil, is called from the calling
// goroutine after each file.
func Files(ctx context.Context, paths []string, read func(path string) ([]byte, error), progress func(done, total int)) ([]lang.FileFacts, error) {
	facts := make([]lang.FileFacts, len(paths))
	cppOnly := onlyCPP(paths)
	jobs := make(chan int)
	done := make(chan struct{})

	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), len(paths)) {
		wg.Go(func() {
			w := newWorker(cppOnly)
			defer w.close()
			for i := range jobs {
				facts[i] = w.file(paths[i], read)
				done <- struct{}{}
			}
		})
	}
	go func() {
		defer close(jobs)
		for i := range paths {
			select {
			case jobs <- i:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(done)
	}()

	n := 0
	for range done {
		n++
		if progress != nil {
			progress(n, len(paths))
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return facts, nil
}

// worker holds the tree-sitter objects of one goroutine: neither parsers nor
// query cursors may be shared. Compiled queries are kept per worker as well,
// which costs little and avoids relying on them being read-only.
type worker struct {
	parser  *sitter.Parser
	cursor  *sitter.QueryCursor
	queries map[*sitter.Language]*sitter.Query
	cppOnly bool // see lang.ForHeader
}

func newWorker(cppOnly bool) *worker {
	return &worker{
		parser:  sitter.NewParser(),
		cursor:  sitter.NewQueryCursor(),
		queries: map[*sitter.Language]*sitter.Query{},
		cppOnly: cppOnly,
	}
}

func (w *worker) close() {
	w.parser.Close()
	w.cursor.Close()
	for _, q := range w.queries {
		q.Close()
	}
}

func (w *worker) file(path string, read func(string) ([]byte, error)) (facts lang.FileFacts) {
	l := lang.ForPath(path)
	facts = lang.FileFacts{Path: path, Language: l.Name()}
	// Repos are untrusted input; an extractor bug must not take the server down.
	defer func() {
		if r := recover(); r != nil {
			facts.Err = fmt.Sprintf("extractor panic: %v", r)
		}
	}()

	src, err := read(path)
	if err != nil {
		facts.Err = err.Error()
		return facts
	}
	facts.LOC = countLines(src)
	if lang.Ext(path) == ".h" {
		l = lang.ForHeader(src, w.cppOnly)
		facts.Language = l.Name()
	}

	grammar := l.Grammar(lang.Ext(path))
	query, err := w.query(l, grammar)
	if err != nil {
		facts.Err = err.Error()
		return facts
	}
	if err := w.parser.SetLanguage(grammar); err != nil {
		facts.Err = err.Error()
		return facts
	}
	if p, ok := l.(lang.Preparer); ok {
		src = p.Prepare(src)
	}
	tree := w.parser.Parse(src, nil)
	if tree == nil {
		facts.Err = "parse failed"
		return facts
	}
	defer tree.Close()

	root := tree.RootNode()
	if n := firstError(root); n != nil {
		facts.Err = fmt.Sprintf("syntax error at line %d", n.StartPosition().Row+1)
	}
	if query == nil {
		l.Visit("", root, src, &facts)
		lang.Code(l, root, src, &facts)
		return facts
	}
	names := query.CaptureNames()
	matches := w.cursor.Matches(query, root, src)
	for m := matches.Next(); m != nil; m = matches.Next() {
		for _, c := range m.Captures {
			if name := names[c.Index]; !strings.HasPrefix(name, "_") {
				l.Visit(name, &c.Node, src, &facts)
			}
		}
	}
	lang.Code(l, root, src, &facts)
	return facts
}

// query returns the compiled query of a language, or nil if it has none.
func (w *worker) query(l lang.Language, grammar *sitter.Language) (*sitter.Query, error) {
	if q := w.queries[grammar]; q != nil {
		return q, nil
	}
	if l.Query() == "" {
		return nil, nil
	}
	q, qerr := sitter.NewQuery(grammar, l.Query())
	if qerr != nil {
		return nil, fmt.Errorf("compile %s query: %s", l.Name(), qerr.Message)
	}
	w.queries[grammar] = q
	return q, nil
}

// firstError returns the first innermost syntax error, or nil.
func firstError(n *sitter.Node) *sitter.Node {
	if !n.HasError() {
		return nil
	}
	for i := range n.ChildCount() {
		if e := firstError(n.Child(i)); e != nil {
			return e
		}
	}
	return n
}

// onlyCPP reports whether there are C++ but no C sources, headers aside.
func onlyCPP(paths []string) bool {
	cpp := false
	for _, p := range paths {
		if ext := lang.Ext(p); ext == ".c" {
			return false
		} else if l := lang.ForPath(p); l != nil && l.Name() == "cpp" {
			cpp = true
		}
	}
	return cpp
}

func countLines(src []byte) int {
	n := bytes.Count(src, []byte{'\n'})
	if len(src) > 0 && src[len(src)-1] != '\n' {
		n++
	}
	return n
}
