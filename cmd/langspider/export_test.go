package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestExport analyses a small C project without a database and checks the JSON that export writes.
func TestExport(t *testing.T) {
	out := filepath.Join(t.TempDir(), "graph.json")
	cfg := config{dataDir: t.TempDir()}
	src, err := filepath.Abs(filepath.Join("..", "..", "testdata", "calls", "c"))
	if err != nil {
		t.Fatal(err)
	}
	if err := runExport(cfg, src, out); err != nil {
		t.Fatalf("export: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var got exportFile
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Format != exportFormat {
		t.Errorf("format = %q, want %q", got.Format, exportFormat)
	}
	if got.Summary == nil || got.Summary.Files["c"] == 0 {
		t.Errorf("summary counts no C files: %+v", got.Summary)
	}
	if len(got.Snapshot.Files) == 0 || len(got.Snapshot.Functions) == 0 {
		t.Fatalf("snapshot has %d files and %d functions, want some of each", len(got.Snapshot.Files), len(got.Snapshot.Functions))
	}
	if len(got.Snapshot.Calls) == 0 {
		t.Errorf("snapshot has no calls")
	}
	ids := map[string]bool{}
	for _, f := range got.Snapshot.Functions {
		ids[f.ID] = true
	}
	for _, c := range got.Snapshot.Calls {
		if !ids[c.Caller] || !ids[c.Callee] {
			t.Errorf("call %s -> %s names a function that is not in the snapshot", c.Caller, c.Callee)
		}
	}
}
