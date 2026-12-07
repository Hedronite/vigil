package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/summary"
)

const (
	// pinned is 30s after the vendored documents were generated.
	pinned = "2026-11-13T18:00:30Z"
	// pathMarker is in every path a test reads, so any echo of a path shows.
	pathMarker = "private-pathMarker"

	digestA = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digestB = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	summaryConfig = `apiVersion: vigil.config/v0
authorities:
  - id: simplex
    path_ref: env:VIGIL_TEST_SIMPLEX
`
)

var generated = time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)

func writeText(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

func vendoredDoc(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "testdata", "simplex", name, "document.json"))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(body)
}

// publish puts a document where env:VIGIL_TEST_SIMPLEX points, stamped as
// written at modified.
func publish(t *testing.T, body string, modified time.Time) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), pathMarker)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(dir, "simplex.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	t.Setenv("VIGIL_TEST_SIMPLEX", path)
	return path
}

// summarise runs `simplex summary --json` and holds stdout to the schema.
func summarise(t *testing.T, config string, more ...string) (int, summary.Document, string) {
	t.Helper()
	args := append([]string{"simplex", "summary", "--config", writeText(t, "config.yaml", config), "--json"}, more...)
	code, out, errs := live(t, args...)
	if errs != "" {
		t.Fatalf("exit %d with stderr %q", code, errs)
	}
	if strings.Contains(out, pathMarker) {
		t.Errorf("stdout names a path: %s", out)
	}
	if strings.Count(out, "\n") != 1 {
		t.Fatalf("stdout is not one line: %q", out)
	}
	var raw any
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatalf("stdout is not JSON: %v", err)
	}
	if err := loadSchema(t, "vigil.summary.v0.schema.json").Validate(raw); err != nil {
		t.Fatalf("stdout is not vigil.summary/v0: %v\n%s", err, out)
	}
	var doc summary.Document
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return code, doc, out
}

func colour(doc summary.Document) string {
	if doc.Overall == nil {
		return "null"
	}
	return *doc.Overall
}

// TestSimplexSummaryVerdicts: the exit code is the document's colour, and the
// config's bounds are the ones applied.
func TestSimplexSummaryVerdicts(t *testing.T) {
	declare := func(digest string) string {
		return strings.Replace(vendoredDoc(t, "green"), `"declaration": null`, `"declaration": "`+digest+`"`, 1)
	}
	cases := []struct {
		name    string
		config  string
		doc     string
		now     string
		written time.Duration // after generated_at
		exit    int
		overall string
		state   string
		reasons []string
	}{
		{name: "green", exit: 0, overall: "GREEN", state: "ok", reasons: []string{}},
		{name: "yellow", doc: vendoredDoc(t, "one-prom-down"), exit: 1, overall: "YELLOW", state: "ok", reasons: []string{}},
		{name: "red", doc: vendoredDoc(t, "both-prom-down"), exit: 2, overall: "RED", state: "ok", reasons: []string{}},
		{name: "blind vantage", doc: vendoredDoc(t, "blind"), exit: 2, overall: "RED", state: "ok", reasons: []string{}},
		{name: "stale green", now: "2026-11-13T18:10:00Z", exit: 1, overall: "YELLOW", state: "stale", reasons: []string{"source_stale"}},
		{name: "stale red", doc: vendoredDoc(t, "blind"), now: "2026-11-13T18:10:00Z", exit: 2, overall: "RED", state: "stale", reasons: []string{"source_stale"}},
		{name: "global stale_after", config: summaryConfig + "freshness:\n  stale_after: 20s\n", exit: 1, overall: "YELLOW", state: "stale", reasons: []string{"source_stale"}},
		{name: "authority stale_after", config: summaryConfig + "    stale_after: 20s\n", exit: 1, overall: "YELLOW", state: "stale", reasons: []string{"source_stale"}},
		{name: "authority overrides global", config: summaryConfig + "    stale_after: 600s\nfreshness:\n  stale_after: 20s\n", exit: 0, overall: "GREEN", state: "ok", reasons: []string{}},
		{name: "clock skew colours nothing", now: "2026-11-13T18:01:10Z", written: time.Minute, exit: 0, overall: "GREEN", state: "ok", reasons: []string{"clock_skew"}},
		{name: "skew budget from config", config: summaryConfig + "freshness:\n  skew_budget: 300s\n", now: "2026-11-13T18:01:10Z", written: time.Minute, exit: 0, overall: "GREEN", state: "ok", reasons: []string{}},
		{name: "same declaration", config: summaryConfig + "declaration: " + digestA + "\n", doc: declare(digestA), exit: 0, overall: "GREEN", state: "ok", reasons: []string{}},
		{name: "drift", config: summaryConfig + "declaration: " + digestA + "\n", doc: declare(digestB), exit: 1, overall: "YELLOW", state: "ok", reasons: []string{"declaration_drift"}},
		{name: "drift has no grace window here", config: summaryConfig + "declaration: " + digestA + "\nfreshness:\n  declaration_grace_s: 86400\n", doc: declare(digestB), exit: 1, overall: "YELLOW", state: "ok", reasons: []string{"declaration_drift"}},
		{name: "no reference, no drift", doc: declare(digestB), exit: 0, overall: "GREEN", state: "ok", reasons: []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			config, body, now := tc.config, tc.doc, tc.now
			if config == "" {
				config = summaryConfig
			}
			if body == "" {
				body = vendoredDoc(t, "green")
			}
			if now == "" {
				now = pinned
			}
			publish(t, body, generated.Add(tc.written))
			code, doc, _ := summarise(t, config, "--now", now)
			if code != tc.exit || colour(doc) != tc.overall {
				t.Errorf("exit %d overall %s, want %d %s", code, colour(doc), tc.exit, tc.overall)
			}
			if len(doc.Verdicts) != 1 || doc.Verdicts[0].Source != "simplex" {
				t.Fatalf("verdicts = %+v, want simplex alone", doc.Verdicts)
			}
			if v := doc.Verdicts[0]; v.State != tc.state || !slices.Equal(v.Reasons, tc.reasons) {
				t.Errorf("verdict %s %v, want %s %v", v.State, v.Reasons, tc.state, tc.reasons)
			}
			if doc.GeneratedAt != now || len(doc.Sources) != 1 || len(doc.Hosts) == 0 || doc.Vantage == nil {
				t.Errorf("document = %+v", doc)
			}
			if doc.DeclarationDrift == nil || doc.DeclarationDrift.InGrace {
				t.Errorf("drift = %+v, want a block with no grace window", doc.DeclarationDrift)
			}
		})
	}
}

const augurAuthority = "  - id: augur\n    path_ref: env:VIGIL_TEST_AUGUR\n"

// scrySource is the config entry for Scry: an informational source, not an
// authority, so it sits under sources[] and never in verdicts[].
const scrySource = "sources:\n  - id: scry\n    path_ref: env:VIGIL_TEST_SCRY\n"

// vendoredScry is one vendored Scry status document.
func vendoredScry(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "testdata", "scry", name, "status.json"))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(body)
}

// publishScry puts a status document where env:VIGIL_TEST_SCRY points, stamped
// as written at modified.
func publishScry(t *testing.T, body string, modified time.Time) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), pathMarker)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(dir, "status.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	t.Setenv("VIGIL_TEST_SCRY", path)
}

// freshScry is a vendored Scry document re-stamped at at, so the case is fresh
// where the command reads it.
func freshScry(t *testing.T, name string, at time.Time) string {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(vendoredScry(t, name)), &doc); err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	doc["generated_at"] = at.UTC().Format(time.RFC3339Nano)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("encode %s: %v", name, err)
	}
	return string(out)
}

// withoutAdditive drops the members the summary goldens predate.
func withoutAdditive(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	objects := []map[string]any{doc}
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
			objects = append(objects, entry)
		}
	}
	for _, object := range objects {
		for _, key := range []string{"received_at", "valid_for", "declaration", "declaration_drift"} {
			delete(object, key)
		}
	}
	return doc
}

// freshAugur is a vendored Augur verdict re-stamped at at, so the case is
// fresh where the command reads it. The bytes are the vendored case's; only
// generated_at moves, because the vendored cases are stamped months before the
// pinned clock.
func freshAugur(t *testing.T, name string, at time.Time) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "testdata", "augur", name, "verdict.json"))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	doc["generated_at"] = at.UTC().Format(time.RFC3339Nano)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("encode %s: %v", name, err)
	}
	return string(out)
}

// publishAugur puts a verdict where env:VIGIL_TEST_AUGUR points, stamped as
// written at modified, so the sighting and the document agree.
func publishAugur(t *testing.T, body string, modified time.Time) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), pathMarker)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	path := filepath.Join(dir, "verdict.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	t.Setenv("VIGIL_TEST_AUGUR", path)
}

// TestSimplexSummaryConfiguredScry: a configured Scry source adds one sources[]
// row and the scry{} block, and nothing else. It never enters verdicts[].
func TestSimplexSummaryConfiguredScry(t *testing.T) {
	publish(t, vendoredDoc(t, "green"), generated)
	t.Run("a fresh file", func(t *testing.T) {
		publishScry(t, freshScry(t, "green", generated), generated)
		code, doc, _ := summarise(t, summaryConfig+scrySource, "--now", pinned)
		if code != exitcode.Green || colour(doc) != "GREEN" {
			t.Fatalf("exit %d overall %s, want 0 GREEN", code, colour(doc))
		}
		if len(doc.Verdicts) != 1 || doc.Verdicts[0].Source != "simplex" {
			t.Fatalf("verdicts = %+v, want simplex alone", doc.Verdicts)
		}
		var row *summary.Source
		for i := range doc.Sources {
			if doc.Sources[i].ID == "scry" {
				row = &doc.Sources[i]
			}
		}
		if row == nil || row.Kind != "scry" || row.State != "ok" || row.LastOK == nil || row.ReceivedAt == nil {
			t.Fatalf("scry row = %+v", row)
		}
		if !bytes.Contains(doc.Scry, []byte(`"severity":"GREEN"`)) || !bytes.Contains(doc.Scry, []byte(`"counts"`)) {
			t.Errorf("block = %s, want the published GREEN with counts", doc.Scry)
		}
	})

	t.Run("a red cluster is not a verdict", func(t *testing.T) {
		publishScry(t, freshScry(t, "red", generated), generated)
		code, doc, _ := summarise(t, summaryConfig+scrySource, "--now", pinned)
		if code != exitcode.Green || colour(doc) != "GREEN" {
			t.Fatalf("exit %d overall %s, want 0 GREEN: Scry never colours", code, colour(doc))
		}
		if !bytes.Contains(doc.Scry, []byte(`"severity":"RED"`)) {
			t.Errorf("block = %s, want the published RED", doc.Scry)
		}
	})

	t.Run("a missing file", func(t *testing.T) {
		t.Setenv("VIGIL_TEST_SCRY", filepath.Join(t.TempDir(), pathMarker, "none.json"))
		code, doc, _ := summarise(t, summaryConfig+scrySource, "--now", pinned)
		if code != exitcode.Green || colour(doc) != "GREEN" {
			t.Fatalf("exit %d overall %s, want 0 GREEN", code, colour(doc))
		}
		var missing *summary.Source
		for i := range doc.Sources {
			if doc.Sources[i].ID == "scry" {
				missing = &doc.Sources[i]
			}
		}
		if missing == nil {
			t.Fatalf("no scry row in %+v", doc.Sources)
		}
		if missing.State != "unavailable" || missing.DetailCode == nil || *missing.DetailCode != "source_unavailable" {
			t.Errorf("scry row = %+v", missing)
		}
		if string(doc.Scry) != `{"observed":false}` {
			t.Errorf("block = %s, want the minimal one", doc.Scry)
		}
	})
}

// TestSimplexSummaryIgnoresASourcelessEntry: a configured cubit source adds
// nothing to the document. A Cubit row is V5b work, and at 0555760 the entry
// changed no byte.
func TestSimplexSummaryIgnoresASourcelessEntry(t *testing.T) {
	publish(t, vendoredDoc(t, "green"), generated)
	// The path holds a real Scry document, so a source that wrongly gained a
	// row would read it and show.
	t.Setenv("VIGIL_TEST_CUBIT", writeText(t, "cubit.json", vendoredScry(t, "green")))
	withCubit := summaryConfig + "sources:\n  - id: cubit\n    path_ref: env:VIGIL_TEST_CUBIT\n"
	codePlain, _, plain := summarise(t, summaryConfig, "--now", pinned)
	codeCubit, _, cubit := summarise(t, withCubit, "--now", pinned)
	if codePlain != codeCubit {
		t.Errorf("exit %d with a cubit source, %d without", codeCubit, codePlain)
	}
	if plain != cubit {
		t.Errorf("a cubit source changed the document:\n%s\nwant\n%s", cubit, plain)
	}
}

// TestSimplexSummaryConfiguredAugur: Augur is an authority like Simplex. Its
// entry keeps the colour and the reasons it published, its row sits beside
// Simplex's, and its block is the projection of the file. The state is Vigil's
// own reading of the file: a fresh RED observability_blind reads ok.
func TestSimplexSummaryConfiguredAugur(t *testing.T) {
	publish(t, vendoredDoc(t, "green"), generated)
	t.Setenv("VIGIL_TEST_AUGUR", filepath.Join(t.TempDir(), pathMarker, "none.json"))
	t.Run("no file leaves the golden alone", func(t *testing.T) {
		code, doc, out := summarise(t, summaryConfig+augurAuthority, "--now", "2026-11-13T18:00:00Z")
		golden, err := os.ReadFile(filepath.Join("..", "..", "testdata", "summary", "augur-unavailable", "document.json"))
		if err != nil {
			t.Fatalf("read the golden: %v", err)
		}
		if got, want := withoutAdditive(t, []byte(out)), withoutAdditive(t, golden); !reflect.DeepEqual(got, want) {
			t.Errorf("built %v\nwant  %v", got, want)
		}
		if code != exitcode.Yellow {
			t.Errorf("exit %d, want %d", code, exitcode.Yellow)
		}
		if doc.Augur != nil {
			t.Errorf("augur block = %s, want none", doc.Augur)
		}
	})

	for _, tc := range []struct {
		name     string
		caseName string
		at       time.Time
		body     string
		exit     int
		overall  string
		state    string
		reasons  []string
	}{
		{name: "green beside green", caseName: "green-watchdog-only", at: generated, exit: 0, overall: "GREEN",
			state: "ok", reasons: []string{"watchdog_only"}},
		{name: "a fresh red observability_blind reads ok", caseName: "blind-unreachable", at: generated, exit: 2, overall: "RED",
			state: "ok", reasons: []string{"alertmanager_unreachable", "observability_blind", "watchdog_missing"}},
		{name: "an old file is stale and keeps its colour", caseName: "red-escalated", at: generated.Add(-time.Hour), exit: 2,
			overall: "RED", state: "stale", reasons: []string{"source_stale"}},
		{name: "an unknown major", body: `{"apiVersion":"augur.verdict/v1"}`, exit: 1, overall: "YELLOW",
			state: "unavailable", reasons: []string{"authority_unavailable"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			if tc.caseName != "" {
				body = freshAugur(t, tc.caseName, tc.at)
			}
			publishAugur(t, body, tc.at)
			code, doc, _ := summarise(t, summaryConfig+augurAuthority, "--now", pinned)
			if code != tc.exit || colour(doc) != tc.overall {
				t.Fatalf("exit %d overall %s, want %d %s", code, colour(doc), tc.exit, tc.overall)
			}
			var augur *summary.Verdict
			for i := range doc.Verdicts {
				if doc.Verdicts[i].Source == "augur" {
					augur = &doc.Verdicts[i]
				}
			}
			if augur == nil {
				t.Fatal("no augur verdict")
			}
			if augur.State != tc.state || !slices.Equal(augur.Reasons, tc.reasons) {
				t.Errorf("augur verdict %s %v, want %s %v", augur.State, augur.Reasons, tc.state, tc.reasons)
			}
			// hosts[] stays Simplex only, whatever Augur says.
			for _, h := range doc.Hosts {
				if h.Source != "simplex" {
					t.Errorf("host %+v did not come from Simplex", h)
				}
			}
			if tc.state == "unavailable" {
				if doc.Augur != nil || augur.Severity != nil || augur.ObservedAt != nil {
					t.Errorf("an unreadable Augur carried %+v and block %s", augur, doc.Augur)
				}
				return
			}
			if doc.Augur == nil {
				t.Fatal("no augur block for a readable file")
			}
			if augur.Severity == nil || *augur.Severity != tc.overall || augur.ObservedAt == nil {
				t.Errorf("augur verdict = %+v", augur)
			}
		})
	}

	// Config order is kept, Augur first included.
	publishAugur(t, freshAugur(t, "green-watchdog-only", generated), generated)
	augurFirst := strings.Replace(summaryConfig, "authorities:\n", "authorities:\n"+augurAuthority, 1)
	code, doc, _ := summarise(t, augurFirst, "--now", pinned)
	var order []string
	for _, v := range doc.Verdicts {
		order = append(order, v.Source)
	}
	if code != exitcode.Green || !slices.Equal(order, []string{"augur", "simplex"}) {
		t.Errorf("exit %d verdicts %v, want 0 [augur simplex]", code, order)
	}

	// A target Augur publishes reaches the CLI's summary document: it rides
	// augur.alerts[] and is omitted from every alert that does not carry one.
	publishAugur(t, freshAugur(t, "multi-target", generated), generated)
	code, doc, out := summarise(t, summaryConfig+augurAuthority, "--now", pinned)
	if code != exitcode.Red {
		t.Fatalf("target case: exit %d, want %d", code, exitcode.Red)
	}
	var block struct {
		Alerts []struct {
			Name   string `json:"name"`
			Target string `json:"target"`
		} `json:"alerts"`
	}
	if err := json.Unmarshal(doc.Augur, &block); err != nil {
		t.Fatalf("decode the block: %v", err)
	}
	if len(block.Alerts) != 2 || block.Alerts[0].Target != "/Volumes/Image" || block.Alerts[1].Target != "/Volumes/Media" {
		t.Fatalf("alerts = %+v, want both targets in order", block.Alerts)
	}
	if !strings.Contains(out, `"target":"/Volumes/Image"`) || !strings.Contains(out, `"target":"/Volumes/Media"`) {
		t.Errorf("the CLI document does not carry the targets: %s", out)
	}
}

// TestSimplexSummaryUnavailable: with nothing readable there is no colour. The
// document is still printed, the exit is 4 and no path is named anywhere.
func TestSimplexSummaryUnavailable(t *testing.T) {
	green := vendoredDoc(t, "green")
	cases := []struct {
		name   string
		config string
		setup  func(t *testing.T)
		code   string
	}{
		{name: "missing file", setup: func(t *testing.T) {
			t.Setenv("VIGIL_TEST_SIMPLEX", filepath.Join(t.TempDir(), pathMarker, "none.json"))
		}},
		{name: "variable not set", config: strings.Replace(summaryConfig, "VIGIL_TEST_SIMPLEX", "VIGIL_TEST_UNSET", 1)},
		{name: "literal path_ref", config: strings.Replace(summaryConfig, "env:VIGIL_TEST_SIMPLEX", "/nonexistent/"+pathMarker+"/simplex.json", 1)},
		{name: "relative value", setup: func(t *testing.T) { t.Setenv("VIGIL_TEST_SIMPLEX", pathMarker+"/simplex.json") }},
		{name: "malformed", setup: func(t *testing.T) { publish(t, "{", generated) }},
		{name: "a directory", setup: func(t *testing.T) { t.Setenv("VIGIL_TEST_SIMPLEX", filepath.Dir(publish(t, green, generated))) }},
		{name: "unobserved green", setup: func(t *testing.T) {
			publish(t, strings.Replace(green, `"observed": true`, `"observed": false`, 1), generated)
		}},
		{name: "another major", code: "schema_major", setup: func(t *testing.T) {
			publish(t, strings.Replace(green, "simplex.probe/v0", "simplex.probe/v1", 1), generated)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			config, want := tc.config, tc.code
			if config == "" {
				config = summaryConfig
			}
			if want == "" {
				want = "source_unavailable"
			}
			if tc.setup != nil {
				tc.setup(t)
			}
			code, doc, _ := summarise(t, config, "--now", pinned)
			if code != exitcode.Unavailable || doc.Overall != nil || doc.Vantage != nil || len(doc.Hosts) != 0 {
				t.Fatalf("exit %d overall %s %+v", code, colour(doc), doc)
			}
			if v := doc.Verdicts[0]; v.State != "unavailable" || v.Severity != nil {
				t.Errorf("verdict = %+v", v)
			}
			if got := doc.Sources[0].DetailCode; got == nil || *got != want {
				t.Errorf("detail_code = %v, want %s", got, want)
			}

			// The table form says the same and names no path either.
			tcode, out, errs := live(t, "simplex", "summary", "--config", writeText(t, "config.yaml", config), "--now", pinned)
			if tcode != exitcode.Unavailable || errs != "" || !strings.Contains(out, want) || strings.Contains(out, pathMarker) {
				t.Errorf("table: exit %d stderr %q stdout %q", tcode, errs, out)
			}
		})
	}
}

// TestSimplexSummaryErrors: a command that cannot build a verdict prints one
// error line and nothing on stdout, and never exits as one.
func TestSimplexSummaryErrors(t *testing.T) {
	publish(t, vendoredDoc(t, "green"), generated)
	good := writeText(t, "config.yaml", summaryConfig)
	cases := []struct {
		name string
		args []string
		exit int
		code string
	}{
		{"no config", nil, 3, "missing_config"},
		{"no such config", []string{"--config", filepath.Join(t.TempDir(), pathMarker+".yaml")}, 3, "config_invalid"},
		{"invalid config", []string{"--config", writeText(t, "bad.yaml", summaryConfig+"nope: 1\n")}, 3, "config_invalid"},
		{"no simplex authority", []string{"--config", writeText(t, "augur.yaml", strings.Replace(summaryConfig, "id: simplex", "id: augur", 1))}, 3, "missing_authority"},
		{"wildcard listen", []string{"--config", writeText(t, "wild.yaml", summaryConfig+"listen: 0.0.0.0:10082\n")}, 5, "wildcard_listen"},
		{"bad overlay", []string{"--config", good, "--overlay", writeText(t, "overlay.yaml", "apiVersion: nope\n")}, 3, "overlay_invalid"},
		{"missing overlay file", []string{"--config", good, "--overlay", filepath.Join(t.TempDir(), "none.yaml")}, 3, "overlay_invalid"},
		{"bad now", []string{"--config", good, "--now", "yesterday"}, 3, "usage"},
		{"url config", []string{"--config", "https://example.invalid/config"}, 3, "usage"},
		{"extra argument", []string{"--config", good, "extra"}, 3, "usage"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, form := range [][]string{nil, {"--json"}} {
				args := append(append([]string{"simplex", "summary"}, tc.args...), form...)
				code, out, errs := live(t, args...)
				if code != tc.exit || out != "" {
					t.Fatalf("exit %d stdout %q, want %d and nothing", code, out, tc.exit)
				}
				if got := oneErrorLine(t, tc.name, errs); got != tc.code {
					t.Errorf("code %q, want %q", got, tc.code)
				}
				if strings.Contains(errs, pathMarker) || strings.Contains(errs, "example.invalid") {
					t.Errorf("stderr repeats input: %q", errs)
				}
			}
		})
	}
	code, out, errs := live(t, "simplex")
	if code != exitcode.Usage || out != "" || oneErrorLine(t, "simplex", errs) != "usage" {
		t.Errorf("a bare group: exit %d stdout %q", code, out)
	}
}

// TestSimplexSummaryTable: the default output is the rendered document, with no
// path in it.
func TestSimplexSummaryTable(t *testing.T) {
	publish(t, vendoredDoc(t, "blind"), generated)
	code, out, errs := live(t, "simplex", "summary", "--config", writeText(t, "config.yaml", summaryConfig), "--now", pinned)
	if code != exitcode.Red || errs != "" {
		t.Fatalf("exit %d stderr %q", code, errs)
	}
	for _, want := range []string{"OVERALL", "RED", "VANTAGE_STATUS", "blind", "vantage_blind", "SOURCE", "HOST", "simplex"} {
		if !strings.Contains(out, want) {
			t.Errorf("the table lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, pathMarker) || strings.Contains(out, "{") {
		t.Errorf("the table holds a path or raw JSON:\n%s", out)
	}
}

// TestSimplexSummaryClock: --now pins both the document and the ages, and
// without it the real clock is used.
func TestSimplexSummaryClock(t *testing.T) {
	publish(t, vendoredDoc(t, "green"), generated)
	_, _, first := summarise(t, summaryConfig, "--now", pinned)
	_, _, second := summarise(t, summaryConfig, "--now", pinned)
	if first != second {
		t.Errorf("two runs at one instant differ:\n%s\n%s", first, second)
	}
	_, offset, _ := summarise(t, summaryConfig, "--now", "2026-11-13T19:00:30+01:00")
	if offset.GeneratedAt != pinned {
		t.Errorf("an offset time gave generated_at %s, want %s", offset.GeneratedAt, pinned)
	}

	before := time.Now().UTC().Truncate(time.Second)
	live := strings.Replace(vendoredDoc(t, "green"), "2026-11-13T18:00:00Z", before.Format(time.RFC3339), 1)
	publish(t, live, before)
	code, doc, _ := summarise(t, summaryConfig)
	at, err := time.Parse(time.RFC3339Nano, doc.GeneratedAt)
	if err != nil {
		t.Fatalf("generated_at %q: %v", doc.GeneratedAt, err)
	}
	if code != exitcode.Green || at.Before(before) || at.Sub(before) > time.Minute {
		t.Errorf("exit %d generated_at %s, want GREEN as of now", code, doc.GeneratedAt)
	}
}

// TestSimplexSummaryContactsNoBackend: the command reads files only, even with
// backends configured and an overlay that points at a live server.
func TestSimplexSummaryContactsNoBackend(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(srv.Close)
	publish(t, vendoredDoc(t, "green"), generated)
	config := summaryConfig + "backends:\n  - id: prom\n    kind: prom\n  - id: grafana\n    kind: grafana\n"
	overlay := writeText(t, "overlay.yaml", "apiVersion: vigil.overlay/v0\nbackends:\n  - id: prom\n    address: "+srv.URL+"\n  - id: grafana\n    address: "+srv.URL+"\n")
	code, doc, _ := summarise(t, config, "--overlay", overlay, "--now", pinned)
	if code != exitcode.Green || len(doc.Sources) != 1 {
		t.Errorf("exit %d sources %+v", code, doc.Sources)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d requests reached a backend", n)
	}
}

// TestSimplexSummaryInterrupted: a cancelled run has no verdict. It says so
// instead of reporting the source as unavailable.
func TestSimplexSummaryInterrupted(t *testing.T) {
	publish(t, vendoredDoc(t, "green"), generated)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out, errb bytes.Buffer
	code := run(ctx, []string{"simplex", "summary", "--config", writeText(t, "config.yaml", summaryConfig), "--json"}, &out, &errb, liveHandlers())
	if code != exitcode.Unavailable || out.Len() != 0 {
		t.Fatalf("exit %d stdout %q", code, out.String())
	}
	if got := oneErrorLine(t, "interrupted", errb.String()); got != "interrupted" {
		t.Errorf("code %q", got)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

// TestVerdictNeedsItsDocument: a verdict code means the document reached
// stdout. If it did not, the exit is an error, never 0 to 2.
func TestVerdictNeedsItsDocument(t *testing.T) {
	publish(t, vendoredDoc(t, "green"), generated)
	config := writeText(t, "config.yaml", summaryConfig)
	for _, now := range []string{pinned, "2026-11-13T18:10:00Z"} {
		var errb bytes.Buffer
		code := run(context.Background(), []string{"simplex", "summary", "--config", config, "--now", now}, brokenWriter{}, &errb, liveHandlers())
		if code != exitcode.Internal {
			t.Errorf("exit %d, want %d", code, exitcode.Internal)
		}
		if got := oneErrorLine(t, "broken stdout", errb.String()); got != "internal" {
			t.Errorf("code %q", got)
		}
	}
}

// TestVerdictOf: only a colour or its absence leaves as a document's code.
func TestVerdictOf(t *testing.T) {
	text := func(s string) *string { return &s }
	for _, tc := range []struct {
		overall *string
		want    int
	}{{text("GREEN"), 0}, {text("YELLOW"), 1}, {text("RED"), 2}, {nil, 4}, {text("BLUE"), 6}} {
		h := Handlers{Validate: func(_ context.Context, inv Invocation) error {
			if _, err := inv.Stdout.Write([]byte("document\n")); err != nil {
				return err
			}
			return verdictOf(&summary.Document{Overall: tc.overall})
		}}
		code, out, errs := call(t, h, "validate")
		printed := tc.want != exitcode.Internal
		if code != tc.want || (out == "document\n") != printed || (errs == "") != printed {
			t.Errorf("%v: exit %d stdout %q stderr %q, want %d", tc.overall, code, out, errs, tc.want)
		}
	}
}

// TestSimplexSummaryPushVia: a push authority is unavailable in a one-shot
// read, never opens a path, and when it is the only authority overall is null
// with exit 4.
func TestSimplexSummaryPushVia(t *testing.T) {
	pushOnly := `apiVersion: vigil.config/v0
authorities:
  - id: simplex
    via: push
tokens:
  testimony_file: env:VIGIL_TESTIMONY_TOKEN
`
	tokenPath := writeText(t, "token", "x")
	t.Setenv("VIGIL_TESTIMONY_TOKEN", tokenPath)

	code, doc, _ := summarise(t, pushOnly, "--now", pinned)
	if code != exitcode.Unavailable || colour(doc) != "null" {
		t.Errorf("push-only: exit %d overall %s, want 4 null", code, colour(doc))
	}
	if len(doc.Verdicts) != 1 || doc.Verdicts[0].Source != "simplex" || doc.Verdicts[0].State != "unavailable" {
		t.Errorf("push-only verdict = %+v", doc.Verdicts)
	}
	if len(doc.Sources) != 1 || doc.Sources[0].DetailCode == nil || *doc.Sources[0].DetailCode != "source_unavailable" {
		t.Errorf("push-only source row = %+v", doc.Sources)
	}

	fileAndPush := summaryConfig + `  - id: augur
    via: push
tokens:
  testimony_file: env:VIGIL_TESTIMONY_TOKEN
`
	publish(t, vendoredDoc(t, "green"), generated)
	code, doc, _ = summarise(t, fileAndPush, "--now", pinned)
	if code != exitcode.Yellow {
		t.Errorf("file+push: exit %d, want yellow", code)
	}
	for _, s := range doc.Sources {
		if s.ID == "augur" && (s.State != "unavailable" || s.DetailCode == nil || *s.DetailCode != "source_unavailable") {
			t.Errorf("augur push source row = %+v", s)
		}
	}
}

// TestSimplexSummaryHelp: the subcommand has help of its own.
func TestSimplexSummaryHelp(t *testing.T) {
	code, out, errs := call(t, defaultHandlers(), "simplex", "summary", "--help")
	if code != exitcode.Green || errs != "" || !strings.Contains(out, "vigil simplex summary") || !strings.Contains(out, "vigil.summary/v0") {
		t.Errorf("exit %d stdout %q stderr %q", code, out, errs)
	}
}
