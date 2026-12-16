package summary_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// goldenHosts is the three-host mesh most goldens carry.
func goldenHosts() []simplexdoc.Host {
	return []simplexdoc.Host{
		host("edge", green),
		host("lab", green),
		host("spoke", green, "expected_dark", "tcp_connect_refused", "tcp_connect_ok"),
	}
}

func goldenSimplex(severity string) summary.Authority {
	return withPlace(ok("simplex", severity), "ok", goldenHosts()...)
}

// row is an informational or backend row that could not be read.
func row(id string) summary.Source {
	return summary.Source{ID: id, Kind: id, State: "unavailable"}
}

// augurFromCase reads one vendored Augur case as it stands at the golden clock,
// with the block the mapping projects from it.
func augurFromCase(t *testing.T, name string) (summary.Authority, json.RawMessage) {
	t.Helper()
	return augurCaseAt(t, name, clock)
}

// carryScry adds an informational source's row and block to an input, as the
// command does for a configured sources[] entry.
func carryScry(in summary.Input, row summary.Source, block json.RawMessage) summary.Input {
	in.Sources = append(append([]summary.Source{}, in.Sources...), row)
	in.Scry = block
	return in
}

// withBlock carries a data block into an input.
func withBlock(in summary.Input, block json.RawMessage) summary.Input {
	in.Augur = block
	return in
}

// goldenInputs holds what each golden is built from, written from the case's
// description and not read back from its document.
func goldenInputs(t *testing.T) map[string]summary.Input {
	t.Helper()
	augurGreen, greenBlock := augurFromCase(t, "green-watchdog-only")
	augurRed, redBlock := augurFromCase(t, "blind-unreachable")
	augurYellow, yellowBlock := augurFromCase(t, "unmapped-host")
	augurBlind, blindBlock := augurFromCase(t, "blind-unreachable")

	late := stale("simplex", green)
	late.Document.GeneratedAt, late.Document.ReceivedAt = ago(180), ago(180)

	major := gone("simplex")
	major.DetailCode = "schema_major"

	blind := withPlace(ok("simplex", red), "blind", host("edge", red, "vantage_blind"), host("lab", red, "vantage_blind"))
	both := withPlace(ok("simplex", yellow), "unchecked",
		host("edge", yellow, "tcp_connect_ok", "prom_pair_degraded"), host("lab", green))

	grafana := input(goldenSimplex(green))
	grafana.Sources = []summary.Source{row("grafana")}
	// A Scry source Vigil cannot read: the row and the minimal block the
	// command builds for a missing file.
	scryMissing, missingBlock := scryRefused(t, reasons.SourceUnavailable)
	scryGreen, greenScry := scryCase(t, "green", clock)
	scryRed, redScry := scryCase(t, "red", clock)
	scryUnobserved, unobservedScry := scryCase(t, "unobserved-auth", clock)
	scryStale, staleScry := scryCase(t, "green", ago(600))

	scry := carryScry(input(goldenSimplex(green)), scryMissing, missingBlock)
	cubitAt := "2026-01-15T12:00:00Z"
	cubitRows := []summary.Source{
		{ID: "cubit", Kind: "cubit", Host: "edge", State: "unavailable", DetailCode: new("source_unavailable")},
		{ID: "cubit", Kind: "cubit", Host: "lab", State: "ok", ObservedAt: &cubitAt, LastOK: &cubitAt, ReceivedAt: &cubitAt, ValidFor: new(1800)},
	}
	cubitBlock := json.RawMessage(`{"hosts":[{"host":"edge","observed":false},{"host":"lab","observed":true,"generated_at":"2026-01-15T12:00:00Z","disk":{"roots":[]}}]}`)
	cubit := input(goldenSimplex(green))
	cubit.Sources = append(append([]summary.Source{}, cubit.Sources...), cubitRows...)
	cubit.Cubit = cubitBlock
	return map[string]summary.Input{
		"all-unavailable":          input(gone("simplex"), gone("augur")),
		"augur-blind-unreachable":  withBlock(input(goldenSimplex(green), augurBlind), blindBlock),
		"augur-unavailable":        input(goldenSimplex(green), gone("augur")),
		"augur-unmapped-alert":     withBlock(input(goldenSimplex(green), augurYellow), yellowBlock),
		"cubit-observing":          cubit,
		"grafana-down":             grafana,
		"multi-vantage":            input(multiVantageAuthority(vantage("edge", green, goldenHosts()...), vantage("lab", green, goldenHosts()...))),
		"schema-major-mismatch":    withBlock(input(major, augurGreen), greenBlock),
		"scry-green":               carryScry(input(goldenSimplex(green)), scryGreen, greenScry),
		"scry-red":                 carryScry(input(goldenSimplex(green)), scryRed, redScry),
		"scry-stale":               carryScry(input(goldenSimplex(green)), scryStale, staleScry),
		"scry-unobserved":          scry,
		"scry-unobserved-fresh":    carryScry(input(goldenSimplex(green)), scryUnobserved, unobservedScry),
		"signal-present":           input(goldenSimplex(green)),
		"simplex-green":            input(goldenSimplex(green)),
		"simplex-stale-green":      input(withPlace(late, "ok", goldenHosts()...)),
		"simplex-yellow-augur-red": withBlock(input(both, augurRed), redBlock),
		"vantage-blind":            input(blind),
	}
}

// additive are the members the goldens predate. They are checked by the
// freshness and drift tests; here they are set aside, and nothing else is.
var additive = []string{"received_at", "valid_for", "declaration", "declaration_drift"}

func strip(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	for _, key := range additive {
		delete(doc, key)
	}
	for _, list := range []string{"verdicts", "sources"} {
		items, isList := doc[list].([]any)
		if !isList {
			t.Fatalf("%s is not a list", list)
		}
		for _, item := range items {
			entry, isObject := item.(map[string]any)
			if !isObject {
				t.Fatalf("%s holds a non-object", list)
			}
			for _, key := range additive {
				delete(entry, key)
			}
		}
	}
	return doc
}

// TestGoldens builds every golden under testdata/summary, found rather than
// listed, so a new one without an input fails.
func TestGoldens(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "testdata", "summary")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read the goldens: %v", err)
	}
	inputs := goldenInputs(t)
	if len(entries) != 18 || len(inputs) != 18 {
		t.Fatalf("%d goldens and %d inputs, want 18 of each", len(entries), len(inputs))
	}
	for _, entry := range entries {
		name := entry.Name()
		t.Run(name, func(t *testing.T) {
			in, known := inputs[name]
			if !known {
				t.Fatal("no input for this golden")
			}
			body, err := os.ReadFile(filepath.Join(dir, name, "document.json"))
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			for _, key := range additive {
				if strings.Contains(string(body), `"`+key+`"`) {
					t.Fatalf("the golden now carries %s, which this test would set aside", key)
				}
			}
			var want map[string]any
			if err := json.Unmarshal(body, &want); err != nil {
				t.Fatalf("decode: %v", err)
			}
			doc := summary.Combine(in, clock)
			if got := strip(t, emit(t, doc)); !reflect.DeepEqual(got, want) {
				encoded, err := json.Marshal(got)
				if err != nil {
					t.Fatalf("encode: %v", err)
				}
				t.Errorf("built\n%s\nwant\n%s", encoded, body)
			}
			code, err := os.ReadFile(filepath.Join(dir, name, "expected_exit"))
			if err != nil {
				t.Fatalf("read expected_exit: %v", err)
			}
			if got := strconv.Itoa(summary.ExitCode(doc)); got != strings.TrimSpace(string(code)) {
				t.Errorf("exit %s, want %s", got, code)
			}
		})
	}
}

// TestVendoredSimplexCases runs every vendored case through the reader and the
// combiner: a fresh document's colour is the summary's, and no file means no
// verdict.
func TestVendoredSimplexCases(t *testing.T) {
	dir, err := filepath.Abs(filepath.Join(repoRoot(t), "testdata", "simplex"))
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read the cases: %v", err)
	}
	cases := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		cases++
		t.Run(entry.Name(), func(t *testing.T) {
			seen, readErr := simplexdoc.Read(t.Context(), filepath.Join(dir, entry.Name(), "document.json"), time.Now())
			var now time.Time
			if readErr == nil {
				now = seen.Document.GeneratedAt
				seen.ReceivedAt = now
			}
			doc := summary.Combine(input(summary.FromSimplex(seen, readErr, 120*time.Second)), now.Add(time.Second))
			emit(t, doc)
			if readErr != nil {
				if doc.Overall != nil || summary.ExitCode(doc) != 4 || doc.Vantage != nil || len(doc.Hosts) != 0 {
					t.Errorf("no document gave %s %+v", overall(doc), doc.Vantage)
				}
				return
			}
			if overall(doc) != seen.Document.Overall || doc.Verdicts[0].State != "ok" {
				t.Errorf("overall %s state %s, the document says %s", overall(doc), doc.Verdicts[0].State, seen.Document.Overall)
			}
			if !reflect.DeepEqual(doc.Hosts, seen.Document.Hosts) || doc.Vantage == nil || *doc.Vantage != seen.Document.Vantage {
				t.Errorf("hosts or vantage were not carried as published")
			}
			if !reflect.DeepEqual(doc.Verdicts[0].ValidFor, seen.Document.ValidFor) {
				t.Errorf("valid_for = %v, want the producer's %v", doc.Verdicts[0].ValidFor, seen.Document.ValidFor)
			}
		})
	}
	if cases != 13 {
		t.Errorf("%d cases, want 13", cases)
	}
}
