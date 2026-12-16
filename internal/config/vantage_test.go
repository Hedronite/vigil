package config_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/exitcode"
)

// TestVantageConfigLoad: pushed Simplex vantages load with their slugs and
// token locators, and duplicate slugs are refused even when their token files
// differ (the schema only sees identical entries).
func TestVantageConfigLoad(t *testing.T) {
	root := repoRoot(t)
	c, err := config.Load(filepath.Join(root, "testdata", "config", "valid", "simplex-vantages.yaml"))
	if err != nil {
		t.Fatalf("valid fixture: %v", err)
	}
	if len(c.Authorities) != 1 || len(c.Authorities[0].Vantages) != 2 ||
		c.Authorities[0].Vantages[0].Slug != "edge" || c.Authorities[0].Vantages[1].Slug != "lab" {
		t.Fatalf("loaded vantages = %+v", c.Authorities)
	}

	wrap := func(vantages string) string {
		return "apiVersion: vigil.config/v0\nauthorities:\n  - id: simplex\n    via: push\n    vantages:\n" +
			vantages + "tokens:\n  testimony_file: env:VIGIL_TESTIMONY_TOKEN_FILE\n"
	}
	dir := t.TempDir()
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"one vantage":                     {wrap("      - {slug: edge, token_file: env:EDGE}\n"), 0},
		"two distinct":                    {wrap("      - {slug: edge, token_file: env:EDGE}\n      - {slug: lab, token_file: env:LAB}\n"), 0},
		"sixteen distinct":                {wrap(sixteenVantages()), 0},
		"duplicate slug, different token": {wrap("      - {slug: lab, token_file: env:ONE}\n      - {slug: lab, token_file: env:TWO}\n"), exitcode.Usage},
		"duplicate slug":                  {wrap("      - {slug: lab, token_file: env:ONE}\n      - {slug: lab, token_file: env:ONE}\n"), exitcode.Usage},
		"bad slug":                        {wrap("      - {slug: \"Bad Slug\", token_file: env:ONE}\n"), exitcode.Usage},
		"empty list":                      {wrap("      []\n"), exitcode.Usage},
		"relative token":                  {wrap("      - {slug: lab, token_file: relative.token}\n"), exitcode.Usage},
		"missing token":                   {wrap("      - {slug: lab}\n"), exitcode.Usage},
		"augur authority":                 {strings.Replace(wrap("      - {slug: lab, token_file: env:ONE}\n"), "id: simplex", "id: augur", 1), exitcode.Usage},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := config.Load(writeFile(t, dir, strings.ReplaceAll(name, " ", "-")+".yaml", tc.body))
			if tc.want == 0 {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("loaded, want a refusal")
			}
			if got := codeOf(t, err); got != tc.want {
				t.Fatalf("code = %d, want %d (%v)", got, tc.want, err)
			}
		})
	}
}

// sixteenVantages lists the maximum sixteen distinct vantage slugs.
func sixteenVantages() string {
	var b strings.Builder
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&b, "      - {slug: v%02d, token_file: env:V%02d}\n", i, i)
	}
	return b.String()
}
