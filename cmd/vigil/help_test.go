package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// helpPages is every help text, by golden name.
var helpPages = map[string][]string{
	"root":            {"--help"},
	"gate":            {"gate", "--help"},
	"summary":         {"summary", "--help"},
	"simplex":         {"simplex", "--help"},
	"simplex-summary": {"simplex", "summary", "--help"},
	"serve":           {"serve", "--help"},
	"sources":         {"sources", "--help"},
	"validate":        {"validate", "--help"},
	"version":         {"version", "--help"},
	"prom":            {"prom", "--help"},
	"prom-targets":    {"prom", "targets", "--help"},
	"prom-query":      {"prom", "query", "--help"},
	"grafana":         {"grafana", "--help"},
	"grafana-health":  {"grafana", "health", "--help"},
}

// TestHelpGoldens: each help text is its golden. After a deliberate change,
// copy the printed text into help_golden_test.go and read the diff.
func TestHelpGoldens(t *testing.T) {
	if len(helpGoldens) != len(helpPages) {
		t.Fatalf("%d goldens for %d help pages", len(helpGoldens), len(helpPages))
	}
	for name, args := range helpPages {
		t.Run(name, func(t *testing.T) {
			code, out, errs := call(t, defaultHandlers(), args...)
			if code != 0 || errs != "" {
				t.Fatalf("exit %d stderr %q", code, errs)
			}
			if out != helpGoldens[name] {
				t.Errorf("help differs from the golden; the binary prints:\n%s", out)
			}
		})
	}
}

// TestRootHelpListsSummaryAndNotItsAlias: the old name works and is not
// advertised.
func TestRootHelpListsSummaryAndNotItsAlias(t *testing.T) {
	_, out, _ := call(t, defaultHandlers(), "--help")
	if !strings.Contains(out, "\n  summary ") || strings.Contains(out, "\n  simplex ") {
		t.Errorf("root help:\n%s", out)
	}
}

// TestTheCLIPageShowsTheRootHelp: docs/cli.md quotes the binary, so the quote
// is held to the golden.
func TestTheCLIPageShowsTheRootHelp(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("..", "..", "docs", "cli.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "```\n"+helpGoldens["root"]+"```\n") {
		t.Error("docs/cli.md does not carry the root help as the binary prints it")
	}
}

// TestDocumentedConfigsLoad: every vigil.config/v0 block the README and the
// deploy page show is accepted by the loader, so a copied example starts.
func TestDocumentedConfigsLoad(t *testing.T) {
	for page, want := range map[string]int{"README.md": 1, filepath.Join("docs", "deploy.md"): 3} {
		body, err := os.ReadFile(filepath.Join("..", "..", page))
		if err != nil {
			t.Fatal(err)
		}
		found := 0
		for _, block := range strings.Split(string(body), "```yaml\n")[1:] {
			text, _, closed := strings.Cut(block, "```")
			if !closed || !strings.HasPrefix(text, "apiVersion: vigil.config/v0") {
				continue
			}
			found++
			code, out, errs := call(t, liveHandlers(), "validate", "--config", writeText(t, "config.yaml", text))
			if code != 0 {
				t.Errorf("%s block %d: exit %d %q %q", page, found, code, out, errs)
			}
		}
		if found != want {
			t.Errorf("%s shows %d configs, want %d", page, found, want)
		}
	}
}
