package summary

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/reasons"
)

// cubitScan reads one vendored scan document, optionally filed under another
// host and stamped at another instant.
func cubitScan(t *testing.T, name, host string) *cubitdoc.Document {
	t.Helper()
	return cubitScanAt(t, name, host, "")
}

func cubitScanAt(t *testing.T, name, host, generated string) *cubitdoc.Document {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	body, err := os.ReadFile(filepath.Join(root, "testdata", "cubit", name, "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if host != "lab" {
		text = strings.Replace(text, `"host": "lab"`, `"host": "`+host+`"`, 1)
	}
	if generated != "" {
		text = strings.ReplaceAll(text, "2026-01-15T12:00:00Z", generated)
	}
	doc, err := cubitdoc.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

//go:fix inline
func stampPtr(s string) *string { return new(s) }

// cubitRows is one Cubit state as the rows and block a summary would carry.
type cubitRows struct {
	rows  []Source
	block json.RawMessage
}

// cubitState builds one of the never-colours Cubit states.
func cubitState(t *testing.T, name string, now time.Time) cubitRows {
	t.Helper()
	switch name {
	case "absent":
		return cubitRows{}
	case "all hosts ok":
		return cubitRowsOf(t, []hostDoc{{"lab", cubitScan(t, "full", "lab"), now}, {"edge", cubitScan(t, "partial", "edge"), now}}, now)
	case "one host stale":
		return cubitRowsOf(t, []hostDoc{
			{"lab", cubitScan(t, "full", "lab"), now},
			{"edge", cubitScanAt(t, "partial", "edge", "2026-01-15T11:30:00Z"), now.Add(-30 * time.Minute)},
		}, now)
	case "one host unobserved":
		return cubitRowsOf(t, []hostDoc{
			{"lab", cubitScan(t, "full", "lab"), now},
			{"edge", cubitScan(t, "unobserved", "edge"), now},
		}, now)
	default: // no testimony, and a refused push leaves the same shape
		return cubitRowsOf(t, []hostDoc{{"lab", nil, time.Time{}}, {"edge", nil, time.Time{}}}, now)
	}
}

type hostDoc struct {
	host     string
	document *cubitdoc.Document
	received time.Time
}

// cubitRowsOf projects a set of hosts into sorted rows and the block.
func cubitRowsOf(t *testing.T, hosts []hostDoc, now time.Time) cubitRows {
	t.Helper()
	out := cubitRows{}
	entries := make([]cubitdoc.Host, 0, len(hosts))
	for _, h := range hosts {
		row, entry := FromCubit(h.host, h.document, h.received, nil, CubitStaleAfter, 10*time.Second, now)
		out.rows = append(out.rows, row)
		entries = append(entries, entry)
	}
	out.block = CubitBlock(entries)
	return out
}

// TestCubitNeverColours: whatever the Cubit state and whatever the authorities
// publish, the row and block change neither overall, verdicts, hosts nor the
// exit code. The same holds with Augur and Scry configured beside it.
func TestCubitNeverColours(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	seen := func(now time.Time) *AuthorityDocument {
		return &AuthorityDocument{Severity: "GREEN", Reasons: []string{}, GeneratedAt: now.Add(-time.Minute), ReceivedAt: now.Add(-time.Minute)}
	}
	colour := func(now time.Time, sev string) *AuthorityDocument {
		doc := seen(now)
		doc.Severity = sev
		return doc
	}
	staleDoc := func(now time.Time) *AuthorityDocument {
		return &AuthorityDocument{Severity: "GREEN", Reasons: []string{}, GeneratedAt: now.Add(-30 * time.Minute), ReceivedAt: now.Add(-30 * time.Minute)}
	}
	authorities := map[string]Authority{
		"GREEN":       {ID: "simplex", StaleAfter: 120 * time.Second, Document: colour(now, "GREEN")},
		"YELLOW":      {ID: "simplex", StaleAfter: 120 * time.Second, Document: colour(now, "YELLOW")},
		"RED":         {ID: "simplex", StaleAfter: 120 * time.Second, Document: colour(now, "RED")},
		"stale":       {ID: "simplex", StaleAfter: 120 * time.Second, Document: staleDoc(now)},
		"unavailable": {ID: "simplex", StaleAfter: 120 * time.Second, DetailCode: reasons.SourceUnavailable},
	}
	states := []string{"absent", "all hosts ok", "one host stale", "one host unobserved", "no testimony", "clock skew refused"}
	augur := Authority{ID: "augur", StaleAfter: 120 * time.Second, Document: seen(now)}
	scry := Source{ID: "scry", Kind: "scry", State: reasons.StateOK, ObservedAt: new("2026-01-15T11:59:00Z")}
	for name, authority := range authorities {
		for _, state := range states {
			for _, beside := range []struct {
				name string
				add  func(*Input)
			}{
				{"alone", func(*Input) {}},
				{"with augur and scry", func(in *Input) {
					in.Authorities = append(in.Authorities, augur)
					in.Sources = append(in.Sources, scry)
				}},
			} {
				t.Run(name+"/"+state+"/"+beside.name, func(t *testing.T) {
					base := Input{Authorities: []Authority{authority}, SkewBudget: 10 * time.Second}
					beside.add(&base)
					with := base
					cubit := cubitState(t, state, now)
					with.Sources = append(append([]Source{}, base.Sources...), cubit.rows...)
					with.Cubit = cubit.block
					want, got := Combine(base, now), Combine(with, now)
					if !reflect.DeepEqual(want.Overall, got.Overall) || !reflect.DeepEqual(want.Verdicts, got.Verdicts) ||
						!reflect.DeepEqual(want.Hosts, got.Hosts) || ExitCode(want) != ExitCode(got) {
						t.Fatalf("Cubit %s moved the document: overall %v/%v exit %d/%d", state, want.Overall, got.Overall, ExitCode(want), ExitCode(got))
					}
				})
			}
		}
	}
}

// TestCubitRowsAndBlock: one row per host, sorted by host, with the freshness
// fields; the block carries the projected entries in the same order.
func TestCubitRowsAndBlock(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	stale := cubitRowsOf(t, []hostDoc{
		{"lab", cubitScan(t, "full", "lab"), now},
		{"edge", cubitScanAt(t, "partial", "edge", "2026-01-15T11:30:00Z"), now.Add(-30 * time.Minute)},
	}, now)
	checkStaleRows(t, stale.rows)
	checkStaleBlock(t, stale.block)
	checkNoTestimony(t, cubitRowsOf(t, []hostDoc{{"lab", nil, time.Time{}}}, now))
}

func checkStaleRows(t *testing.T, rows []Source) {
	t.Helper()
	if len(rows) != 2 || rows[0].Host != "lab" || rows[1].Host != "edge" {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[0].State != reasons.StateOK || rows[0].ObservedAt == nil || rows[0].ReceivedAt == nil {
		t.Errorf("ok row = %+v", rows[0])
	}
	if rows[1].State != reasons.StateStale || rows[1].DetailCode == nil || *rows[1].DetailCode != reasons.SourceStale {
		t.Errorf("stale row = %+v", rows[1])
	}
}

func checkStaleBlock(t *testing.T, raw json.RawMessage) {
	t.Helper()
	var block CubitHosts
	if err := json.Unmarshal(raw, &block); err != nil {
		t.Fatal(err)
	}
	if len(block.Hosts) != 2 || block.Hosts[0].Host != "edge" || block.Hosts[1].Host != "lab" {
		t.Errorf("block hosts = %+v", block.Hosts)
	}
}

func checkNoTestimony(t *testing.T, none cubitRows) {
	t.Helper()
	if none.rows[0].State != reasons.StateUnavailable || none.rows[0].ObservedAt != nil || *none.rows[0].DetailCode != reasons.SourceUnavailable {
		t.Errorf("no-testimony row = %+v", none.rows[0])
	}
	if string(none.block) != `{"hosts":[{"host":"lab","observed":false}]}` {
		t.Errorf("no-testimony block = %s", none.block)
	}
}

// TestCubitUnobservedDocument: a document that observed nothing is an
// unavailable row and an entry with the flag and its time, never zero bytes.
func TestCubitUnobservedDocument(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	got := cubitRowsOf(t, []hostDoc{{"lab", cubitScan(t, "unobserved", "lab"), now}}, now)
	if got.rows[0].State != reasons.StateUnavailable || *got.rows[0].DetailCode != reasons.SourceUnavailable {
		t.Errorf("row = %+v", got.rows[0])
	}
	var block CubitHosts
	if err := json.Unmarshal(got.block, &block); err != nil {
		t.Fatal(err)
	}
	if block.Hosts[0].Observed || block.Hosts[0].GeneratedAt == "" || block.Hosts[0].Disk != nil {
		t.Errorf("entry = %+v", block.Hosts[0])
	}
}

// TestCubitStaleBoundaries: the row stands for the smaller of valid_for and 900
// seconds, and its two age conditions and the clock rule are exact.
func TestCubitStaleBoundaries(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	if CubitStaleAfter != 900*time.Second {
		t.Fatalf("CubitStaleAfter = %v", CubitStaleAfter)
	}
	cases := []struct {
		name      string
		receivedA time.Duration
		generated time.Duration
		state     string
		code      string
	}{
		{"fresh", 800 * time.Second, 800 * time.Second, reasons.StateOK, ""},
		{"age exactly the lifetime", 900 * time.Second, 900 * time.Second, reasons.StateOK, ""},
		{"generated exactly life and skew", 0, 910 * time.Second, reasons.StateOK, ""},
		{"stale by age", 901 * time.Second, 901 * time.Second, reasons.StateStale, reasons.SourceStale},
		{"generated under life and skew", 0, 909 * time.Second, reasons.StateOK, ""},
		{"generated over life and skew", 0, 911 * time.Second, reasons.StateStale, reasons.SourceStale},
		{"generated leads the clock", 0, -11 * time.Second, reasons.StateStale, reasons.ClockSkew},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc := cubitScanAt(t, "full", "lab", now.Add(-c.generated).Format("2006-01-02T15:04:05Z"))
			row, _ := FromCubit("lab", doc, now.Add(-c.receivedA), nil, CubitStaleAfter, 10*time.Second, now)
			if row.State != c.state {
				t.Fatalf("state %q, want %q (%+v)", row.State, c.state, row)
			}
			if c.code == "" && row.DetailCode != nil {
				t.Errorf("unexpected code %q", *row.DetailCode)
			}
			if c.code != "" && (row.DetailCode == nil || *row.DetailCode != c.code) {
				t.Errorf("code %v, want %q", row.DetailCode, c.code)
			}
		})
	}
}

// TestCubitWitnessNamesItsHost: each Cubit row is its own drift witness, so a
// drifting host is named and the other host is not blamed.
func TestCubitWitnessNamesItsHost(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	digestA, digestB := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	authority := Authority{ID: "simplex", StaleAfter: 120 * time.Second, Document: &AuthorityDocument{
		Severity: "GREEN", Reasons: []string{}, GeneratedAt: now.Add(-time.Minute), ReceivedAt: now.Add(-time.Minute),
		Declaration: &digestA,
	}}
	rows := []Source{
		{ID: "cubit", Kind: "cubit", Host: "lab", State: reasons.StateOK, Declaration: &digestB},
		{ID: "cubit", Kind: "cubit", Host: "edge", State: reasons.StateOK, Declaration: &digestA},
	}
	doc := Combine(Input{Authorities: []Authority{authority}, Sources: rows, Declaration: &digestA, SkewBudget: 10 * time.Second}, now)
	if doc.DeclarationDrift == nil {
		t.Fatal("no drift block")
	}
	subjects := map[string][]string{}
	for _, group := range doc.DeclarationDrift.ByDeclaration {
		subjects[group.Declaration] = group.Subjects
	}
	if got := subjects[digestB]; len(got) != 1 || got[0] != "cubit-lab" {
		t.Errorf("drifting subjects = %v, want cubit-lab", got)
	}
	if got := subjects[digestA]; len(got) != 2 || got[0] != "cubit-edge" || got[1] != "simplex" {
		t.Errorf("agreeing subjects = %v, want cubit-edge and simplex", got)
	}
}

// TestCubitRowWithoutAHostIsNotAWitness: a row that cannot name its host is not
// a drift witness, and a malformed witness id never appears.
func TestCubitRowWithoutAHostIsNotAWitness(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	digestA, digestB := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	authority := Authority{ID: "simplex", StaleAfter: 120 * time.Second, Document: &AuthorityDocument{
		Severity: "GREEN", Reasons: []string{}, GeneratedAt: now.Add(-time.Minute), ReceivedAt: now.Add(-time.Minute),
		Declaration: &digestA,
	}}
	rows := []Source{{ID: "cubit", Kind: "cubit", State: reasons.StateOK, Declaration: &digestB}}
	doc := Combine(Input{Authorities: []Authority{authority}, Sources: rows, Declaration: &digestA, SkewBudget: 10 * time.Second}, now)
	if doc.DeclarationDrift == nil {
		t.Fatal("no drift block")
	}
	if len(doc.DeclarationDrift.Undeclared) != 0 || doc.DeclarationDrift.Drifted {
		t.Fatalf("an unnamed row became drift: %+v", doc.DeclarationDrift)
	}
	for _, group := range doc.DeclarationDrift.ByDeclaration {
		for _, subject := range group.Subjects {
			if subject == "" || subject == "cubit-" {
				t.Fatalf("a malformed subject %q", subject)
			}
		}
	}
}

// TestCubitValidForShortensTheLifetime: eff_valid_for is the smaller of the
// document's valid_for and the source's stale_after.
func TestCubitValidForShortensTheLifetime(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	validFor := 600
	for name, age := range map[string]time.Duration{"inside valid_for": 599 * time.Second, "past valid_for": 601 * time.Second} {
		t.Run(name, func(t *testing.T) {
			generated := now.Add(-age)
			doc := &cubitdoc.Document{Host: "lab", Observed: true, GeneratedAt: generated, GeneratedAtText: stamp(generated), ValidFor: &validFor, Roots: []cubitdoc.Root{}}
			row, _ := FromCubit("lab", doc, generated, nil, CubitStaleAfter, 10*time.Second, now)
			want := reasons.StateOK
			if age > 600*time.Second {
				want = reasons.StateStale
			}
			if row.State != want {
				t.Fatalf("state %q, want %q (%+v)", row.State, want, row)
			}
		})
	}
}

// TestCubitReceivedAtIsClampedToNow: a sighting cannot be later than the clock,
// so a caller told a future instant records now.
func TestCubitReceivedAtIsClampedToNow(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	row, _ := FromCubitEntry("lab", true, now.Add(-time.Minute), nil, nil, cubitdoc.Unobserved("lab"), nil, now.Add(time.Hour), CubitStaleAfter, 10*time.Second, now)
	if row.ReceivedAt == nil || *row.ReceivedAt != stamp(now) {
		t.Fatalf("received_at = %v, want %s", row.ReceivedAt, stamp(now))
	}
}
