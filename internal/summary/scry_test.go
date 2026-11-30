package summary_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/scrydoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// scryCase reads one vendored Scry case stamped at at, so the same document can
// be fresh, stale or ahead of the clock.
func scryCase(t *testing.T, name string, at time.Time) (summary.Source, json.RawMessage) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(repoRoot(t), "testdata", "scry", name, "status.json"))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	doc, err := scrydoc.Decode(body)
	if err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	doc.GeneratedAt = at
	return summary.FromScry(&scrydoc.Observation{Document: doc, ReceivedAt: at}, nil, 120*time.Second, 10*time.Second, clock)
}

// scryRefused is the row for a file Vigil could not use.
func scryRefused(t *testing.T, code string) (summary.Source, json.RawMessage) {
	t.Helper()
	return summary.FromScry(nil, &scrydoc.UnavailableError{DetailCode: code, Cause: os.ErrNotExist}, 120*time.Second, 10*time.Second, clock)
}

// scryForms is every way Scry can arrive: absent entirely, each colour fresh, a
// file that observed nothing, a stale document, a missing file, an unknown
// major and a document ahead of the clock.
func scryForms(t *testing.T) map[string]func() (summary.Source, json.RawMessage, bool) {
	t.Helper()
	out := map[string]func() (summary.Source, json.RawMessage, bool){
		"absent": func() (summary.Source, json.RawMessage, bool) { return summary.Source{}, nil, false },
		"missing file": func() (summary.Source, json.RawMessage, bool) {
			row, block := scryRefused(t, reasons.SourceUnavailable)
			return row, block, true
		},
		"schema_major": func() (summary.Source, json.RawMessage, bool) {
			row, block := scryRefused(t, reasons.SchemaMajor)
			return row, block, true
		},
	}
	for _, name := range map[string]string{"green": green, "yellow": yellow, "red": red} {
		name := name
		out["ok "+name] = func() (summary.Source, json.RawMessage, bool) {
			row, block := scryCase(t, map[string]string{green: "green", yellow: "yellow", red: "red"}[name], clock)
			return row, block, true
		}
	}
	out["unobserved"] = func() (summary.Source, json.RawMessage, bool) {
		row, block := scryCase(t, "unobserved-auth", clock)
		return row, block, true
	}
	out["stale"] = func() (summary.Source, json.RawMessage, bool) {
		row, block := scryCase(t, "green", ago(600))
		return row, block, true
	}
	out["clock_skew"] = func() (summary.Source, json.RawMessage, bool) {
		row, block := scryCase(t, "green", clock.Add(time.Hour))
		return row, block, true
	}
	return out
}

// withScry is one input with a Scry source added, as the command would.
func withScry(in summary.Input, t *testing.T, form func() (summary.Source, json.RawMessage, bool)) summary.Input {
	row, block, present := form()
	if !present {
		return in
	}
	in.Sources = append(append([]summary.Source{}, in.Sources...), row)
	in.Scry = block
	return in
}

// TestScryNeverColours: every way Scry can arrive, against every way Simplex
// can arrive. overall, verdicts[], hosts[] and the exit code are the ones the
// same summary has with no Scry source at all.
func TestScryNeverColours(t *testing.T) {
	simplex := map[string]summary.Authority{
		"ok " + green:    ok("simplex", green),
		"ok " + yellow:   ok("simplex", yellow),
		"ok " + red:      ok("simplex", red),
		"stale " + green: stale("simplex", green),
		"unavailable":    gone("simplex"),
	}
	forms := scryForms(t)
	for name, a := range simplex {
		bare := combine(t, input(a))
		for form, build := range forms {
			with := combine(t, withScry(input(a), t, build))
			if overall(with) != overall(bare) || summary.ExitCode(with) != summary.ExitCode(bare) {
				t.Errorf("%s / %s: %s exit %d, want %s exit %d",
					name, form, overall(with), summary.ExitCode(with), overall(bare), summary.ExitCode(bare))
			}
			if !reflect.DeepEqual(with.Verdicts, bare.Verdicts) {
				t.Errorf("%s / %s: verdicts moved: %+v", name, form, with.Verdicts)
			}
			if !reflect.DeepEqual(with.Hosts, bare.Hosts) || !reflect.DeepEqual(with.Vantage, bare.Vantage) {
				t.Errorf("%s / %s: the Simplex placement moved", name, form)
			}
		}
	}
}

// TestScryNeverColoursBesideAugur: the same table with a second authority
// configured, so a Scry row cannot slip into the rollup beside Augur either.
func TestScryNeverColoursBesideAugur(t *testing.T) {
	augur, augurBlock := augurCaseAt(t, "green-watchdog-only", clock)
	simplex := map[string]summary.Authority{
		"ok " + green:  ok("simplex", green),
		"ok " + yellow: ok("simplex", yellow),
		"ok " + red:    ok("simplex", red),
		"unavailable":  gone("simplex"),
	}
	forms := scryForms(t)
	for name, a := range simplex {
		bare := input(a, augur)
		bare.Augur = augurBlock
		base := combine(t, bare)
		for form, build := range forms {
			with := withScry(bare, t, build)
			doc := combine(t, with)
			if overall(doc) != overall(base) || summary.ExitCode(doc) != summary.ExitCode(base) {
				t.Errorf("%s / %s: %s exit %d, want %s exit %d",
					name, form, overall(doc), summary.ExitCode(doc), overall(base), summary.ExitCode(base))
			}
			if !reflect.DeepEqual(doc.Verdicts, base.Verdicts) {
				t.Errorf("%s / %s: verdicts moved: %+v", name, form, doc.Verdicts)
			}
		}
	}
}

// TestScryRedBesideSimplexGreenIsGreen: a red cluster is not a verdict. The
// summary is GREEN and exits 0.
func TestScryRedBesideSimplexGreenIsGreen(t *testing.T) {
	in := withScry(input(goldenSimplex(green)), t, scryForms(t)["ok "+red])
	doc := combine(t, in)
	if overall(doc) != green || summary.ExitCode(doc) != 0 {
		t.Fatalf("overall %s exit %d, want GREEN and 0", overall(doc), summary.ExitCode(doc))
	}
	if len(doc.Verdicts) != 1 || doc.Verdicts[0].Source != "simplex" {
		t.Errorf("verdicts = %+v, want simplex alone", doc.Verdicts)
	}
	var scry *summary.Source
	for i := range doc.Sources {
		if doc.Sources[i].ID == "scry" {
			scry = &doc.Sources[i]
		}
	}
	if scry == nil || scry.State != reasons.StateOK || scry.Kind != "scry" {
		t.Fatalf("scry row = %+v", scry)
	}
}

// TestScryNeverTriggersAuthorityUnavailable: a Scry that cannot be read adds no
// verdict and no authority cap.
func TestScryNeverTriggersAuthorityUnavailable(t *testing.T) {
	for _, form := range []string{"missing file", "schema_major", "unobserved"} {
		in := withScry(input(ok("simplex", green)), t, scryForms(t)[form])
		doc := combine(t, in)
		if overall(doc) != green || summary.ExitCode(doc) != 0 {
			t.Errorf("%s: overall %s exit %d, want GREEN and 0", form, overall(doc), summary.ExitCode(doc))
		}
		for _, v := range doc.Verdicts {
			if v.Source == "scry" {
				t.Errorf("%s: Scry entered verdicts[]", form)
			}
			for _, code := range v.Reasons {
				if code == reasons.AuthorityUnavailable {
					t.Errorf("%s: Scry triggered authority_unavailable", form)
				}
			}
		}
	}
}

// TestStaleScryIsSourceStale: a document past its life reads stale, and the
// cap that would apply to an authority does not apply here.
func TestStaleScryIsSourceStale(t *testing.T) {
	in := withScry(input(ok("simplex", green)), t, scryForms(t)["stale"])
	doc := combine(t, in)
	row := scryRowOf(t, doc)
	if row.State != reasons.StateStale || row.DetailCode == nil || *row.DetailCode != reasons.SourceStale {
		t.Fatalf("scry row = %+v", row)
	}
	if overall(doc) != green || summary.ExitCode(doc) != 0 {
		t.Errorf("a stale Scry changed the verdict: %s exit %d", overall(doc), summary.ExitCode(doc))
	}
	if row.LastOK == nil || row.ObservedAt == nil {
		t.Errorf("a stale row lost its times: %+v", row)
	}
}

// TestFutureScryIsClockSkew: a document that leads the clock beyond the skew
// budget reads stale, and the code says why.
func TestFutureScryIsClockSkew(t *testing.T) {
	in := withScry(input(ok("simplex", green)), t, scryForms(t)["clock_skew"])
	doc := combine(t, in)
	row := scryRowOf(t, doc)
	if row.State != reasons.StateStale || row.DetailCode == nil || *row.DetailCode != reasons.ClockSkew {
		t.Fatalf("scry row = %+v", row)
	}
	if overall(doc) != green || summary.ExitCode(doc) != 0 {
		t.Errorf("a future Scry changed the verdict: %s exit %d", overall(doc), summary.ExitCode(doc))
	}
}

// TestScryUnobservedIsUnavailable: a current file that observed nothing is not
// a working source, and its reason stays in the block.
func TestScryUnobservedIsUnavailable(t *testing.T) {
	in := withScry(input(ok("simplex", green)), t, scryForms(t)["unobserved"])
	doc := combine(t, in)
	row := scryRowOf(t, doc)
	if row.State != reasons.StateUnavailable || row.DetailCode == nil || *row.DetailCode != reasons.SourceUnavailable {
		t.Fatalf("scry row = %+v", row)
	}
	if !json.Valid(doc.Scry) || !containsField(t, doc.Scry, "reasons", "auth_rejected") {
		t.Errorf("block = %s, want the published reason", doc.Scry)
	}
}

// TestScryIsADriftWitness: a fresh Scry row declares what it ran under, so the
// comparison lists it — and it never colours, because Scry is not an authority.
func TestScryIsADriftWitness(t *testing.T) {
	row, block := scryCase(t, "green", clock)
	declared := digestB
	row.Declaration = &declared
	in := input(ok("simplex", green))
	in.Declaration = &declared
	in.Sources = []summary.Source{row}
	in.Scry = block
	doc := combine(t, in)
	if doc.DeclarationDrift == nil || !containsGroup(doc.DeclarationDrift, digestB, "scry") {
		t.Fatalf("drift = %+v, want scry on %s", doc.DeclarationDrift, digestB)
	}
	if doc.DeclarationDrift.Drifted {
		t.Error("the same declaration is drift")
	}

	// A different digest is listed and colours nothing.
	reference := digestA
	in.Declaration = &reference
	doc = combine(t, in)
	if doc.DeclarationDrift == nil || !doc.DeclarationDrift.Drifted {
		t.Fatalf("drift = %+v, want it listed", doc.DeclarationDrift)
	}
	if overall(doc) != green || summary.ExitCode(doc) != 0 {
		t.Errorf("Scry drift coloured the summary: %s exit %d", overall(doc), summary.ExitCode(doc))
	}
}

// TestScryRowTimes: the row carries the document's own time, the sighting, the
// producer's valid_for and its declaration.
func TestScryRowTimes(t *testing.T) {
	row, _ := scryCase(t, "green", clock)
	if row.ObservedAt == nil || *row.ObservedAt != stampOf(clock) {
		t.Errorf("observed_at = %v", row.ObservedAt)
	}
	if row.ReceivedAt == nil || *row.ReceivedAt != stampOf(clock) {
		t.Errorf("received_at = %v", row.ReceivedAt)
	}
	if row.ValidFor == nil || *row.ValidFor != 120 {
		t.Errorf("valid_for = %v, want the producer's 120", row.ValidFor)
	}
	if row.LastOK == nil || *row.LastOK != stampOf(clock) {
		t.Errorf("last_ok = %v", row.LastOK)
	}
}

// TestScryRefusedCarriesTheMinimalBlock: a file Vigil could not use says only
// that nothing was observed, whatever the reason.
func TestScryRefusedCarriesTheMinimalBlock(t *testing.T) {
	for _, code := range []string{reasons.SourceUnavailable, reasons.SchemaMajor} {
		row, block := scryRefused(t, code)
		if row.State != reasons.StateUnavailable || row.DetailCode == nil || *row.DetailCode != code {
			t.Errorf("%s: row = %+v", code, row)
		}
		if row.ObservedAt != nil || row.LastOK != nil {
			t.Errorf("%s: a refused source published times: %+v", code, row)
		}
		if string(block) != `{"observed":false}` {
			t.Errorf("%s: block = %s, want the minimal one", code, block)
		}
	}
}

// TestFromScryRefusals: every answer without a document gives an unavailable
// row with the right detail code and the minimal block, and a document beside
// an error is not trusted.
func TestFromScryRefusals(t *testing.T) {
	good := &scrydoc.Observation{Document: &scrydoc.Document{GeneratedAt: clock, Observed: true, Cluster: "lab"}, ReceivedAt: clock}
	for name, tc := range map[string]struct {
		seen *scrydoc.Observation
		err  error
		code string
	}{
		"a reader's refusal":      {seen: nil, err: &scrydoc.UnavailableError{DetailCode: reasons.SchemaMajor, Cause: os.ErrNotExist}, code: reasons.SchemaMajor},
		"a plain error":           {seen: nil, err: errors.New("boom"), code: reasons.SourceUnavailable},
		"no observation":          {seen: nil, err: nil, code: reasons.SourceUnavailable},
		"an empty observation":    {seen: &scrydoc.Observation{}, err: nil, code: reasons.SourceUnavailable},
		"a document and an error": {seen: good, err: errors.New("boom"), code: reasons.SourceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			row, block := summary.FromScry(tc.seen, tc.err, 120*time.Second, 10*time.Second, clock)
			if row.State != reasons.StateUnavailable || row.DetailCode == nil || *row.DetailCode != tc.code {
				t.Errorf("row = %+v, want %s", row, tc.code)
			}
			if string(block) != `{"observed":false}` {
				t.Errorf("block = %s, want the minimal one", block)
			}
		})
	}
}

// TestScryStaleBoundaries: the future rule fires only past the skew budget, the
// age rule fires past the smaller of valid_for and stale_after, and each names
// its own code.
func TestScryStaleBoundaries(t *testing.T) {
	const life, skew = 120 * time.Second, 10 * time.Second
	short := 5
	for name, tc := range map[string]struct {
		sightedAgo   time.Duration
		generatedAgo time.Duration
		validFor     *int
		state        string
		code         string
	}{
		"observed now":             {0, 0, nil, reasons.StateOK, ""},
		"exactly at the budget":    {0, -skew, nil, reasons.StateOK, ""},
		"one second past it":       {0, -skew - time.Second, nil, reasons.StateStale, reasons.ClockSkew},
		"a minute ahead":           {0, -time.Minute, nil, reasons.StateStale, reasons.ClockSkew},
		"exactly at the life":      {life, life, nil, reasons.StateOK, ""},
		"one second past the life": {life + time.Second, life + time.Second, nil, reasons.StateStale, reasons.SourceStale},
		"a shorter valid_for":      {6 * time.Second, 6 * time.Second, &short, reasons.StateStale, reasons.SourceStale},
		"exactly at the age bound": {0, life + skew, nil, reasons.StateOK, ""},
		"one second past that":     {0, life + skew + time.Second, nil, reasons.StateStale, reasons.SourceStale},
		"a stuck producer clock":   {0, 2 * life, nil, reasons.StateStale, reasons.SourceStale},
	} {
		t.Run(name, func(t *testing.T) {
			severity := green
			doc := &scrydoc.Document{
				GeneratedAt: clock.Add(-tc.generatedAgo), Observed: true, Cluster: "lab",
				Severity: &severity, ValidFor: tc.validFor,
			}
			row, _ := summary.FromScry(&scrydoc.Observation{Document: doc, ReceivedAt: clock.Add(-tc.sightedAgo)}, nil, life, skew, clock)
			if row.State != tc.state {
				t.Fatalf("state = %s, want %s", row.State, tc.state)
			}
			if tc.code == "" {
				if row.DetailCode != nil {
					t.Errorf("detail code = %q, want none", *row.DetailCode)
				}
				return
			}
			if row.DetailCode == nil || *row.DetailCode != tc.code {
				t.Errorf("detail code = %v, want %s", row.DetailCode, tc.code)
			}
		})
	}
}

// TestScryLifetimeIsTheSmaller: the producer's valid_for can shorten the
// config's bound and never extend it.
func TestScryLifetimeIsTheSmaller(t *testing.T) {
	short := 5
	doc := &scrydoc.Document{GeneratedAt: clock, Observed: true, Cluster: "lab", Severity: new(green), ValidFor: &short}
	row, _ := summary.FromScry(&scrydoc.Observation{Document: doc, ReceivedAt: clock.Add(-20 * time.Second)}, nil, 120*time.Second, 10*time.Second, clock)
	if row.State != reasons.StateStale {
		t.Fatalf("row = %+v, want stale: valid_for 5s is the smaller bound", row)
	}
}

func scryRowOf(t *testing.T, doc *summary.Document) summary.Source {
	t.Helper()
	for _, row := range doc.Sources {
		if row.ID == "scry" {
			return row
		}
	}
	t.Fatalf("no scry row in %+v", doc.Sources)
	return summary.Source{}
}

func stampOf(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

func containsGroup(drift *summary.Drift, digest string, subject string) bool {
	for _, group := range drift.ByDeclaration {
		if group.Declaration != digest {
			continue
		}
		for _, s := range group.Subjects {
			if s == subject {
				return true
			}
		}
	}
	return false
}

func containsField(t *testing.T, block json.RawMessage, field, value string) bool {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(block, &doc); err != nil {
		t.Fatalf("block is not JSON: %v", err)
	}
	list, ok := doc[field].([]any)
	if !ok {
		return false
	}
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
