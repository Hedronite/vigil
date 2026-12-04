package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fixtureDocs are the vendored documents of one authority or source: every
// case that holds the named file.
func fixtureDocs(t *testing.T, source, file string) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "testdata", source, "*", file))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no %s fixtures: %v", source, err)
	}
	out := map[string]string{}
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(filepath.Dir(path))] = string(body)
	}
	return out
}

// aliasConfig reads every producer the one-shot command can: both authorities,
// the Scry file and two Cubit hosts.
const aliasConfig = `apiVersion: vigil.config/v0
authorities:
  - id: simplex
    path_ref: env:VIGIL_TEST_SIMPLEX
  - id: augur
    path_ref: env:VIGIL_TEST_AUGUR
sources:
  - id: scry
    path_ref: env:VIGIL_TEST_SCRY
  - id: cubit
    via: push
    hosts:
      - slug: lab
        token_file: env:VIGIL_TEST_CUBIT_LAB
      - slug: edge
        token_file: env:VIGIL_TEST_CUBIT_EDGE
`

// sameAnswer runs a command line under both names and wants the same exit code
// and the same bytes on both streams. It returns what they answered.
func sameAnswer(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	code, out, errs := live(t, append([]string{"summary"}, args...)...)
	oldCode, oldOut, oldErrs := live(t, append([]string{"simplex", "summary"}, args...)...)
	if code != oldCode || out != oldOut || errs != oldErrs {
		t.Fatalf("%v:\nsummary         %d %q %q\nsimplex summary %d %q %q", args, code, out, errs, oldCode, oldOut, oldErrs)
	}
	return code, out, errs
}

// TestSummaryAndItsAliasAnswerAlike: over every vendored Simplex, Augur and
// Scry document, each varied with the others held, in both output forms, the
// two names give byte-identical stdout and stderr and the same exit code.
func TestSummaryAndItsAliasAnswerAlike(t *testing.T) {
	sets := map[string]map[string]string{
		"simplex": fixtureDocs(t, "simplex", "document.json"),
		"augur":   fixtureDocs(t, "augur", "verdict.json"),
		"scry":    fixtureDocs(t, "scry", "status.json"),
	}
	publishers := map[string]func(*testing.T, string){
		"simplex": func(t *testing.T, body string) { publish(t, body, generated) },
		"augur":   func(t *testing.T, body string) { publishAugur(t, body, generated) },
		"scry":    func(t *testing.T, body string) { publishScry(t, body, generated) },
	}
	held := map[string]string{
		"simplex": sets["simplex"]["green"],
		"augur":   sets["augur"]["green-watchdog-only"],
		"scry":    sets["scry"]["green"],
	}
	config := writeText(t, "config.yaml", aliasConfig)
	seen := map[int]bool{}
	for varied, docs := range sets {
		for name, body := range docs {
			t.Run(varied+" "+name, func(t *testing.T) {
				for source, publisher := range publishers {
					if source == varied {
						publisher(t, body)
						continue
					}
					publisher(t, held[source])
				}
				for _, form := range [][]string{{"--json"}, {}} {
					code, out, _ := sameAnswer(t, append([]string{"--config", config, "--now", pinned}, form...)...)
					if out == "" {
						t.Fatalf("no document, exit %d", code)
					}
					seen[code] = true
				}
			})
		}
	}
	if !seen[1] || !seen[2] {
		t.Errorf("the fixtures gave exits %v, want YELLOW and RED among them", seen)
	}
}

// TestTheAliasFailsAlike: refusals and the no-verdict exit are the same under
// both names too.
func TestTheAliasFailsAlike(t *testing.T) {
	publish(t, vendoredDoc(t, "green"), generated)
	good := writeText(t, "config.yaml", summaryConfig)
	noSimplex := writeText(t, "augur.yaml", strings.Replace(summaryConfig, "id: simplex", "id: augur", 1))
	cases := [][]string{
		{},
		{"--config", good, "--now", pinned},
		{"--config", good, "--now", "yesterday"},
		{"--config", noSimplex},
		{"--config", "/nonexistent/config.yaml"},
		{"--config", "https://example.invalid/config.yaml"},
		{"--config", good, "extra"},
		{"--config", good, "--no-such-flag"},
		{"--config"},
		{"--config", good, "--overlay", "/nonexistent/overlay.yaml"},
	}
	for i, args := range cases {
		t.Run(strconv.Itoa(i), func(t *testing.T) { sameAnswer(t, args...) })
	}
	t.Run("no verdict", func(t *testing.T) {
		t.Setenv("VIGIL_TEST_SIMPLEX", "/nonexistent/simplex.json")
		for _, form := range [][]string{{"--json"}, {}} {
			code, _, _ := sameAnswer(t, append([]string{"--config", good, "--now", pinned}, form...)...)
			if code != 4 {
				t.Fatalf("exit %d, want 4", code)
			}
		}
	})
}
