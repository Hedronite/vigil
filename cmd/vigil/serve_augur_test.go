package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// freshSimplex is a vendored Simplex document re-stamped at at, so the case is
// fresh where the listener reads it.
func freshSimplex(t *testing.T, at time.Time) string {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(vendoredDoc(t, "green")), &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	doc["generated_at"] = at.UTC().Format(time.RFC3339Nano)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return string(out)
}

// serveAugurPushFixture is a listener with a pushed Augur and a file Simplex.
// Simplex's window is long and Augur's is one second, so one run shows both a
// fresh and an aged authority.
func serveAugurPushFixture(t *testing.T, now time.Time) (configPath, readSecret, testimonySecret string) {
	t.Helper()
	addr := loopbackListen(t)
	dir := t.TempDir()
	readSecret, testimonySecret = "facet-read-token", "facet-testimony-token"
	for name, secret := range map[string]string{
		"read.token":      readSecret,
		"signal.token":    "facet-signal-token",
		"testimony.token": testimonySecret,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(secret), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("VIGIL_READ_TOKEN_FILE", filepath.Join(dir, "read.token"))
	t.Setenv("VIGIL_SIGNAL_TOKEN_FILE", filepath.Join(dir, "signal.token"))
	t.Setenv("VIGIL_TESTIMONY_TOKEN_FILE", filepath.Join(dir, "testimony.token"))
	publish(t, freshSimplex(t, now), now)
	cfg := `apiVersion: vigil.config/v0
listen: "` + addr + `"
authorities:
  - id: simplex
    path_ref: env:VIGIL_TEST_SIMPLEX
    stale_after: 600s
  - id: augur
    via: push
    stale_after: 1s
tokens:
  read_file: env:VIGIL_READ_TOKEN_FILE
  signal_file: env:VIGIL_SIGNAL_TOKEN_FILE
  testimony_file: env:VIGIL_TESTIMONY_TOKEN_FILE
`
	return writeText(t, "config.yaml", cfg), readSecret, testimonySecret
}

// postTestimony sends one document to a route and returns the status and body.
func postTestimony(t *testing.T, addr, token, source string, body []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://"+addr+"/v0/testimony/"+source, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out, readErr := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if readErr != nil || closeErr != nil {
		t.Fatalf("read the answer: %v %v", readErr, closeErr)
	}
	return resp.StatusCode, out
}

// summaryAt fetches /v0/summary and decodes it.
func summaryAt(t *testing.T, addr, token string) summary.Document {
	t.Helper()
	body, code := fetchSummary(t, addr, token)
	if code != http.StatusOK {
		t.Fatalf("summary status %d", code)
	}
	var doc summary.Document
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("decode the summary: %v", err)
	}
	return doc
}

func entryOf(t *testing.T, doc summary.Document, source string) summary.Verdict {
	t.Helper()
	for _, v := range doc.Verdicts {
		if v.Source == source {
			return v
		}
	}
	t.Fatalf("no %s verdict in %+v", source, doc.Verdicts)
	return summary.Verdict{}
}

// TestServeAugurTestimonyEndToEnd: a pushed Augur verdict reaches the summary
// with its block, ages to stale when its window closes, and leaves Simplex
// exactly where it was. A replay is answered by the store's own rules.
func TestServeAugurTestimonyEndToEnd(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	cfg, readSecret, testimonySecret := serveAugurPushFixture(t, now)
	addr := listenFromConfig(t, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan int, 1)
	go func() {
		errc <- run(ctx, []string{"serve", "--config", cfg}, io.Discard, io.Discard, liveHandlers())
	}()
	waitListen(t, addr)

	// Before any testimony: Augur is unavailable and there is no block.
	before := summaryAt(t, addr, readSecret)
	if v := entryOf(t, before, "augur"); v.State != "unavailable" || v.Severity != nil {
		t.Fatalf("augur before = %+v", v)
	}
	if before.Augur != nil {
		t.Fatalf("a block before any testimony: %s", before.Augur)
	}
	simplexBefore := entryOf(t, before, "simplex")
	if simplexBefore.State != "ok" || simplexBefore.Severity == nil || *simplexBefore.Severity != "GREEN" {
		t.Fatalf("simplex before = %+v", simplexBefore)
	}

	// A pushed verdict is accepted and shows up in the summary, entry and block.
	body := []byte(freshAugur(t, "red-escalated", now))
	if code, out := postTestimony(t, addr, testimonySecret, "augur", body); code != http.StatusAccepted {
		t.Fatalf("post: %d %s", code, out)
	}
	fresh := summaryAt(t, addr, readSecret)
	augur := entryOf(t, fresh, "augur")
	if augur.State != "ok" || augur.Severity == nil || *augur.Severity != "RED" || augur.ObservedAt == nil {
		t.Fatalf("augur after the push = %+v", augur)
	}
	var block augurdoc.Block
	if err := json.Unmarshal(fresh.Augur, &block); err != nil {
		t.Fatalf("decode the block: %v", err)
	}
	if block.APIVersion != augurdoc.BlockVersion || block.Counts.Raising.Red != 1 || len(block.Alerts) != 1 {
		t.Errorf("block = %+v", block)
	}
	if !reflect.DeepEqual(entryOf(t, fresh, "simplex"), simplexBefore) {
		t.Errorf("the push moved Simplex: %+v", entryOf(t, fresh, "simplex"))
	}

	// Its window closes: the verdict ages, the block stays, Simplex does not move.
	time.Sleep(1400 * time.Millisecond)
	later := summaryAt(t, addr, readSecret)
	stale := entryOf(t, later, "augur")
	if stale.State != "stale" || !slices.Contains(stale.Reasons, "source_stale") {
		t.Fatalf("augur after the window = %+v", stale)
	}
	if stale.Severity == nil || *stale.Severity != "RED" {
		t.Errorf("a stale verdict changed colour: %+v", stale)
	}
	if later.Augur == nil {
		t.Error("the block went away when the document aged")
	}
	if !reflect.DeepEqual(entryOf(t, later, "simplex"), simplexBefore) {
		t.Errorf("aging Augur moved Simplex: %+v", entryOf(t, later, "simplex"))
	}

	// The same body again is idempotent; an older one is refused.
	if code, out := postTestimony(t, addr, testimonySecret, "augur", body); code != http.StatusAccepted {
		t.Fatalf("replay of the same body: %d %s", code, out)
	}
	older := []byte(freshAugur(t, "red-escalated", now.Add(-time.Minute)))
	if code, out := postTestimony(t, addr, testimonySecret, "augur", older); code != http.StatusConflict {
		t.Fatalf("replay of an older body: %d %s", code, out)
	}

	cancel()
	if c := <-errc; c != 0 {
		t.Fatalf("serve exit %d", c)
	}
}
