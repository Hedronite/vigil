package main

import (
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
	if err := os.WriteFile(good, []byte("lab-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	loose := filepath.Join(dir, "edge.token")
	if err := os.WriteFile(loose, []byte("edge-secret"), 0o600); err != nil {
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
	if hashes["lab"] != hashOf("lab-secret") {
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
