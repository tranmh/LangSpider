package ingest

import (
	"context"
	"errors"
	"sync"

	"langspider/internal/repo"
)

// ErrBusy is returned while a repo is being ingested or deleted.
var ErrBusy = errors.New("repo is busy: an ingest or delete is in progress")

// Manager runs ingests in the background, at most one per repo.
type Manager struct {
	ctx     context.Context // cancels running ingests
	store   Store
	dataDir string
	wg      sync.WaitGroup

	mu   sync.Mutex
	busy map[string]bool // being ingested or deleted
	jobs map[string]*job // running and last finished ingest, by repo id
}

type job struct {
	state   Event
	changed chan struct{} // closed when state is replaced
}

func NewManager(ctx context.Context, store Store, dataDir string) *Manager {
	return &Manager{ctx: ctx, store: store, dataDir: dataDir, busy: map[string]bool{}, jobs: map[string]*job{}}
}

// Start begins ingesting a URL or path and returns the repo id. With ErrBusy
// the id is valid too; any other error means the source is invalid.
func (m *Manager) Start(source string) (string, error) {
	src, err := repo.ParseSource(source)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy[src.ID] {
		return src.ID, ErrBusy
	}
	m.busy[src.ID] = true
	m.jobs[src.ID] = &job{state: Event{Phase: PhaseClone}, changed: make(chan struct{})}
	m.wg.Go(func() {
		summary, err := Run(m.ctx, m.store, m.dataDir, src, func(e Event) { m.update(src.ID, e) })
		if err != nil {
			m.update(src.ID, Event{Phase: PhaseError, Error: err.Error()})
		} else {
			m.update(src.ID, Event{Phase: PhaseDone, Summary: summary})
		}
	})
	return src.ID, nil
}

func (m *Manager) update(id string, e Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[id]
	j.state = e
	close(j.changed)
	j.changed = make(chan struct{})
	if e.Terminal() {
		delete(m.busy, id)
	}
}

// State returns the state of the running or last ingest of a repo and a
// channel that is closed when the state changes. ok is false if there was no
// ingest since the process started.
func (m *Manager) State(id string) (e Event, changed <-chan struct{}, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[id]
	if j == nil {
		return Event{}, nil, false
	}
	return j.state, j.changed, true
}

// Delete removes a repo's graph and cached clone. It reports whether the repo
// existed.
func (m *Manager) Delete(ctx context.Context, id string) (bool, error) {
	if !repo.ValidID(id) {
		return false, nil
	}
	m.mu.Lock()
	if m.busy[id] {
		m.mu.Unlock()
		return false, ErrBusy
	}
	m.busy[id] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.busy, id)
	}()

	found, err := m.store.DeleteRepo(ctx, id)
	if err != nil {
		return false, err
	}
	m.mu.Lock()
	delete(m.jobs, id)
	m.mu.Unlock()
	return found, repo.RemoveClone(m.dataDir, id)
}

// Wait blocks until all ingests have ended. Cancel the manager's context first.
func (m *Manager) Wait() { m.wg.Wait() }
