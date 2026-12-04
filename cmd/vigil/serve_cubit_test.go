package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/server"
	"github.com/Hedronite/vigil/internal/summary"
)

func hashOf(secret string) [32]byte { return sha256.Sum256([]byte(secret)) }

func exitOf(t *testing.T, err error) int {
	t.Helper()
	gone, ok := exitcode.As(err)
	if !ok {
		t.Fatalf("%T, want *exitcode.Error", err)
	}
	return gone.Exit
}

// TestDistinctCubitTokens: a Cubit host token must differ from every other
// token and from every other host's.
func TestDistinctCubitTokens(t *testing.T) {
	read, signal, testimony := hashOf("read"), hashOf("sig"), hashOf("witness")
	ok := map[string][32]byte{"lab": hashOf("lab"), "edge": hashOf("edge")}
	if err := distinctCubitTokens(read, signal, testimony, ok); err != nil {
		t.Fatalf("distinct tokens refused: %v", err)
	}
	refused := map[string]map[string][32]byte{
		"read":       {"lab": read},
		"signal":     {"lab": signal},
		"testimony":  {"lab": testimony},
		"each other": {"lab": hashOf("same"), "edge": hashOf("same")},
	}
	for name, hosts := range refused {
		t.Run(name, func(t *testing.T) {
			err := distinctCubitTokens(read, signal, testimony, hosts)
			if err == nil {
				t.Fatal("accepted, want a refusal")
			}
			if code := exitOf(t, err); code != exitcode.Startup {
				t.Errorf("exit %d, want startup", code)
			}
		})
	}
}

// TestLoadCubitTokenHashes: each host's file is read and hashed; a looser mode
// is a startup refusal and no token is printed.
func TestLoadCubitTokenHashes(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "lab.token")
	if err := os.WriteFile(good, []byte(floored("lab-secret")), 0o600); err != nil {
		t.Fatal(err)
	}
	loose := filepath.Join(dir, "edge.token")
	if err := os.WriteFile(loose, []byte(floored("edge-secret")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(loose, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Sources: []config.Source{{
		ID: "cubit", Via: "push",
		Hosts: []config.SourceHost{{Slug: "lab", TokenFile: good}, {Slug: "edge", TokenFile: loose}},
	}}}
	_, err := loadCubitTokenHashes(cfg)
	if err == nil {
		t.Fatal("a looser token file was accepted")
	}
	if code := exitOf(t, err); code != exitcode.Startup {
		t.Errorf("exit %d, want startup", code)
	}
	if gone, _ := exitcode.As(err); strings.Contains(gone.Message, "secret") {
		t.Fatalf("the error names a token: %q", gone.Message)
	}
	cfg.Sources[0].Hosts = []config.SourceHost{{Slug: "lab", TokenFile: good}}
	hashes, err := loadCubitTokenHashes(cfg)
	if err != nil || len(hashes) != 1 {
		t.Fatalf("hashes %v err %v", hashes, err)
	}
	if hashes["lab"] != hashOf(floored("lab-secret")) {
		t.Error("the hash is not of the file's token")
	}
}

// TestOneShotCubitHostsAreUnavailable: a one-shot summary reports every
// configured host unavailable with the no-testimony block, and colours nothing.
func TestOneShotCubitHostsAreUnavailable(t *testing.T) {
	publish(t, vendoredDoc(t, "green"), time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC))
	plainCode, plain, _ := summarise(t, summaryConfig, "--now", "2026-11-13T18:00:00Z")
	cubitConfig := summaryConfig + `sources:
  - id: cubit
    via: push
    hosts:
      - slug: lab
        token_file: env:VIGIL_CUBIT_LAB
      - slug: edge
        token_file: env:VIGIL_CUBIT_EDGE
`
	code, with, _ := summarise(t, cubitConfig, "--now", "2026-11-13T18:00:00Z")
	if code != plainCode || !reflect.DeepEqual(plain.Overall, with.Overall) || !reflect.DeepEqual(plain.Verdicts, with.Verdicts) ||
		!reflect.DeepEqual(plain.Hosts, with.Hosts) || summary.ExitCode(&with) != summary.ExitCode(&plain) {
		t.Fatalf("cubit moved the document: exit %d/%d", plainCode, code)
	}
	checkCubitRows(t, plain.Sources, with.Sources)
	checkCubitBlock(t, with.Cubit)
}

// checkCubitRows: two unavailable rows after the non-Cubit ones, sorted by host.
func checkCubitRows(t *testing.T, plain, with []summary.Source) {
	t.Helper()
	if len(with) != len(plain)+2 {
		t.Fatalf("sources = %+v", with)
	}
	for i, host := range []string{"edge", "lab"} {
		row := with[len(plain)+i]
		if row.ID != "cubit" || row.Kind != "cubit" || row.Host != host || row.State != "unavailable" ||
			row.ObservedAt != nil || row.DetailCode == nil || *row.DetailCode != "source_unavailable" {
			t.Errorf("row %d = %+v", i, row)
		}
	}
}

// checkCubitBlock: the no-testimony entries, sorted by host.
func checkCubitBlock(t *testing.T, raw json.RawMessage) {
	t.Helper()
	var block struct {
		Hosts []struct {
			Host     string `json:"host"`
			Observed bool   `json:"observed"`
		} `json:"hosts"`
	}
	if err := json.Unmarshal(raw, &block); err != nil {
		t.Fatal(err)
	}
	if len(block.Hosts) != 2 || block.Hosts[0].Host != "edge" || block.Hosts[1].Host != "lab" || block.Hosts[0].Observed || block.Hosts[1].Observed {
		t.Errorf("block = %s", raw)
	}
}

// TestCubitPushSourceAndHostOrder: a file Cubit source is not a push source,
// and equal slugs keep the document order of the sort.
func TestCubitPushSourceAndHostOrder(t *testing.T) {
	file := &config.Config{Sources: []config.Source{{ID: "cubit", PathRef: "env:CUBIT"}}}
	if cubitPushSource(file) != nil {
		t.Fatal("a file source was taken as a push source")
	}
	src := &config.Source{ID: "cubit", Via: "push", Hosts: []config.SourceHost{
		{Slug: "lab", TokenFile: "env:A"}, {Slug: "lab", TokenFile: "env:B"},
	}}
	hosts := cubitPushHosts(src)
	if len(hosts) != 2 || hosts[0].TokenFile != "env:A" || hosts[1].TokenFile != "env:B" {
		t.Fatalf("hosts = %+v", hosts)
	}
}

// TestServeSummaryCarriesCubitRows: a pushed source contributes one row per host
// and the no-testimony block; a file source contributes neither.
func TestServeSummaryCarriesCubitRows(t *testing.T) {
	grace := config.Seconds(240)
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	cfg := &config.Config{
		Freshness:   &config.Freshness{StaleAfter: "120s", SkewBudget: "10s", DeclarationGraceS: &grace},
		Authorities: []config.Authority{{ID: "simplex", Via: "push"}},
		Sources: []config.Source{{ID: "cubit", Via: "push", Hosts: []config.SourceHost{
			{Slug: "lab", TokenFile: "env:LAB"}, {Slug: "edge", TokenFile: "env:EDGE"},
		}}},
	}
	doc, err := serveSummary(context.Background(), cfg, server.NewState(), server.NewTestimonyStore(), now, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Sources) != 3 || doc.Sources[0].ID != "simplex" || doc.Sources[1].Host != "edge" || doc.Sources[2].Host != "lab" {
		t.Fatalf("sources = %+v", doc.Sources)
	}
	for _, row := range doc.Sources[1:] {
		if row.ObservedAt != nil || row.ReceivedAt != nil {
			t.Errorf("a never-pushed host has a time: %+v", row)
		}
	}
	var block struct {
		Hosts []struct {
			Host string `json:"host"`
		} `json:"hosts"`
	}
	if err := json.Unmarshal(doc.Cubit, &block); err != nil || len(block.Hosts) != 2 || block.Hosts[0].Host != "edge" {
		t.Fatalf("block = %s err %v", doc.Cubit, err)
	}
	cfg.Sources = []config.Source{{ID: "cubit", PathRef: "env:CUBIT"}}
	doc, err = serveSummary(context.Background(), cfg, server.NewState(), server.NewTestimonyStore(), now, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Sources) != 1 || doc.Cubit != nil {
		t.Fatalf("a file source contributed: sources %+v block %s", doc.Sources, doc.Cubit)
	}
}

// TestCubitTokensIgnoreReadTokenOverride: the read, signal and testimony
// environment overrides apply to their own tokens only. Host tokens resolve
// their own locators, and distinctness still refuses a real duplicate.
func TestCubitTokensIgnoreReadTokenOverride(t *testing.T) {
	dir := t.TempDir()
	write := func(name, secret string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	readPath := write("read.token", floored("read-secret"))
	sigPath := write("signal.token", floored("signal-secret"))
	witnessPath := write("testimony.token", floored("witness-secret"))
	labPath := write("lab.token", floored("lab-secret"))
	edgePath := write("edge.token", floored("edge-secret"))
	t.Setenv("VIGIL_READ_TOKEN_FILE", readPath)
	t.Setenv("VIGIL_SIGNAL_TOKEN_FILE", sigPath)
	t.Setenv("VIGIL_TESTIMONY_TOKEN_FILE", witnessPath)
	cfg := &config.Config{Sources: []config.Source{{ID: "cubit", Via: "push", Hosts: []config.SourceHost{
		{Slug: "lab", TokenFile: labPath}, {Slug: "edge", TokenFile: edgePath},
	}}}}
	hashes, err := loadCubitTokenHashes(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if hashes["lab"] != hashOf(floored("lab-secret")) || hashes["edge"] != hashOf(floored("edge-secret")) {
		t.Fatal("a host token resolved through the read-token override")
	}
	if err := distinctCubitTokens(hashOf(floored("read-secret")), hashOf(floored("signal-secret")), hashOf(floored("witness-secret")), hashes); err != nil {
		t.Fatalf("distinct host tokens refused: %v", err)
	}
	// A real duplicate: the edge file holds the read token now.
	if err := os.WriteFile(edgePath, []byte(floored("read-secret")), 0o600); err != nil {
		t.Fatal(err)
	}
	hashes, err = loadCubitTokenHashes(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := distinctCubitTokens(hashOf(floored("read-secret")), hashOf(floored("signal-secret")), hashOf(floored("witness-secret")), hashes); err == nil {
		t.Fatal("a duplicate token was accepted")
	} else if exitOf(t, err) != exitcode.Startup {
		t.Fatalf("exit %d, want startup", exitOf(t, err))
	}
}

// TestServeSummaryPoisonedCubitEntryIsData: a stored body without a projection
// that cannot decode is an unavailable row, not a failed summary.
func TestServeSummaryPoisonedCubitEntryIsData(t *testing.T) {
	grace := config.Seconds(240)
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	freshness := &config.Freshness{StaleAfter: "120s", SkewBudget: "10s", DeclarationGraceS: &grace}
	plainCfg := &config.Config{Freshness: freshness, Authorities: []config.Authority{{ID: "simplex", Via: "push"}}}
	base, err := serveSummary(context.Background(), plainCfg, server.NewState(), server.NewTestimonyStore(), now, now)
	if err != nil {
		t.Fatal(err)
	}
	st := server.NewState()
	store := server.NewTestimonyStore()
	if _, err := store.Accept("cubit/lab", []byte("{"), now, st, now); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Freshness: freshness, Authorities: plainCfg.Authorities, Sources: []config.Source{{
		ID: "cubit", Via: "push", Hosts: []config.SourceHost{{Slug: "lab", TokenFile: "env:LAB"}},
	}}}
	doc, err := serveSummary(context.Background(), cfg, st, store, now, now)
	if err != nil {
		t.Fatalf("an undecodable stored body failed the summary: %v", err)
	}
	if !reflect.DeepEqual(doc.Overall, base.Overall) || summary.ExitCode(doc) != summary.ExitCode(base) {
		t.Fatalf("poisoned entry moved the document: %v/%v", doc.Overall, base.Overall)
	}
	found := false
	for _, row := range doc.Sources {
		if row.ID == "cubit" && row.Host == "lab" {
			found = true
			if row.State != "unavailable" || row.DetailCode == nil || *row.DetailCode != "source_unavailable" {
				t.Errorf("row = %+v", row)
			}
		}
	}
	if !found {
		t.Error("the poisoned host has no row")
	}
}

// TestServeCubitUsesSourceStaleAfter: the source's stale_after, not a fixed
// constant, is what ages a Cubit row.
func TestServeCubitUsesSourceStaleAfter(t *testing.T) {
	grace := config.Seconds(240)
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	doc := &cubitdoc.Document{Host: "lab", Observed: true, GeneratedAt: now.Add(-120 * time.Second), GeneratedAtText: "2026-01-15T11:58:00Z", Roots: []cubitdoc.Root{}}
	rowFor := func(staleAfter string) summary.Source {
		cfg := &config.Config{
			Freshness:   &config.Freshness{StaleAfter: "120s", SkewBudget: "10s", DeclarationGraceS: &grace},
			Authorities: []config.Authority{{ID: "simplex", Via: "push"}},
			Sources: []config.Source{{ID: "cubit", Via: "push", StaleAfter: staleAfter, Hosts: []config.SourceHost{
				{Slug: "lab", TokenFile: "env:LAB"},
			}}},
		}
		st := server.NewState()
		store := server.NewTestimonyStore()
		if _, err := store.AcceptCubit("lab", []byte("body"), doc, st, now); err != nil {
			t.Fatal(err)
		}
		got, err := serveSummary(context.Background(), cfg, st, store, now, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range got.Sources {
			if row.ID == "cubit" {
				return row
			}
		}
		t.Fatal("no cubit row")
		return summary.Source{}
	}
	if row := rowFor("60s"); row.State != "stale" || row.DetailCode == nil || *row.DetailCode != "source_stale" {
		t.Errorf("60s: row = %+v", row)
	}
	if row := rowFor(""); row.State != "ok" {
		t.Errorf("default 900s: row = %+v", row)
	}
}

// TestCubitNoTestimonyMatchesTheOneShot: with no testimony, serve and the
// one-shot command produce the same bytes, zero times included.
func TestCubitNoTestimonyMatchesTheOneShot(t *testing.T) {
	// No grace window: a one-shot run has no memory of a declaration change, so
	// the comparison pins the Cubit rows and block, not that difference.
	grace := config.Seconds(0)
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	cfg := &config.Config{
		Freshness:   &config.Freshness{StaleAfter: "120s", SkewBudget: "10s", DeclarationGraceS: &grace},
		Authorities: []config.Authority{{ID: "simplex", Via: "push"}},
		Sources: []config.Source{{ID: "cubit", Via: "push", Hosts: []config.SourceHost{
			{Slug: "lab", TokenFile: "env:LAB"}, {Slug: "edge", TokenFile: "env:EDGE"},
		}}},
	}
	one, err := buildSummary(context.Background(), cfg, now)
	if err != nil {
		t.Fatal(err)
	}
	served, err := serveSummary(context.Background(), cfg, server.NewState(), server.NewTestimonyStore(), now, now)
	if err != nil {
		t.Fatal(err)
	}
	a, err := json.Marshal(one)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(served)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		var da, db summary.Document
		if json.Unmarshal(a, &da) != nil || json.Unmarshal(b, &db) != nil {
			t.Fatalf("serve differs and neither side decodes")
		}
		t.Fatalf("serve differs from the one-shot: sources %v/%v cubit %s/%s drift %v/%v overall %v/%v",
			da.Sources, db.Sources, da.Cubit, db.Cubit, da.DeclarationDrift, db.DeclarationDrift, da.Overall, db.Overall)
	}
}

// TestCubitMixedHosts: one pushed host carries its times, the other stays null.
func TestCubitMixedHosts(t *testing.T) {
	grace := config.Seconds(240)
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	cfg := &config.Config{
		Freshness:   &config.Freshness{StaleAfter: "120s", SkewBudget: "10s", DeclarationGraceS: &grace},
		Authorities: []config.Authority{{ID: "simplex", Via: "push"}},
		Sources: []config.Source{{ID: "cubit", Via: "push", Hosts: []config.SourceHost{
			{Slug: "lab", TokenFile: "env:LAB"}, {Slug: "edge", TokenFile: "env:EDGE"},
		}}},
	}
	st := server.NewState()
	store := server.NewTestimonyStore()
	doc := &cubitdoc.Document{Host: "lab", Observed: true, GeneratedAt: now.Add(-time.Minute), GeneratedAtText: "2026-01-15T11:59:00Z", Roots: []cubitdoc.Root{}}
	if _, err := store.AcceptCubit("lab", []byte("body"), doc, st, now); err != nil {
		t.Fatal(err)
	}
	got, err := serveSummary(context.Background(), cfg, st, store, now, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range got.Sources {
		switch row.Host {
		case "lab":
			if row.ObservedAt == nil || row.ReceivedAt == nil {
				t.Errorf("pushed host lacks times: %+v", row)
			}
		case "edge":
			if row.ObservedAt != nil || row.ReceivedAt != nil {
				t.Errorf("unpushed host has a time: %+v", row)
			}
		}
	}
}
