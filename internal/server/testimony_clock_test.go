package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/reasons"
)

// simplexAt is the vendored Simplex document re-stamped at at.
func simplexAt(t *testing.T, at time.Time) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(greenDoc(t), &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	doc["generated_at"] = at.UTC().Format(time.RFC3339Nano)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return out
}

// augurAt is the vendored Augur verdict re-stamped at at.
func augurAt(t *testing.T, at time.Time) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(augurDoc(t, "red-escalated"), &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	doc["generated_at"] = at.UTC().Format(time.RFC3339Nano)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return out
}

// TestTestimonyRefusesADocumentFromTheFuture: a push may lead the server clock
// by no more than the skew budget, for every source. The refusal leaves the
// store free, so the next real push lands rather than meeting a 409.
func TestTestimonyRefusesADocumentFromTheFuture(t *testing.T) {
	now := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	const budget = 10 * time.Second
	for _, tc := range []struct {
		name   string
		source string
		body   func(*testing.T, time.Time) []byte
		opts   func(*testing.T) Options
	}{
		{"simplex", "simplex", simplexAt, func(t *testing.T) Options {
			opts := pushOpts(t, "witness")
			opts.SkewBudget = budget
			return opts
		}},
		{"augur", augurdoc.Source, augurAt, func(t *testing.T) Options {
			opts := augurPushOpts(t, "witness")
			opts.SkewBudget = budget
			return opts
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts(t)
			opts.Now = func() time.Time { return now }

			// One second past the budget: refused, and nothing is stored.
			rec := postTestimonyHTTP(t, opts, tc.source, "witness", tc.body(t, now.Add(budget+time.Second)))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("a document from the future: %d %s", rec.Code, rec.Body)
			}
			assertVigilCode(t, rec.Body.String(), reasons.ClockSkew)

			// The refusal did not take the store: a real push is accepted.
			if rec := postTestimonyHTTP(t, opts, tc.source, "witness", tc.body(t, now)); rec.Code != http.StatusAccepted {
				t.Fatalf("a real push after the refusal: %d %s", rec.Code, rec.Body)
			}

			// Exactly at the budget is still in time.
			rec = postTestimonyHTTP(t, opts, tc.source, "witness", tc.body(t, now.Add(budget)))
			if rec.Code != http.StatusAccepted {
				t.Fatalf("a document at the budget: %d %s", rec.Code, rec.Body)
			}
		})
	}
}

// TestTestimonyFutureRefusalSaysWhy: the refusal names the clock and leaves the
// newest stored document alone.
func TestTestimonyFutureRefusalSaysWhy(t *testing.T) {
	now := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	opts := pushOpts(t, "witness")
	opts.SkewBudget = 10 * time.Second
	opts.Now = func() time.Time { return now }
	if rec := postTestimonyHTTP(t, opts, "simplex", "witness", simplexAt(t, now)); rec.Code != http.StatusAccepted {
		t.Fatalf("post: %d %s", rec.Code, rec.Body)
	}
	rec := postTestimonyHTTP(t, opts, "simplex", "witness", simplexAt(t, now.Add(time.Hour)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"clock_skew"`) {
		t.Fatalf("future: %d %s", rec.Code, rec.Body)
	}
	seen, err := opts.Testimony.Observation("simplex", opts.State, now)
	if err != nil || seen == nil || !seen.Document.GeneratedAt.Equal(now) {
		t.Fatalf("the stored document moved: %+v %v", seen, err)
	}
}
