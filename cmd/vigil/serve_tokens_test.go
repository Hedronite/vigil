package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/config"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/server"
)

func TestLoadServeTokenHashesRejectsMissingSignal(t *testing.T) {
	dir := t.TempDir()
	readPath := filepath.Join(dir, "read.token")
	if err := os.WriteFile(readPath, []byte(floored("read")), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VIGIL_READ_TOKEN_FILE", readPath)
	cfg := &config.Config{Tokens: &config.Tokens{
		ReadFile: "env:VIGIL_READ_TOKEN_FILE", SignalFile: "",
	}}
	_, _, err := loadServeTokenHashes(cfg)
	if ee, ok := exitcode.As(err); !ok || ee.Code != "missing_signal_token" {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadServeTokenHashesRejectsUnusableSignal(t *testing.T) {
	dir := t.TempDir()
	readPath := filepath.Join(dir, "read.token")
	sigPath := filepath.Join(dir, "signal.token")
	if err := os.WriteFile(readPath, []byte(floored("read")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sigPath, []byte(floored("signal")), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VIGIL_READ_TOKEN_FILE", readPath)
	t.Setenv("VIGIL_SIGNAL_TOKEN_FILE", sigPath)
	cfg := &config.Config{Tokens: &config.Tokens{
		ReadFile: "env:VIGIL_READ_TOKEN_FILE", SignalFile: "env:VIGIL_SIGNAL_TOKEN_FILE",
	}}
	_, sig, err := loadServeTokenHashes(cfg)
	if err == nil {
		t.Fatalf("unexpected sig %x", sig)
	}
	if ee, ok := exitcode.As(err); !ok || ee.Code != "token_unusable" {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadServeTokenHashesRequiresNonemptySignalFile(t *testing.T) {
	dir := t.TempDir()
	readPath := filepath.Join(dir, "read.token")
	if err := os.WriteFile(readPath, []byte(floored("read")), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VIGIL_READ_TOKEN_FILE", readPath)
	cfg := &config.Config{Tokens: &config.Tokens{
		ReadFile: "env:VIGIL_READ_TOKEN_FILE", SignalFile: "",
	}}
	read, sig, err := loadServeTokenHashes(cfg)
	if err == nil {
		t.Fatal("expected error")
	}
	var zero [32]byte
	if read == zero || sig != zero {
		t.Fatalf("read=%x sig=%x", read, sig)
	}
	if ee, ok := exitcode.As(err); !ok || ee.Code != "missing_signal_token" {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadTestimonyTokenHashSkipsWhenNoPush(t *testing.T) {
	cfg := &config.Config{Tokens: &config.Tokens{TestimonyFile: ""}}
	h, err := loadTestimonyTokenHash(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var zero [32]byte
	if h != zero {
		t.Fatal("expected zero hash without push")
	}
}

func TestLoadTestimonyTokenHashRejectsMissingWhenPush(t *testing.T) {
	cfg := &config.Config{
		Authorities: []config.Authority{{ID: "simplex", Via: "push"}},
	}
	_, err := loadTestimonyTokenHash(cfg)
	if ee, ok := exitcode.As(err); !ok || ee.Code != "missing_testimony_token" {
		t.Fatalf("nil tokens err = %v", err)
	}
	cfg = &config.Config{
		Authorities: []config.Authority{{ID: "simplex", Via: "push"}},
		Tokens:      &config.Tokens{TestimonyFile: ""},
	}
	_, err = loadTestimonyTokenHash(cfg)
	if ee, ok := exitcode.As(err); !ok || ee.Code != "missing_testimony_token" {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadTestimonyTokenHashLoadsWhenPush(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "testimony.token")
	if err := os.WriteFile(path, []byte(floored("witness")), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VIGIL_TESTIMONY_TOKEN_FILE", path)
	cfg := &config.Config{
		Authorities: []config.Authority{{ID: "simplex", Via: "push"}},
		Tokens:      &config.Tokens{TestimonyFile: "env:VIGIL_TESTIMONY_TOKEN_FILE"},
	}
	h, err := loadTestimonyTokenHash(cfg)
	if err != nil {
		t.Fatal(err)
	}
	want, err := server.LoadTestimonyTokenHash("env:VIGIL_TESTIMONY_TOKEN_FILE")
	if err != nil || h != want {
		t.Fatalf("hash mismatch")
	}
}

func TestLoadServeTokenHashesLoadsGoodTokens(t *testing.T) {
	dir := t.TempDir()
	readPath := filepath.Join(dir, "read.token")
	sigPath := filepath.Join(dir, "signal.token")
	if err := os.WriteFile(readPath, []byte(floored("read-secret")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sigPath, []byte(floored("sig-secret")), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VIGIL_READ_TOKEN_FILE", readPath)
	t.Setenv("VIGIL_SIGNAL_TOKEN_FILE", sigPath)
	cfg := &config.Config{Tokens: &config.Tokens{
		ReadFile: "env:VIGIL_READ_TOKEN_FILE", SignalFile: "env:VIGIL_SIGNAL_TOKEN_FILE",
	}}
	_, sig, err := loadServeTokenHashes(cfg)
	if err != nil {
		t.Fatal(err)
	}
	want, err := server.LoadSignalTokenHash("env:VIGIL_SIGNAL_TOKEN_FILE")
	if err != nil {
		t.Fatal(err)
	}
	if sig != want {
		t.Fatalf("sig mismatch")
	}
	var zero [32]byte
	if sig == zero {
		t.Fatal("zero hash")
	}
}

// TestDistinctTokenHashes: one secret may not open two doors.
func TestDistinctTokenHashes(t *testing.T) {
	a, b, c := [32]byte{1}, [32]byte{2}, [32]byte{3}
	var zero [32]byte
	for name, tc := range map[string]struct {
		read, signal, testimony [32]byte
		ok                      bool
	}{
		"all three differ":             {a, b, c, true},
		"no testimony token":           {a, b, zero, true},
		"read is signal":               {a, a, c, false},
		"read is signal, no testimony": {a, a, zero, false},
		"testimony is read":            {a, b, a, false},
		"testimony is signal":          {a, b, b, false},
	} {
		t.Run(name, func(t *testing.T) {
			err := distinctTokenHashes(tc.read, tc.signal, tc.testimony)
			if tc.ok {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			ee, isExit := exitcode.As(err)
			if !isExit || ee.Code != "token_shared" || ee.Exit != exitcode.Startup {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// TestServeStartupSharedTokens: the listener refuses to start when one file is
// both the read and the signal token, or when it is also the testimony token.
func TestServeStartupSharedTokens(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(dir, "shared.token")
	other := filepath.Join(dir, "other.token")
	if err := os.WriteFile(shared, []byte(floored("one-secret")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte(floored("another-secret")), 0o600); err != nil {
		t.Fatal(err)
	}
	publish(t, vendoredDoc(t, "green"), generated)
	for name, tc := range map[string]struct{ read, signal, testimony string }{
		"read is signal":      {shared, shared, ""},
		"testimony is read":   {shared, other, shared},
		"testimony is signal": {other, shared, shared},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("VIGIL_READ_TOKEN_FILE", tc.read)
			t.Setenv("VIGIL_SIGNAL_TOKEN_FILE", tc.signal)
			tokens := "tokens:\n  read_file: env:VIGIL_READ_TOKEN_FILE\n  signal_file: env:VIGIL_SIGNAL_TOKEN_FILE\n"
			authorities := "authorities:\n  - id: simplex\n    path_ref: env:VIGIL_TEST_SIMPLEX\n"
			if tc.testimony != "" {
				t.Setenv("VIGIL_TESTIMONY_TOKEN_FILE", tc.testimony)
				authorities += "  - id: augur\n    via: push\n"
				tokens += "  testimony_file: env:VIGIL_TESTIMONY_TOKEN_FILE\n"
			}
			cfg := "apiVersion: vigil.config/v0\nlisten: \"127.0.0.1:10082\"\n" + authorities + tokens
			path := writeText(t, "config.yaml", cfg)
			code, _, errs := call(t, liveHandlers(), "serve", "--config", path)
			if code != exitcode.Startup || !strings.Contains(errs, "token_shared") {
				t.Fatalf("exit=%d stderr=%q, want %d and token_shared", code, errs, exitcode.Startup)
			}
		})
	}
	// A Simplex vantage token shares no secret with read, signal, testimony or
	// a Cubit host token.
	for _, class := range []string{"read", "signal", "testimony", "cubit"} {
		t.Run("vantage is "+class, func(t *testing.T) {
			readPath, signalPath, witnessPath, cubitPath, vantagePath := other, other, other, other, shared
			switch class {
			case "read":
				readPath = shared
			case "signal":
				signalPath = shared
			case "testimony":
				witnessPath = shared
			case "cubit":
				cubitPath = shared
			}
			t.Setenv("VIGIL_READ_TOKEN_FILE", readPath)
			t.Setenv("VIGIL_SIGNAL_TOKEN_FILE", signalPath)
			t.Setenv("VIGIL_TESTIMONY_TOKEN_FILE", witnessPath)
			t.Setenv("VIGIL_CUBIT_TOKEN", cubitPath)
			t.Setenv("VIGIL_VANTAGE_TOKEN", vantagePath)
			t.Setenv("VIGIL_TEST_SIMPLEX", "")
			cfg := `apiVersion: vigil.config/v0
listen: "127.0.0.1:10082"
authorities:
  - id: simplex
    via: push
    vantages:
      - slug: lab
        token_file: env:VIGIL_VANTAGE_TOKEN
  - id: augur
    via: push
sources:
  - id: cubit
    via: push
    hosts:
      - slug: lab
        token_file: env:VIGIL_CUBIT_TOKEN
tokens:
  read_file: env:VIGIL_READ_TOKEN_FILE
  signal_file: env:VIGIL_SIGNAL_TOKEN_FILE
  testimony_file: env:VIGIL_TESTIMONY_TOKEN_FILE
`
			path := writeText(t, "config.yaml", cfg)
			code, _, errs := call(t, liveHandlers(), "serve", "--config", path)
			if code != exitcode.Startup || !strings.Contains(errs, "token_shared") {
				t.Fatalf("exit=%d stderr=%q, want %d and token_shared", code, errs, exitcode.Startup)
			}
		})
	}
}
