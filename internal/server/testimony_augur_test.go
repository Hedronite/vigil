package server

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/simplexdoc"
)

// augurDoc is one vendored Augur verdict.
func augurDoc(t *testing.T, name string) []byte {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	body, err := os.ReadFile(filepath.Join(root, "testdata", "augur", name, "verdict.json"))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// augurPushOpts is a listener whose only authority is a pushed Augur.
func augurPushOpts(t *testing.T, testimonySecret string) Options {
	t.Helper()
	return Options{
		ReadToken:      tokenHash(t, "read"),
		SignalToken:    tokenHash(t, "sig"),
		TestimonyToken: tokenHash(t, testimonySecret),
		Testimony:      NewTestimonyStore(),
		Config:         &config.Config{Authorities: []config.Authority{{ID: augurdoc.Source, Via: "push"}}},
		State:          NewState(),
		SkewBudget:     10 * time.Second,
		Now:            func() time.Time { return time.Date(2026, 1, 15, 12, 0, 30, 0, time.UTC) },
	}
}

// TestTestimonyAugurAccepted: a vendored Augur verdict is accepted, the receipt
// names it, and the store hands back the document for the summary.
func TestTestimonyAugurAccepted(t *testing.T) {
	opts := augurPushOpts(t, "witness")
	rec := postTestimonyHTTP(t, opts, augurdoc.Source, "witness", augurDoc(t, "red-escalated"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"source":"augur"`)) ||
		!bytes.Contains(rec.Body.Bytes(), []byte(`"apiVersion":"vigil.receipt/v0"`)) {
		t.Errorf("receipt = %s", rec.Body)
	}
	seen, err := opts.Testimony.AugurObservation(augurdoc.Source, opts.State, opts.now())
	if err != nil || seen == nil || seen.Document.Overall != "RED" {
		t.Fatalf("observation = %+v err %v", seen, err)
	}
}

// TestTestimonyAugurTokenRules: the testimony token and only the testimony
// token opens the route; every other credential gets the byte-identical 401.
func TestTestimonyAugurTokenRules(t *testing.T) {
	opts := augurPushOpts(t, "witness")
	for _, token := range []string{"", "wrong", "read", "sig"} {
		rec := postTestimonyHTTP(t, opts, augurdoc.Source, token, augurDoc(t, "red-escalated"))
		if rec.Code != http.StatusUnauthorized || rec.Body.String() != UnauthorizedBody {
			t.Fatalf("token %q: %d %q", token, rec.Code, rec.Body.String())
		}
	}
}

// TestTestimonyAugurRefusals: an unknown major and a schema refusal are 400,
// over the cap is 413, and none of them touches the store.
func TestTestimonyAugurRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		body   []byte
		code   string
		status int
	}{
		"an unknown major":  {[]byte(`{"apiVersion":"augur.verdict/v1"}`), reasons.SchemaMajor, http.StatusBadRequest},
		"a schema refusal":  {[]byte(`{"apiVersion":"augur.verdict/v0","overall":"BLUE"}`), reasons.SourceUnavailable, http.StatusBadRequest},
		"not JSON":          {[]byte(`{`), reasons.SourceUnavailable, http.StatusBadRequest},
		"over the body cap": {bytes.Repeat([]byte("x"), MaxTestimonyBytes+1), reasons.BodyCap, http.StatusRequestEntityTooLarge},
		"an empty body":     {nil, reasons.SourceUnavailable, http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			opts := augurPushOpts(t, "witness")
			rec := postTestimonyHTTP(t, opts, augurdoc.Source, "witness", tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d (%s)", rec.Code, tc.status, rec.Body.String())
			}
			assertVigilCode(t, rec.Body.String(), tc.code)
			seen, err := opts.Testimony.AugurObservation(augurdoc.Source, opts.State, opts.now())
			if err != nil || seen != nil {
				t.Fatalf("a refusal changed the store: %+v %v", seen, err)
			}
		})
	}
}

// TestTestimonyAugurNewestWins: an older document is 409 and does not
// overwrite; the same document again is idempotent; the same generated_at with
// another body is 409.
func TestTestimonyAugurNewestWins(t *testing.T) {
	opts := augurPushOpts(t, "witness")
	older := augurDoc(t, "red-escalated")
	newer := bytes.Replace(older, []byte(`"generated_at": "2026-01-15T12:00:00Z"`),
		[]byte(`"generated_at": "2026-01-15T12:05:00Z"`), 1)

	// The clock moves with the newer document: a push may not lead the server.
	now := time.Date(2026, 1, 15, 12, 5, 30, 0, time.UTC)
	opts.Now = func() time.Time { return now }

	if rec := postTestimonyHTTP(t, opts, augurdoc.Source, "witness", newer); rec.Code != http.StatusAccepted {
		t.Fatalf("newer: %d %s", rec.Code, rec.Body.String())
	}
	first := postTestimonyHTTP(t, opts, augurdoc.Source, "witness", newer)
	if first.Code != http.StatusAccepted {
		t.Fatalf("replay: %d %s", first.Code, first.Body.String())
	}
	rec := postTestimonyHTTP(t, opts, augurdoc.Source, "witness", older)
	if rec.Code != http.StatusConflict {
		t.Fatalf("older: %d %s", rec.Code, rec.Body.String())
	}
	assertVigilCode(t, rec.Body.String(), "stale_testimony")

	changed := bytes.Replace(newer, []byte(`"overall": "RED"`), []byte(`"overall": "YELLOW"`), 1)
	rec = postTestimonyHTTP(t, opts, augurdoc.Source, "witness", changed)
	if rec.Code != http.StatusConflict {
		t.Fatalf("same generated_at, another body: %d %s", rec.Code, rec.Body.String())
	}
	assertVigilCode(t, rec.Body.String(), "stale_testimony")

	seen, err := opts.Testimony.AugurObservation(augurdoc.Source, opts.State, opts.now())
	if err != nil || seen == nil || seen.Document.Overall != "RED" {
		t.Fatalf("the newest document was overwritten: %+v %v", seen, err)
	}
}

// TestTestimonyAugurFileAuthorityIsNotFound: a via: file Augur has no route,
// and neither does an unconfigured source.
func TestTestimonyAugurFileAuthorityIsNotFound(t *testing.T) {
	opts := augurPushOpts(t, "witness")
	opts.Config = &config.Config{Authorities: []config.Authority{
		{ID: augurdoc.Source, Via: "file", PathRef: "env:X"},
		{ID: "simplex", Via: "push"},
	}}
	for _, source := range []string{augurdoc.Source, "cubit", "scry", "missing"} {
		rec := postTestimonyHTTP(t, opts, source, "witness", augurDoc(t, "red-escalated"))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", source, rec.Code)
		}
		assertVigilCode(t, rec.Body.String(), "unknown_source")
	}
}

// TestTestimonySourcesDoNotShareAStore: an Augur document posted to the Augur
// route leaves the Simplex entry alone, and the reverse.
func TestTestimonySourcesDoNotShareAStore(t *testing.T) {
	opts := pushOpts(t, "witness")
	opts.Config = &config.Config{Authorities: []config.Authority{
		{ID: "simplex", Via: "push"}, {ID: augurdoc.Source, Via: "push"},
	}}
	if rec := postTestimonyHTTP(t, opts, "simplex", "witness", greenDoc(t)); rec.Code != http.StatusAccepted {
		t.Fatalf("simplex: %d %s", rec.Code, rec.Body.String())
	}
	if rec := postTestimonyHTTP(t, opts, augurdoc.Source, "witness", augurDoc(t, "red-escalated")); rec.Code != http.StatusAccepted {
		t.Fatalf("augur: %d %s", rec.Code, rec.Body.String())
	}
	simplexSeen, err := opts.Testimony.Observation("simplex", opts.State, opts.now())
	if err != nil || simplexSeen == nil || simplexSeen.Document.Overall != "GREEN" {
		t.Fatalf("simplex observation = %+v %v", simplexSeen, err)
	}
	augurSeen, err := opts.Testimony.AugurObservation(augurdoc.Source, opts.State, opts.now())
	if err != nil || augurSeen == nil || augurSeen.Document.Overall != "RED" {
		t.Fatalf("augur observation = %+v %v", augurSeen, err)
	}
}

// TestTestimonyCapsAgree: the route's cap is each reader's cap.
func TestTestimonyCapsAgree(t *testing.T) {
	for name, size := range map[string]int{
		"the route": MaxTestimonyBytes,
		"simplex":   simplexdoc.MaxBytes,
		"augur":     augurdoc.MaxBytes,
	} {
		if size != 4<<20 {
			t.Errorf("%s caps at %d, want 4 MiB", name, size)
		}
	}
}
