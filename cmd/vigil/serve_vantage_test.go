package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/server"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// TestSimplexVantageAuthority: only a pushed Simplex authority carrying
// vantages has per-vantage testimony.
func TestSimplexVantageAuthority(t *testing.T) {
	if simplexVantageAuthority(nil) != nil {
		t.Fatal("nil config returned an authority")
	}
	for name, cfg := range map[string]*config.Config{
		"no authorities":        {},
		"file simplex":          {Authorities: []config.Authority{{ID: "simplex", PathRef: "env:X", Vantages: []config.AuthorityVantage{{Slug: "lab"}}}}},
		"push without vantages": {Authorities: []config.Authority{{ID: "simplex", Via: "push"}}},
		"augur with vantages":   {Authorities: []config.Authority{{ID: "augur", Via: "push", Vantages: []config.AuthorityVantage{{Slug: "lab"}}}}},
	} {
		if got := simplexVantageAuthority(cfg); got != nil {
			t.Errorf("%s: got %+v", name, got)
		}
	}
	cfg := &config.Config{Authorities: []config.Authority{{ID: "simplex", Via: "push", Vantages: []config.AuthorityVantage{{Slug: "lab", TokenFile: "env:LAB"}}}}}
	if got := simplexVantageAuthority(cfg); got == nil || len(got.Vantages) != 1 || got.Vantages[0].Slug != "lab" {
		t.Fatalf("push simplex with vantages = %+v", got)
	}
}

// TestLoadVantageTokenHashes: each vantage's own locator is resolved and read,
// a refused file is a startup refusal that never prints the secret, and the
// read-token override is not borrowed.
func TestLoadVantageTokenHashes(t *testing.T) {
	if hashes, err := loadVantageTokenHashes(nil); hashes != nil || err != nil {
		t.Fatalf("nil config = %v %v", hashes, err)
	}
	if hashes, err := loadVantageTokenHashes(&config.Config{Authorities: []config.Authority{{ID: "simplex", Via: "push"}}}); hashes != nil || err != nil {
		t.Fatalf("no vantages = %v %v", hashes, err)
	}
	if err := vantageTokenStartup(server.ErrTokenMissing); err == nil {
		t.Fatal("missing token error became nil")
	} else if ee, ok := exitcode.As(err); !ok || ee.Code != "missing_vantage_token" || ee.Exit != exitcode.Startup {
		t.Fatalf("missing token startup = %#v", ee)
	}

	dir := t.TempDir()
	good := filepath.Join(dir, "lab.token")
	edgePath := filepath.Join(dir, "edge.token")
	if err := os.WriteFile(good, []byte(floored("lab-secret")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(edgePath, []byte(floored("edge-secret")), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgFor := func(file string) *config.Config {
		return &config.Config{Authorities: []config.Authority{{ID: "simplex", Via: "push", Vantages: []config.AuthorityVantage{{Slug: "lab", TokenFile: file}}}}}
	}

	t.Run("loose mode", func(t *testing.T) {
		loose := filepath.Join(dir, "loose.token")
		if err := os.WriteFile(loose, []byte(floored("loose-secret")), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(loose, 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := loadVantageTokenHashes(cfgFor(loose))
		if err == nil {
			t.Fatal("a loose token file was accepted")
		}
		ee, ok := exitcode.As(err)
		if !ok || ee.Code != "vantage_token_unusable" || ee.Exit != exitcode.Startup {
			t.Fatalf("err = %#v", ee)
		}
		if !strings.Contains(ee.Message, loose) || strings.Contains(ee.Message, "loose-secret") {
			t.Fatalf("message %q must name %s and not the secret", ee.Message, loose)
		}
	})

	t.Run("missing file", func(t *testing.T) {
		missing := filepath.Join(dir, "missing.token")
		_, err := loadVantageTokenHashes(cfgFor(missing))
		if ee, ok := exitcode.As(err); !ok || ee.Code != "vantage_token_unusable" || ee.Exit != exitcode.Startup {
			t.Fatalf("err = %#v", ee)
		}
	})

	t.Run("unresolvable locator", func(t *testing.T) {
		for _, locator := range []string{"relative.token", "/etc/../lab.token", "env:VIGIL_VANTAGE_UNSET_TESTS"} {
			_, err := loadVantageTokenHashes(cfgFor(locator))
			if ee, ok := exitcode.As(err); !ok || ee.Code != "vantage_token_unusable" || ee.Exit != exitcode.Startup {
				t.Errorf("%s: err = %#v", locator, ee)
			}
		}
	})

	t.Run("two good vantages", func(t *testing.T) {
		cfg := &config.Config{Authorities: []config.Authority{{ID: "simplex", Via: "push", Vantages: []config.AuthorityVantage{
			{Slug: "lab", TokenFile: good}, {Slug: "edge", TokenFile: edgePath},
		}}}}
		hashes, err := loadVantageTokenHashes(cfg)
		if err != nil || len(hashes) != 2 {
			t.Fatalf("hashes %v err %v", hashes, err)
		}
		if hashes["lab"] != hashOf(floored("lab-secret")) || hashes["edge"] != hashOf(floored("edge-secret")) {
			t.Fatal("vantage hashes do not match their files")
		}
	})

	t.Run("read override is not borrowed", func(t *testing.T) {
		override := filepath.Join(dir, "read.token")
		if err := os.WriteFile(override, []byte(floored("read-secret")), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("VIGIL_READ_TOKEN_FILE", override)
		if err := os.WriteFile(edgePath, []byte(floored("edge-secret")), 0o600); err != nil {
			t.Fatal(err)
		}
		hashes, err := loadVantageTokenHashes(cfgFor(good))
		if err != nil || hashes["lab"] != hashOf(floored("lab-secret")) {
			t.Fatalf("the vantage token resolved through the read override: %v %v", hashes, err)
		}
	})
}

// TestDistinctVantageTokens: a vantage token must differ from every other
// vantage token, every Cubit host token and the read, signal and testimony
// tokens.
func TestDistinctVantageTokens(t *testing.T) {
	read, signal, testimony := hashOf("read"), hashOf("sig"), hashOf("witness")
	var zero [32]byte
	hosts := map[string][32]byte{"lab": hashOf("host-lab")}
	if err := distinctVantageTokens(read, signal, testimony, hosts, map[string][32]byte{"edge": hashOf("edge")}); err != nil {
		t.Fatalf("distinct vantages refused: %v", err)
	}
	if err := distinctVantageTokens(zero, zero, zero, nil, map[string][32]byte{"edge": hashOf("edge")}); err != nil {
		t.Fatalf("zero base tokens refused: %v", err)
	}
	if got := sortedTokenKeys(map[string][32]byte{"lab": {}, "edge": {}}); !reflect.DeepEqual(got, []string{"edge", "lab"}) {
		t.Errorf("sortedTokenKeys = %v", got)
	}
	refused := map[string]struct {
		read, signal, testimony [32]byte
		hosts, vantages         map[string][32]byte
	}{
		"read":             {read, signal, testimony, nil, map[string][32]byte{"edge": read}},
		"signal":           {read, signal, testimony, nil, map[string][32]byte{"edge": signal}},
		"testimony":        {read, signal, testimony, nil, map[string][32]byte{"edge": testimony}},
		"each other":       {read, signal, testimony, nil, map[string][32]byte{"edge": hashOf("same"), "lab": hashOf("same")}},
		"a cubit host":     {read, signal, testimony, map[string][32]byte{"lab": hashOf("same")}, map[string][32]byte{"edge": hashOf("same")}},
		"cubit read share": {read, signal, testimony, map[string][32]byte{"lab": read}, map[string][32]byte{"edge": hashOf("edge")}},
	}
	for name, tc := range refused {
		t.Run(name, func(t *testing.T) {
			err := distinctVantageTokens(tc.read, tc.signal, tc.testimony, tc.hosts, tc.vantages)
			if err == nil {
				t.Fatal("accepted, want a refusal")
			}
			ee, ok := exitcode.As(err)
			if !ok || ee.Code != "token_shared" || ee.Exit != exitcode.Startup {
				t.Fatalf("err = %#v", ee)
			}
		})
	}
	// The sorted key order makes the refusal deterministic.
	err := distinctVantageTokens(read, signal, testimony, nil, map[string][32]byte{"lab": read, "edge": read})
	if ee, ok := exitcode.As(err); !ok || !strings.Contains(ee.Message, "vantage edge") {
		t.Fatalf("deterministic refusal = %#v", ee)
	}
}

// freshVantageDoc is the vendored green document re-stamped for one vantage.
func freshVantageDoc(t *testing.T, slug string, at time.Time) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(vendoredDoc(t, "green")), &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	doc["generated_at"] = at.UTC().Format(time.RFC3339Nano)
	doc["vantage"] = map[string]any{"id": slug, "status": "ok"}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return out
}

// TestOneShotVantagesAreUnavailable: a one-shot summary reports one
// unavailable row per configured vantage, no matrix and no colour.
func TestOneShotVantagesAreUnavailable(t *testing.T) {
	grace := config.Seconds(240)
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	cfg := &config.Config{
		Freshness: &config.Freshness{StaleAfter: "120s", SkewBudget: "10s", DeclarationGraceS: &grace},
		Authorities: []config.Authority{{ID: "simplex", Via: "push", Vantages: []config.AuthorityVantage{
			{Slug: "lab", TokenFile: "env:LAB"}, {Slug: "edge", TokenFile: "env:EDGE"},
		}}},
	}
	doc, err := buildSummary(context.Background(), cfg, now)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Matrix != nil {
		t.Errorf("one-shot vantages emitted matrix: %s", doc.Matrix)
	}
	if doc.Overall != nil || summary.ExitCode(doc) != 4 {
		t.Errorf("overall %v exit %d, want nil 4", doc.Overall, summary.ExitCode(doc))
	}
	if len(doc.Verdicts) != 1 {
		t.Fatalf("verdicts = %+v", doc.Verdicts)
	}
	v := doc.Verdicts[0]
	if v.Source != "simplex" || v.State != "unavailable" || v.Severity != nil ||
		!reflect.DeepEqual(v.Reasons, []string{"authority_unavailable"}) {
		t.Errorf("verdict = %+v", v)
	}
	if len(doc.Sources) != 2 {
		t.Fatalf("sources = %+v", doc.Sources)
	}
	for i, slug := range []string{"edge", "lab"} {
		row := doc.Sources[i]
		if row.ID != "simplex" || row.Kind != "simplex" || row.Vantage != slug || row.State != "unavailable" ||
			row.ObservedAt != nil || row.ReceivedAt != nil || row.DetailCode == nil || *row.DetailCode != "source_unavailable" {
			t.Errorf("row %d = %+v", i, row)
		}
	}
	if len(doc.Hosts) != 0 || doc.Vantage != nil {
		t.Errorf("hosts %+v vantage %+v", doc.Hosts, doc.Vantage)
	}

	// Serving with an empty store and a zero grace window gives the same bytes.
	served, err := serveSummary(context.Background(), cfg, server.NewState(), server.NewTestimonyStore(), now, now)
	if err != nil {
		t.Fatal(err)
	}
	a, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(served)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatalf("serve differs from one-shot:\n%s\n%s", a, b)
	}
	// No store at all is the same no-testimony shape.
	pushed, block, err := pushVantagesServe(cfg.Authorities[0], server.NewState(), nil, 120*time.Second, now)
	if err != nil || block != nil || len(pushed.Vantages) != 2 || pushed.Vantages[0].Slug != "lab" {
		t.Fatalf("pushVantagesServe nil store = %+v %s %v", pushed, block, err)
	}
}

// TestVantageAuthorityUnavailableRows: one missing vantage entry is
// unavailable with source_unavailable, carrying its slug and age bound.
func TestVantageAuthorityUnavailableRows(t *testing.T) {
	a := vantageAuthorityUnavailable("simplex", 45*time.Second, []config.AuthorityVantage{{Slug: "edge"}, {Slug: "lab"}})
	if a.ID != "simplex" || a.StaleAfter != 45*time.Second || len(a.Vantages) != 2 {
		t.Fatalf("authority = %+v", a)
	}
	for i, slug := range []string{"edge", "lab"} {
		v := a.Vantages[i]
		if v.Slug != slug || v.StaleAfter != 45*time.Second || v.Document != nil || v.DetailCode != "source_unavailable" {
			t.Errorf("vantage %d = %+v", i, v)
		}
	}
}

// TestServeVantageSummaryUsesStore: pushed vantage documents reach the summary
// with their own rows, per-vantage received_at and the reduced matrix; a stale
// vantage ages out of the matrix while a fresh one survives.
func TestServeVantageSummaryUsesStore(t *testing.T) {
	grace := config.Seconds(240)
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	cfg := &config.Config{
		Freshness: &config.Freshness{StaleAfter: "120s", SkewBudget: "10s", DeclarationGraceS: &grace},
		Authorities: []config.Authority{{ID: "simplex", Via: "push", StaleAfter: "60s", Vantages: []config.AuthorityVantage{
			{Slug: "lab", TokenFile: "env:LAB"}, {Slug: "edge", TokenFile: "env:EDGE"},
		}}},
	}
	st := server.NewState()
	store := server.NewTestimonyStore()
	accept := func(slug string, generated, received time.Time) {
		body := freshVantageDoc(t, slug, generated)
		doc, err := simplexdoc.Decode(body)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.AcceptVantage(slug, body, doc, st, received); err != nil {
			t.Fatal(err)
		}
	}
	accept("edge", now.Add(-40*time.Second), now.Add(-30*time.Second))
	accept("lab", now.Add(-5*time.Second), now.Add(-3*time.Second))
	doc, err := serveSummary(context.Background(), cfg, st, store, now, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Sources) != 2 || doc.Sources[0].Vantage != "edge" || doc.Sources[1].Vantage != "lab" ||
		doc.Sources[0].State != "ok" || doc.Sources[1].State != "ok" {
		t.Fatalf("sources = %+v", doc.Sources)
	}
	if doc.Sources[0].ReceivedAt == nil || doc.Sources[1].ReceivedAt == nil ||
		*doc.Sources[0].ReceivedAt == *doc.Sources[1].ReceivedAt {
		t.Errorf("per-vantage received_at = %+v", doc.Sources)
	}
	if len(doc.Matrix) == 0 {
		t.Fatal("two fresh vantages gave no matrix")
	}
	if doc.Overall == nil || *doc.Overall != "GREEN" || summary.ExitCode(doc) != 0 {
		t.Errorf("overall %v exit %d", doc.Overall, summary.ExitCode(doc))
	}
	if doc.Vantage != nil {
		t.Errorf("a multi-vantage summary named top-level vantage %+v", doc.Vantage)
	}

	// Moving the clock beyond the authority's 60s bound ages both vantages and
	// drops the matrix; the summary is then yellow, not red.
	later := now.Add(2 * time.Minute)
	stale, err := serveSummary(context.Background(), cfg, st, store, later, later)
	if err != nil {
		t.Fatal(err)
	}
	if stale.Matrix != nil {
		t.Errorf("stale vantages emitted matrix: %s", stale.Matrix)
	}
	if stale.Overall == nil || *stale.Overall != "YELLOW" || summary.ExitCode(stale) != 1 {
		t.Errorf("stale overall %v exit %d", stale.Overall, summary.ExitCode(stale))
	}
	if stale.Verdicts[0].State != "stale" || !reflect.DeepEqual(stale.Verdicts[0].Reasons, []string{"source_stale"}) {
		t.Errorf("stale verdict = %+v", stale.Verdicts[0])
	}
}

// TestServeVantageTestimonyEndToEnd: the listener accepts each vantage's
// document only with that vantage's token, refuses a document naming another
// vantage, and the summary grows the matrix once two vantages are fresh.
func TestServeVantageTestimonyEndToEnd(t *testing.T) {
	now := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	addr := loopbackListen(t)
	dir := t.TempDir()
	secrets := map[string]string{
		"read": floored("read-secret"), "signal": floored("signal-secret"),
		"testimony": floored("witness-secret"),
		"edge":      floored("edge-secret"), "lab": floored("lab-secret"),
	}
	paths := map[string]string{}
	for name, secret := range secrets {
		paths[name] = filepath.Join(dir, name+".token")
		if err := os.WriteFile(paths[name], []byte(secret), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("VIGIL_READ_TOKEN_FILE", paths["read"])
	t.Setenv("VIGIL_SIGNAL_TOKEN_FILE", paths["signal"])
	t.Setenv("VIGIL_TESTIMONY_TOKEN_FILE", paths["testimony"])
	t.Setenv("VIGIL_EDGE_TOKEN", paths["edge"])
	t.Setenv("VIGIL_LAB_TOKEN", paths["lab"])
	cfg := writeText(t, "config.yaml", `apiVersion: vigil.config/v0
listen: "`+addr+`"
authorities:
  - id: simplex
    via: push
    stale_after: 120s
    vantages:
      - slug: edge
        token_file: env:VIGIL_EDGE_TOKEN
      - slug: lab
        token_file: env:VIGIL_LAB_TOKEN
tokens:
  read_file: env:VIGIL_READ_TOKEN_FILE
  signal_file: env:VIGIL_SIGNAL_TOKEN_FILE
  testimony_file: env:VIGIL_TESTIMONY_TOKEN_FILE
`)
	addr, stop := startServe(t, cfg, now)
	defer stop()

	// Before any push: two unavailable rows, no matrix, unavailable overall.
	before := summaryAt(t, addr, secrets["read"])
	if before.Overall != nil || before.Matrix != nil || summary.ExitCode(&before) != 4 {
		t.Fatalf("before: overall %v matrix %s exit %d", before.Overall, before.Matrix, summary.ExitCode(&before))
	}
	if len(before.Sources) != 2 || before.Sources[0].Vantage != "edge" || before.Sources[1].Vantage != "lab" {
		t.Fatalf("before sources = %+v", before.Sources)
	}

	// The generic testimony token cannot open the vantage route; no vantage
	// token opens another authority's route.
	edgeBody := freshVantageDoc(t, "edge", now)
	if code, out := postTestimony(t, addr, secrets["testimony"], "simplex", edgeBody); code != http.StatusUnauthorized || string(out) != server.UnauthorizedBody {
		t.Errorf("generic testimony token on vantage route: %d %q", code, out)
	}
	// A document naming another vantage than the token is a 403 mismatch.
	labBody := freshVantageDoc(t, "lab", now)
	if code, out := postTestimony(t, addr, secrets["edge"], "simplex", labBody); code != http.StatusForbidden || !strings.Contains(string(out), "vantage_mismatch") {
		t.Errorf("mismatch: %d %s", code, out)
	}

	if code, out := postTestimony(t, addr, secrets["edge"], "simplex", edgeBody); code != http.StatusAccepted {
		t.Fatalf("edge push: %d %s", code, out)
	}
	one := summaryAt(t, addr, secrets["read"])
	if one.Matrix != nil {
		t.Errorf("one fresh vantage emitted matrix: %s", one.Matrix)
	}
	if one.Verdicts[0].State != "stale" || one.Verdicts[0].Severity == nil || *one.Verdicts[0].Severity != "GREEN" {
		t.Errorf("one-vantage verdict = %+v", one.Verdicts[0])
	}
	if one.Sources[0].Vantage != "edge" || one.Sources[0].State != "ok" || one.Sources[0].ReceivedAt == nil ||
		one.Sources[1].Vantage != "lab" || one.Sources[1].State != "unavailable" {
		t.Errorf("one-vantage sources = %+v", one.Sources)
	}

	if code, out := postTestimony(t, addr, secrets["lab"], "simplex", labBody); code != http.StatusAccepted {
		t.Fatalf("lab push: %d %s", code, out)
	}
	two := summaryAt(t, addr, secrets["read"])
	if two.Overall == nil || *two.Overall != "GREEN" || summary.ExitCode(&two) != 0 {
		t.Fatalf("two-vantage overall %v exit %d", two.Overall, summary.ExitCode(&two))
	}
	if len(two.Matrix) == 0 {
		t.Fatal("two fresh vantages gave no matrix")
	}
	var m struct {
		Reducer        string   `json:"reducer"`
		ReducerVersion string   `json:"reducer_version"`
		Quorum         int      `json:"quorum"`
		Vantages       []string `json:"vantages"`
	}
	if err := json.Unmarshal(two.Matrix, &m); err != nil {
		t.Fatalf("decode matrix: %v", err)
	}
	if m.Reducer != "simplex.matrix/v0" || m.ReducerVersion == "" || m.Quorum != 2 || !reflect.DeepEqual(m.Vantages, []string{"edge", "lab"}) {
		t.Errorf("matrix = %+v", m)
	}
	if len(two.Sources) != 2 || two.Sources[0].State != "ok" || two.Sources[1].State != "ok" ||
		two.Sources[0].ReceivedAt == nil || *two.Sources[0].ReceivedAt != "2026-11-13T18:00:00Z" ||
		two.Sources[1].ReceivedAt == nil || *two.Sources[1].ReceivedAt != "2026-11-13T18:00:00Z" {
		t.Errorf("two-vantage sources = %+v", two.Sources)
	}
}
