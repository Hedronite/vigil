package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/config"
)

// writeConfig writes one YAML document and loads it.
func writeConfig(t *testing.T, body string) (*config.Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cubit.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return config.Load(path)
}

const cubitBase = "apiVersion: vigil.config/v0\nauthorities:\n  - id: simplex\n    via: push\ntokens:\n  testimony_file: env:VIGIL_TESTIMONY_TOKEN_FILE\n"

// TestCubitPushRules: the pushed Cubit source takes one to sixteen hosts with
// distinct slugs and a token file each, and forbids path_ref.
func TestCubitPushRules(t *testing.T) {
	hosts := func(n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString("      - slug: host" + string(rune('a'+i%26)) + "\n        token_file: env:VIGIL_CUBIT_TOKEN\n")
		}
		return b.String()
	}
	valid := map[string]string{
		"one host":         cubitBase + "sources:\n  - id: cubit\n    via: push\n    hosts:\n" + hosts(1),
		"sixteen hosts":    cubitBase + "sources:\n  - id: cubit\n    via: push\n    hosts:\n" + hosts(16),
		"a file source":    cubitBase + "sources:\n  - id: cubit\n    path_ref: env:VIGIL_CUBIT_PATH\n",
		"scry from a file": cubitBase + "sources:\n  - id: scry\n    path_ref: env:VIGIL_SCRY_PATH\n",
		// An explicit via: file is the default written out.
		"scry via file": cubitBase + "sources:\n  - id: scry\n    via: file\n    path_ref: env:VIGIL_SCRY_PATH\n",
	}
	for name, body := range valid {
		t.Run(name, func(t *testing.T) {
			if _, err := writeConfig(t, body); err != nil {
				t.Fatalf("refused: %v", err)
			}
		})
	}
	refused := map[string]string{
		"no hosts":        cubitBase + "sources:\n  - id: cubit\n    via: push\n    hosts: []\n",
		"seventeen hosts": cubitBase + "sources:\n  - id: cubit\n    via: push\n    hosts:\n" + hosts(17),
		"duplicate host":  cubitBase + "sources:\n  - id: cubit\n    via: push\n    hosts:\n      - slug: lab\n        token_file: env:AA\n      - slug: lab\n        token_file: env:BB\n",
		"push path_ref":   cubitBase + "sources:\n  - id: cubit\n    via: push\n    path_ref: env:VIGIL_CUBIT_PATH\n    hosts:\n" + hosts(1),
		"file hosts":      cubitBase + "sources:\n  - id: cubit\n    path_ref: env:VIGIL_CUBIT_PATH\n    hosts:\n" + hosts(1),
		"scry pushed":     cubitBase + "sources:\n  - id: scry\n    via: push\n    path_ref: env:VIGIL_SCRY_PATH\n",
		"bad host slug":   cubitBase + "sources:\n  - id: cubit\n    via: push\n    hosts:\n      - slug: Lab_Host\n        token_file: env:AA\n",
		"relative token":  cubitBase + "sources:\n  - id: cubit\n    via: push\n    hosts:\n      - slug: lab\n        token_file: cubit.token\n",
		"unknown via":     cubitBase + "sources:\n  - id: cubit\n    via: socket\n    path_ref: env:VIGIL_CUBIT_PATH\n",
	}
	for name, body := range refused {
		t.Run(name, func(t *testing.T) {
			if _, err := writeConfig(t, body); err == nil {
				t.Fatal("loaded, want a refusal")
			}
		})
	}
}

// TestCubitPushMessages: each refusal names the field it is about, not only the
// fact of a refusal.
func TestCubitPushMessages(t *testing.T) {
	cases := map[string]struct{ body, field string }{
		"unknown id":     {cubitBase + "sources:\n  - id: prom\n    path_ref: env:XX\n", "sources[0].id"},
		"duplicate id":   {cubitBase + "sources:\n  - id: cubit\n    path_ref: env:AA\n  - id: cubit\n    path_ref: env:BB\n", "sources[1].id"},
		"scry pushed":    {cubitBase + "sources:\n  - id: scry\n    via: push\n    path_ref: env:XX\n", "sources[0].via"},
		"scry hosts":     {cubitBase + "sources:\n  - id: scry\n    path_ref: env:XX\n    hosts:\n      - slug: lab\n        token_file: env:TT\n", "sources[0].hosts"},
		"push path_ref":  {cubitBase + "sources:\n  - id: cubit\n    via: push\n    path_ref: env:XX\n    hosts:\n      - slug: lab\n        token_file: env:TT\n", "sources[0].path_ref"},
		"no hosts":       {cubitBase + "sources:\n  - id: cubit\n    via: push\n    hosts: []\n", "sources[0].hosts"},
		"bad slug":       {cubitBase + "sources:\n  - id: cubit\n    via: push\n    hosts:\n      - slug: Lab\n        token_file: env:TT\n", "sources[0].hosts[0].slug"},
		"duplicate host": {cubitBase + "sources:\n  - id: cubit\n    via: push\n    hosts:\n      - slug: lab\n        token_file: env:AA\n      - slug: lab\n        token_file: env:BB\n", "sources[0].hosts[1].slug"},
		"relative token": {cubitBase + "sources:\n  - id: cubit\n    via: push\n    hosts:\n      - slug: lab\n        token_file: cubit.token\n", "sources[0].hosts[0].token_file"},
		"unknown via":    {cubitBase + "sources:\n  - id: cubit\n    via: socket\n    path_ref: env:XX\n", "sources[0].via"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := writeConfig(t, tc.body)
			if err == nil {
				t.Fatal("loaded, want a refusal")
			}
			var refused *config.Error
			if !errors.As(err, &refused) {
				t.Fatalf("%T, want *config.Error", err)
			}
			if refused.Field != tc.field {
				t.Errorf("field %q, want %q", refused.Field, tc.field)
			}
		})
	}
}

// TestCubitStaleAfter: a pushed source takes a duration in seconds, defaults to
// 900, and no other source takes it.
func TestCubitStaleAfter(t *testing.T) {
	valid := cubitBase + "sources:\n  - id: cubit\n    via: push\n    stale_after: 60s\n    hosts:\n      - slug: lab\n        token_file: env:TT\n"
	cfg, err := writeConfig(t, valid)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Sources[0].StaleAfterSeconds(); got != 60 {
		t.Errorf("stale_after = %d, want 60", got)
	}
	defaulted := cubitBase + "sources:\n  - id: cubit\n    via: push\n    hosts:\n      - slug: lab\n        token_file: env:TT\n"
	cfg, err = writeConfig(t, defaulted)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Sources[0].StaleAfterSeconds(); got != 900 {
		t.Errorf("default stale_after = %d, want 900", got)
	}
	refused := map[string]string{
		"zero": cubitBase + "sources:\n  - id: cubit\n    via: push\n    stale_after: 0s\n    hosts:\n      - slug: lab\n        token_file: env:TT\n",
		"no s": cubitBase + "sources:\n  - id: cubit\n    via: push\n    stale_after: 60\n    hosts:\n      - slug: lab\n        token_file: env:TT\n",
		"scry": cubitBase + "sources:\n  - id: scry\n    stale_after: 60s\n    path_ref: env:XX\n",
		"file": cubitBase + "sources:\n  - id: cubit\n    stale_after: 60s\n    path_ref: env:XX\n",
	}
	for name, body := range refused {
		t.Run(name, func(t *testing.T) {
			if _, err := writeConfig(t, body); err == nil {
				t.Fatal("loaded, want a refusal")
			}
		})
	}
}

// TestCubitPushHostSlugLength: "cubit-" plus the host must fit a summary
// subject slug, so the host is capped at 26 characters.
func TestCubitPushHostSlugLength(t *testing.T) {
	host := func(n int) string { return "a" + strings.Repeat("b", n-1) }
	body := func(n int) string {
		return cubitBase + "sources:\n  - id: cubit\n    via: push\n    hosts:\n      - slug: " + host(n) + "\n        token_file: env:TT\n"
	}
	if _, err := writeConfig(t, body(26)); err != nil {
		t.Fatalf("26 characters refused: %v", err)
	}
	if _, err := writeConfig(t, body(27)); err == nil {
		t.Fatal("27 characters accepted")
	}
}
