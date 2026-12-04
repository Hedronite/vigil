package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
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

// settledServe is a serving run whose files have all been published and whose
// clock is an hour on, so that what it keeps is trusted: a summary then shows
// whether the cache notices a change by the file's identity alone.
func settledServe(t *testing.T) (paths map[string]string, kept *server.State, build func(*server.State) string) {
	t.Helper()
	dir := t.TempDir()
	paths = map[string]string{"simplex": filepath.Join(dir, "s.json"), "augur": filepath.Join(dir, "a.json"), "scry": filepath.Join(dir, "c.json")}
	for source, from := range map[string]string{
		"simplex": "simplex/green/document.json", "augur": "augur/green-watchdog-only/verdict.json", "scry": "scry/green/status.json",
	} {
		body, err := os.ReadFile(filepath.Join("..", "..", "testdata", filepath.FromSlash(from)))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(paths[source], body, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(paths[source], generated, generated); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("VIGIL_TEST_SIMPLEX", paths["simplex"])
	t.Setenv("VIGIL_TEST_AUGUR", paths["augur"])
	t.Setenv("VIGIL_TEST_SCRY", paths["scry"])
	cfg, err := loadSummaryConfig(Invocation{ConfigPath: writeText(t, "config.yaml", aliasConfig)})
	if err != nil {
		t.Fatal(err)
	}
	kept = server.NewState()
	kept.Clock = func() time.Time { return time.Now().Add(time.Hour) }
	now := generated.Add(30 * time.Second)
	build = func(st *server.State) string {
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
	return paths, kept, build
}

// sourceState is the state of one source row.
func sourceState(t *testing.T, document, id string) string {
	t.Helper()
	var doc struct {
		Sources []struct{ ID, State string }
	}
	if err := json.Unmarshal([]byte(document), &doc); err != nil {
		t.Fatal(err)
	}
	for _, row := range doc.Sources {
		if row.ID == id {
			return row.State
		}
	}
	t.Fatalf("no %s row", id)
	return ""
}

// TestServeSeesAFileItMayNoLongerRead: a permission change touches nothing but
// the change time, and a serving run answers as a run with no memory does.
func TestServeSeesAFileItMayNoLongerRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of any mode")
	}
	for _, source := range []string{"simplex", "augur", "scry"} {
		t.Run(source, func(t *testing.T) {
			paths, kept, build := settledServe(t)
			before := build(kept)
			if sourceState(t, before, source) == "unavailable" {
				t.Fatalf("unavailable before the change: %s", before)
			}
			if err := os.Chmod(paths[source], 0); err != nil {
				t.Fatal(err)
			}
			got := build(kept)
			if sourceState(t, got, source) != "unavailable" || got != build(server.NewState()) {
				t.Fatalf("after chmod 000:\n%s", got)
			}
			if err := os.Chmod(paths[source], 0o600); err != nil {
				t.Fatal(err)
			}
			if again := build(kept); again != before {
				t.Fatalf("readable again:\n%s\nwant\n%s", again, before)
			}
		})
	}
}

// TestServeSeesARewriteThatRestoresTheTime: a document rewritten in place at
// the same size, with its modification time put back as touch -r, cp -p and
// rsync -t do, is the one served next.
func TestServeSeesARewriteThatRestoresTheTime(t *testing.T) {
	for _, source := range []string{"simplex", "augur", "scry"} {
		t.Run(source, func(t *testing.T) {
			paths, kept, build := settledServe(t)
			before := build(kept)
			body, err := os.ReadFile(paths[source])
			if err != nil {
				t.Fatal(err)
			}
			stamp := regexp.MustCompile(`("generated_at":\s*"[0-9T:-]{17})[0-9]{2}`)
			rewritten := stamp.ReplaceAll(body, []byte("${1}09"))
			if len(rewritten) != len(body) || bytes.Equal(rewritten, body) {
				t.Fatalf("the rewrite must change the bytes and keep the size")
			}
			if err := os.WriteFile(paths[source], rewritten, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(paths[source], generated, generated); err != nil {
				t.Fatal(err)
			}
			got := build(kept)
			if got == before || got != build(server.NewState()) {
				t.Fatalf("after the rewrite:\n%s\nbefore\n%s", got, before)
			}
		})
	}
}
