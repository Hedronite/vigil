package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/server"
)

// TestServeSeesAReplacedFile: a serving run keeps what it made of each file,
// and a document published over it by rename, or removed, shows in the next
// summary exactly as a run with no memory of it would show it.
func TestServeSeesAReplacedFile(t *testing.T) {
	dir := t.TempDir()
	paths := map[string]string{"simplex": filepath.Join(dir, "s.json"), "augur": filepath.Join(dir, "a.json"), "scry": filepath.Join(dir, "c.json")}
	t.Setenv("VIGIL_TEST_SIMPLEX", paths["simplex"])
	t.Setenv("VIGIL_TEST_AUGUR", paths["augur"])
	t.Setenv("VIGIL_TEST_SCRY", paths["scry"])
	inv := Invocation{ConfigPath: writeText(t, "config.yaml", aliasConfig)}
	cfg, err := loadSummaryConfig(inv)
	if err != nil {
		t.Fatal(err)
	}
	publishTo := func(source, from string) {
		body, err := os.ReadFile(filepath.Join("..", "..", "testdata", filepath.FromSlash(from)))
		if err != nil {
			body = []byte(from)
		}
		next := paths[source] + ".next"
		if err := os.WriteFile(next, body, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(next, generated, generated); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(next, paths[source]); err != nil {
			t.Fatal(err)
		}
	}
	kept := server.NewState()
	now := generated.Add(30 * time.Second)
	build := func(st *server.State) string {
		t.Helper()
		doc, err := serveSummary(context.Background(), cfg, st, server.NewTestimonyStore(), now, now)
		if err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	steps := []map[string]string{
		{"simplex": "simplex/green/document.json", "augur": "augur/green-watchdog-only/verdict.json", "scry": "scry/green/status.json"},
		{"simplex": "simplex/blind/document.json", "augur": "augur/red-escalated/verdict.json", "scry": "scry/red/status.json"},
		{"simplex": "not a document", "augur": "{}", "scry": "[]"},
		{"simplex": "simplex/green/document.json", "augur": "augur/green-watchdog-only/verdict.json", "scry": "scry/green/status.json"},
	}
	previous := ""
	for i, step := range steps {
		for source, from := range step {
			publishTo(source, from)
		}
		got := build(kept)
		if again := build(kept); again != got {
			t.Fatalf("step %d: a second read differs:\n%s\n%s", i, got, again)
		}
		if fresh := build(server.NewState()); got != fresh || got == previous {
			t.Fatalf("step %d:\n%s\nwant\n%s", i, got, fresh)
		}
		previous = got
	}
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if got, fresh := build(kept), build(server.NewState()); got != fresh {
		t.Fatalf("removed:\n%s\nwant\n%s", got, fresh)
	}
}
