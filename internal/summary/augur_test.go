package summary_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/summary"
)

// augurCaseAt reads one vendored Augur case stamped at at, so the same case can
// be fresh, stale or long dead at the pinned clock. The bytes are the vendored
// case's; only generated_at moves.
func augurCaseAt(t *testing.T, name string, at time.Time) (summary.Authority, json.RawMessage) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(repoRoot(t), "testdata", "augur", name, "verdict.json"))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	doc, err := augurdoc.Decode(body)
	if err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	doc.GeneratedAt = at
	return summary.FromAugur(&augurdoc.Observation{Document: doc, ReceivedAt: at}, nil, 120*time.Second)
}

// TestFromAugurRefusals: every answer without a document gives an unavailable
// authority with the right detail code and no block, and a document beside an
// error is not trusted.
func TestFromAugurRefusals(t *testing.T) {
	refused := &augurdoc.UnavailableError{DetailCode: reasons.SchemaMajor, Cause: errors.New("major")}
	good := &augurdoc.Observation{Document: mustDocument(t, "green-watchdog-only"), ReceivedAt: clock}
	for name, tc := range map[string]struct {
		seen *augurdoc.Observation
		err  error
		code string
	}{
		"a reader's refusal":      {seen: nil, err: refused, code: reasons.SchemaMajor},
		"a plain error":           {seen: nil, err: errors.New("boom"), code: reasons.SourceUnavailable},
		"no observation":          {seen: nil, err: nil, code: reasons.SourceUnavailable},
		"an empty observation":    {seen: &augurdoc.Observation{}, err: nil, code: reasons.SourceUnavailable},
		"a document and an error": {seen: good, err: errors.New("boom"), code: reasons.SourceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			authority, block := summary.FromAugur(tc.seen, tc.err, 120*time.Second)
			if authority.Document != nil || block != nil || authority.DetailCode != tc.code {
				t.Errorf("authority = %+v block = %s, want %s and no document", authority, block, tc.code)
			}
		})
	}
}

// mustDocument decodes one vendored case, for a caller that wants a document.
func mustDocument(t *testing.T, name string) *augurdoc.Document {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(repoRoot(t), "testdata", "augur", name, "verdict.json"))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	doc, err := augurdoc.Decode(body)
	if err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	return doc
}

// augurCases is every vendored case, found rather than listed.
func augurCases(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(repoRoot(t), "testdata", "augur"))
	if err != nil {
		t.Fatalf("read the cases: %v", err)
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	if len(names) != 12 {
		t.Fatalf("%d vendored cases, want 12", len(names))
	}
	return names
}

// augurForms is every way Augur can arrive: each colour fresh, a stale
// document, nothing readable, and a document on an unknown major.
func augurForms(t *testing.T) map[string]summary.Authority {
	t.Helper()
	out := map[string]summary.Authority{"unavailable": gone("augur")}
	major := gone("augur")
	major.DetailCode = "schema_major"
	out["schema_major"] = major
	for name, code := range map[string]string{"green-watchdog-only": green, "yellow-one-alert": yellow, "red-escalated": red} {
		authority, _ := augurCaseAt(t, name, clock)
		out["ok "+code] = authority
	}
	authority, _ := augurCaseAt(t, "green-watchdog-only", ago(600))
	out["stale "+green] = authority
	return out
}

// TestTwoAuthorities is the whole table: every way Simplex can arrive against
// every way Augur can arrive, for overall and for the exit code.
func TestTwoAuthorities(t *testing.T) {
	augur := augurForms(t)
	simplex := map[string]summary.Authority{
		"ok " + green:    ok("simplex", green),
		"ok " + yellow:   ok("simplex", yellow),
		"ok " + red:      ok("simplex", red),
		"stale " + green: stale("simplex", green),
		"unavailable":    gone("simplex"),
	}
	for _, tc := range []struct {
		simplex, augur string
		overall        string
		exit           int
	}{
		{"ok GREEN", "ok GREEN", green, 0},
		{"ok GREEN", "ok YELLOW", yellow, 1},
		{"ok GREEN", "ok RED", red, 2},
		{"ok GREEN", "stale GREEN", yellow, 1},
		{"ok GREEN", "unavailable", yellow, 1},
		{"ok GREEN", "schema_major", yellow, 1},

		{"ok YELLOW", "ok GREEN", yellow, 1},
		{"ok YELLOW", "ok YELLOW", yellow, 1},
		{"ok YELLOW", "ok RED", red, 2},
		{"ok YELLOW", "stale GREEN", yellow, 1},
		{"ok YELLOW", "unavailable", yellow, 1},
		{"ok YELLOW", "schema_major", yellow, 1},

		{"ok RED", "ok GREEN", red, 2},
		{"ok RED", "ok YELLOW", red, 2},
		{"ok RED", "ok RED", red, 2},
		{"ok RED", "stale GREEN", red, 2},
		{"ok RED", "unavailable", red, 2},
		{"ok RED", "schema_major", red, 2},

		{"stale GREEN", "ok GREEN", yellow, 1},
		{"stale GREEN", "ok YELLOW", yellow, 1},
		{"stale GREEN", "ok RED", red, 2},
		{"stale GREEN", "stale GREEN", yellow, 1},
		{"stale GREEN", "unavailable", yellow, 1},
		{"stale GREEN", "schema_major", yellow, 1},

		{"unavailable", "ok GREEN", yellow, 1},
		{"unavailable", "ok YELLOW", yellow, 1},
		{"unavailable", "ok RED", red, 2},
		{"unavailable", "stale GREEN", yellow, 1},
		{"unavailable", "unavailable", "null", 4},
		{"unavailable", "schema_major", "null", 4},
	} {
		t.Run(tc.simplex+" / "+tc.augur, func(t *testing.T) {
			doc := combine(t, input(simplex[tc.simplex], augur[tc.augur]))
			if got := overall(doc); got != tc.overall {
				t.Errorf("overall = %s, want %s", got, tc.overall)
			}
			if got := summary.ExitCode(doc); got != tc.exit {
				t.Errorf("exit = %d, want %d", got, tc.exit)
			}
			if len(doc.Verdicts) != 2 || doc.Verdicts[0].Source != "simplex" || doc.Verdicts[1].Source != "augur" {
				t.Errorf("verdicts = %+v, want both authorities in config order", doc.Verdicts)
			}
		})
	}
}

// TestAddingAugurNeverImprovesOverall: adding the authority keeps overall or
// makes it worse, in every one of the thirty cells.
func TestAddingAugurNeverImprovesOverall(t *testing.T) {
	augur := augurForms(t)
	for name, a := range map[string]summary.Authority{
		"ok " + green:    ok("simplex", green),
		"ok " + yellow:   ok("simplex", yellow),
		"ok " + red:      ok("simplex", red),
		"stale " + green: stale("simplex", green),
		"unavailable":    gone("simplex"),
	} {
		alone := combine(t, input(a))
		for second, b := range augur {
			both := combine(t, input(a, b))
			if alone.Overall == nil {
				if both.Overall == nil {
					continue // nothing on either side
				}
				if rank[*both.Overall] < rank[yellow] {
					t.Errorf("%s joined by %s gave %s, want at least YELLOW", name, second, overall(both))
				}
				continue
			}
			if both.Overall == nil || rank[*both.Overall] < rank[*alone.Overall] {
				t.Errorf("%s joined by %s went from %s to %s", name, second, overall(alone), overall(both))
			}
		}
	}
}

// TestAugurBlockNeverColours: the block and its alerts are data. Every vendored
// block leaves overall, the exit code and hosts[] exactly where they were, and
// hosts[] still holds only what Simplex published.
func TestAugurBlockNeverColours(t *testing.T) {
	base := combine(t, input(goldenSimplex(green)))
	for _, name := range augurCases(t) {
		_, block := augurCaseAt(t, name, clock)
		in := input(goldenSimplex(green))
		in.Augur = block
		doc := combine(t, in)
		if overall(doc) != overall(base) || summary.ExitCode(doc) != summary.ExitCode(base) {
			t.Errorf("%s: %s/%d, want %s/%d", name, overall(doc), summary.ExitCode(doc), overall(base), summary.ExitCode(base))
		}
		if !reflect.DeepEqual(doc.Hosts, base.Hosts) || !reflect.DeepEqual(doc.Vantage, base.Vantage) {
			t.Errorf("%s: the block moved the Simplex placement", name)
		}
		if !reflect.DeepEqual(doc.Augur, block) {
			t.Errorf("%s: the block was not carried as given", name)
		}
	}
}

// TestFreshObservabilityBlindReadsOK: Vigil judges the file, Augur judges the
// alert source. A fresh RED observability_blind is a readable verdict: state ok,
// the colour Augur published, and its reasons passed through.
func TestFreshObservabilityBlindReadsOK(t *testing.T) {
	authority, block := augurCaseAt(t, "blind-unreachable", clock)
	in := input(authority)
	in.Augur = block
	doc := combine(t, in)
	if overall(doc) != red || doc.Verdicts[0].State != "ok" || doc.Verdicts[0].Severity == nil || *doc.Verdicts[0].Severity != red {
		t.Fatalf("verdict = %+v, overall %s", doc.Verdicts[0], overall(doc))
	}
	want := []string{"alertmanager_unreachable", "observability_blind", "watchdog_missing"}
	if !reflect.DeepEqual(doc.Verdicts[0].Reasons, want) {
		t.Errorf("reasons = %v, want %v passed through", doc.Verdicts[0].Reasons, want)
	}
	if len(block) == 0 || len(doc.Augur) == 0 {
		t.Error("the block was not carried")
	}
}

// TestObservedFalsePassesThrough: observed false is data. Vigil adds nothing to
// it and the verdict keeps the colour Augur published.
func TestObservedFalsePassesThrough(t *testing.T) {
	body, err := os.ReadFile(filepath.Join(repoRoot(t), "testdata", "augur", "blind-unreachable", "verdict.json"))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	parsed, err := augurdoc.Decode(body)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if parsed.Observed == nil || *parsed.Observed {
		t.Fatalf("observed = %v, want false", parsed.Observed)
	}
	authority, _ := augurCaseAt(t, "blind-unreachable", clock)
	doc := combine(t, input(authority))
	if doc.Verdicts[0].State != "ok" || overall(doc) != red {
		t.Errorf("verdict = %+v, want ok RED", doc.Verdicts[0])
	}
	for _, code := range doc.Verdicts[0].Reasons {
		if code == "source_unavailable" || code == "authority_unavailable" {
			t.Errorf("observed false added %q", code)
		}
	}
}

// TestAugurReasonsPassThrough: the authority's own top-level codes reach the
// entry unchanged, and Vigil appends only its own.
func TestAugurReasonsPassThrough(t *testing.T) {
	for name, tc := range map[string]struct {
		at   time.Time
		want []string
	}{
		"blind-unreachable":   {at: clock, want: []string{"alertmanager_unreachable", "observability_blind", "watchdog_missing"}},
		"stale-source":        {at: clock, want: []string{"alertmanager_stale", "watchdog_missing"}},
		"green-watchdog-only": {at: clock, want: []string{"watchdog_only"}},
		"red-escalated":       {at: clock, want: []string{}},
		"held-only":           {at: clock, want: []string{"watchdog_only"}},
	} {
		t.Run(name, func(t *testing.T) {
			authority, _ := augurCaseAt(t, name, tc.at)
			doc := combine(t, input(authority))
			if got := doc.Verdicts[0].Reasons; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("reasons = %v, want %v", got, tc.want)
			}
			// Stale: the same codes, and Vigil's own appended after them.
			staleAuthority, _ := augurCaseAt(t, name, ago(600))
			staleDoc := combine(t, input(staleAuthority))
			got := staleDoc.Verdicts[0].Reasons
			if len(got) != len(tc.want)+1 || got[len(got)-1] != "source_stale" {
				t.Errorf("stale reasons = %v, want %v and source_stale", got, tc.want)
			}
		})
	}
}
