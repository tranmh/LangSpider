package ingest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"langspider/internal/graph"
)

// fakeStore blocks in ReplaceRepo until release is closed or ctx is cancelled.
type fakeStore struct {
	release  chan struct{}
	err      error
	snapshot graph.Snapshot
}

func (s *fakeStore) ReplaceRepo(ctx context.Context, snap graph.Snapshot, progress func(done, total int)) error {
	select {
	case <-s.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	s.snapshot = snap
	return s.err
}

func (s *fakeStore) DeleteRepo(context.Context, string) (bool, error) { return true, nil }

// follow collects phases until the terminal event.
func follow(t *testing.T, m *Manager, id string) ([]Phase, Event) {
	t.Helper()
	var phases []Phase
	for {
		e, changed, ok := m.State(id)
		if !ok {
			t.Fatal("no state")
		}
		phases = append(phases, e.Phase)
		if e.Terminal() {
			return phases, e
		}
		<-changed
	}
}

func TestManager(t *testing.T) {
	store := &fakeStore{release: make(chan struct{})}
	m := NewManager(t.Context(), store, t.TempDir())

	if _, err := m.Start("-x"); err == nil || errors.Is(err, ErrBusy) {
		t.Errorf("invalid source: %v", err)
	}
	id, err := m.Start("../../testdata/js")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := m.Start("../../testdata/js"); again != id || !errors.Is(err, ErrBusy) {
		t.Errorf("second start: %q, %v", again, err)
	}
	if _, err := m.Delete(t.Context(), id); !errors.Is(err, ErrBusy) {
		t.Errorf("delete while running: %v", err)
	}
	close(store.release)
	phases, last := follow(t, m, id)
	if last.Phase != PhaseDone || last.Summary == nil {
		t.Fatalf("got %v, %+v", phases, last)
	}
	s := last.Summary
	if s.Files["typescript"] != 11 || s.Files["javascript"] != 5 || s.ImportEdges != 23 || s.Unresolved != 3 || s.AssetImports != 2 {
		t.Errorf("summary %+v", s)
	}
	if s.Imports != s.InternalImports+s.ExternalImports+s.AssetImports+s.Unresolved {
		t.Errorf("import counts do not add up: %+v", s)
	}
	if len(store.snapshot.Files) != 16 || len(store.snapshot.Imports) != 23 || store.snapshot.Repo.ID != id {
		t.Errorf("snapshot has %d files, %d imports, id %q", len(store.snapshot.Files), len(store.snapshot.Imports), store.snapshot.Repo.ID)
	}

	if s.Packages != 6 || s.ExternalPackages != 3 || s.Manifests != 3 || len(store.snapshot.Uses) == 0 ||
		len(store.snapshot.Dependencies) != s.PackageEdges || store.snapshot.Files[0].Package.Name == "" {
		t.Errorf("packages: %+v, %+v", s, store.snapshot.Packages)
	}

	if s.Functions == 0 || len(store.snapshot.Functions) != s.Functions || len(store.snapshot.Types) != s.Types ||
		len(store.snapshot.Calls) != s.CallEdges.Exact+s.CallEdges.Import+s.CallEdges.Name || len(store.snapshot.Calls) == 0 {
		t.Errorf("calls: %+v, %+v", s, store.snapshot.Calls)
	}

	// A late client still sees the terminal state, and the repo is free again.
	if phases, _ := follow(t, m, id); !slices.Equal(phases, []Phase{PhaseDone}) {
		t.Errorf("late phases: %v", phases)
	}
	store.err = errors.New("db down")
	if _, err := m.Start("../../testdata/js"); err != nil {
		t.Fatal(err)
	}
	if _, last := follow(t, m, id); last.Phase != PhaseError || last.Error != "db down" {
		t.Errorf("got %+v", last)
	}
	if found, err := m.Delete(t.Context(), id); !found || err != nil {
		t.Errorf("delete: %v, %v", found, err)
	}
	if _, _, ok := m.State(id); ok {
		t.Error("state survives delete")
	}
	if found, err := m.Delete(t.Context(), "../x"); found || err != nil {
		t.Errorf("delete of an invalid id: %v, %v", found, err)
	}
}

func TestManagerShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	m := NewManager(ctx, &fakeStore{release: make(chan struct{})}, t.TempDir())
	id, err := m.Start("../../testdata/go")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	m.Wait()
	if e, _, _ := m.State(id); e.Phase != PhaseError {
		t.Errorf("got %+v", e)
	}
}
