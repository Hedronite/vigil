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
	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/server"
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
// Simplex's window is long and Augur's is one second, so one run shows a
// current document and an aged one side by side.
func serveAugurPushFixture(t *testing.T, now time.Time) (configPath, readSecret, testimonySecret string) {
	t.Helper()
	addr := loopbackListen(t)
	dir := t.TempDir()
	readSecret, testimonySecret = floored("facet-read-token"), floored("facet-testimony-token")
	for name, secret := range map[string]string{
		"read.token":      readSecret,
		"signal.token":    floored("facet-signal-token"),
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

// startServe runs the listener with its clock pinned at at.
func startServe(t *testing.T, cfg string, at time.Time) (addr string, stop func()) {
	t.Helper()
	addr = listenFromConfig(t, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan int, 1)
	ready := expectListen(t)
	go func() {
		errc <- run(ctx, []string{"serve", "--config", cfg, "--now", at.UTC().Format(time.RFC3339)}, io.Discard, io.Discard, liveHandlers())
	}()
	waitListen(t, ready)
	return addr, func() {
		cancel()
		if code := <-errc; code != 0 {
			t.Errorf("serve exit %d", code)
		}
	}
}

// postTestimony sends one document to a route and returns the status and body.
func postTestimony(t *testing.T, addr, token, source string, body []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		"http://"+addr+"/v0/testimony/"+source, bytes.NewReader(body))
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
// with its block, an aged one reads stale beside it, and Simplex never moves.
func TestServeAugurTestimonyEndToEnd(t *testing.T) {
	now := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	cfg, readSecret, testimonySecret := serveAugurPushFixture(t, now)
	addr, stop := startServe(t, cfg, now)
	defer stop()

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

	// A document older than its one-second window reads stale, and its block
	// is still the projection of the file.
	aged := []byte(freshAugur(t, "red-escalated", now.Add(-time.Hour)))
	if code, out := postTestimony(t, addr, testimonySecret, "augur", aged); code != http.StatusAccepted {
		t.Fatalf("post the aged document: %d %s", code, out)
	}
	stale := summaryAt(t, addr, readSecret)
	if v := entryOf(t, stale, "augur"); v.State != "stale" || !slices.Contains(v.Reasons, "source_stale") {
		t.Fatalf("augur with an aged document = %+v", v)
	}
	if stale.Augur == nil {
		t.Fatal("an aged document carried no block")
	}
	if !reflect.DeepEqual(entryOf(t, stale, "simplex"), simplexBefore) {
		t.Errorf("the push moved Simplex: %+v", entryOf(t, stale, "simplex"))
	}

	// A current document replaces it: state ok, severity as published, and the
	// block in the summary.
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

	// The same body again is idempotent; the aged one is refused.
	if code, out := postTestimony(t, addr, testimonySecret, "augur", body); code != http.StatusAccepted {
		t.Fatalf("replay of the same body: %d %s", code, out)
	}
	if code, out := postTestimony(t, addr, testimonySecret, "augur", aged); code != http.StatusConflict {
		t.Fatalf("replay of the aged body: %d %s", code, out)
	}
}

// TestServeSummaryAgesPushedAugur: the same store, read at a later clock, ages
// the verdict to stale without the document changing.
func TestServeSummaryAgesPushedAugur(t *testing.T) {
	now := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	grace := config.Seconds(240)
	cfg := &config.Config{
		Authorities: []config.Authority{{ID: "augur", Via: "push", StaleAfter: "1s"}},
		Freshness:   &config.Freshness{StaleAfter: "120s", SkewBudget: "10s", DeclarationGraceS: &grace},
	}
	store := server.NewTestimonyStore()
	st := server.NewState()
	body := []byte(freshAugur(t, "red-escalated", now))
	generated, code, _ := server.DecodeTestimonyBody("augur", body)
	if code != "" {
		t.Fatalf("decode: %s", code)
	}
	if _, err := store.Accept("augur", body, generated, st, now); err != nil {
		t.Fatal(err)
	}

	first, err := serveSummary(t.Context(), cfg, st, store, now, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Verdicts) != 1 || first.Verdicts[0].State != "ok" || first.Augur == nil {
		t.Fatalf("at the sighting: %+v block %s", first.Verdicts, first.Augur)
	}
	later, err := serveSummary(t.Context(), cfg, st, store, now, now.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(later.Verdicts) != 1 || later.Verdicts[0].State != "stale" ||
		!slices.Contains(later.Verdicts[0].Reasons, "source_stale") {
		t.Fatalf("two seconds on: %+v", later.Verdicts)
	}
	if later.Verdicts[0].Severity == nil || *later.Verdicts[0].Severity != "RED" {
		t.Errorf("a stale verdict changed colour: %+v", later.Verdicts[0])
	}
	if later.Augur == nil {
		t.Error("the block went away when the document aged")
	}
}
