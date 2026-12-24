package server

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadTokenPathEnvOverridesLocator(t *testing.T) {
	_, err := ReadTokenPath("")
	if !errors.Is(err, ErrTokenMissing) {
		t.Fatalf("empty locator = %v, want ErrTokenMissing", err)
	}
	want := filepath.Join(t.TempDir(), "t")
	t.Setenv(readTokenEnv, want)
	got, err := ReadTokenPath("/ignored/path")
	if err != nil || got != want {
		t.Fatalf("override = %q %v, want %q", got, err, want)
	}
}

func TestLoadReadTokenHashMissing(t *testing.T) {
	_, err := LoadReadTokenHash(filepath.Join(t.TempDir(), "missing"))
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestLoadSignalTokenHash(t *testing.T) {
	_, err := LoadSignalTokenHash("")
	if !errors.Is(err, ErrTokenMissing) {
		t.Fatalf("missing = %v", err)
	}
	okPath := tokenFile(t, strings.Repeat("a", 32), 0o600)
	t.Setenv(signalTokenEnv, okPath)
	if _, err := LoadSignalTokenHash("ignored"); err != nil {
		t.Fatalf("load = %v", err)
	}
	badPath := tokenFile(t, "secret", 0o644)
	t.Setenv(signalTokenEnv, badPath)
	_, err = LoadSignalTokenHash("ignored")
	if !errors.Is(err, ErrTokenMode) {
		t.Fatalf("mode = %v", err)
	}
}

func TestTestimonyTokenPathEnvAndMissing(t *testing.T) {
	_, err := TestimonyTokenPath("")
	if !errors.Is(err, ErrTokenMissing) {
		t.Fatalf("empty = %v, want ErrTokenMissing", err)
	}
	want := filepath.Join(t.TempDir(), "t")
	t.Setenv(testimonyTokenEnv, want)
	got, err := TestimonyTokenPath("/ignored")
	if err != nil || got != want {
		t.Fatalf("env = %q %v, want %q", got, err, want)
	}
}

func TestLoadTestimonyTokenHash(t *testing.T) {
	_, err := LoadTestimonyTokenHash("")
	if !errors.Is(err, ErrTokenMissing) {
		t.Fatalf("missing = %v", err)
	}
	okPath := tokenFile(t, strings.Repeat("a", 32), 0o600)
	t.Setenv(testimonyTokenEnv, okPath)
	if _, err := LoadTestimonyTokenHash("ignored"); err != nil {
		t.Fatalf("load = %v", err)
	}
}

func TestSignalTokenPathEnvAndMissing(t *testing.T) {
	_, err := SignalTokenPath("")
	if !errors.Is(err, ErrTokenMissing) {
		t.Fatalf("empty = %v, want ErrTokenMissing", err)
	}
	want := filepath.Join(t.TempDir(), "s")
	t.Setenv(signalTokenEnv, want)
	got, err := SignalTokenPath("/ignored")
	if err != nil || got != want {
		t.Fatalf("env = %q %v, want %q", got, err, want)
	}
}

// TestLoadReadToken: the secret comes back with the space around it trimmed,
// and its hash is the hash of exactly that secret, so the gate and the server
// read one token the same way.
func TestLoadReadToken(t *testing.T) {
	secret := strings.Repeat("a", 32)
	for _, held := range []string{secret, secret + "\n", " \t" + secret + "  \n"} {
		path := tokenFile(t, held, 0o600)
		got, err := LoadReadToken(path)
		if err != nil || got != secret {
			t.Fatalf("token = %q %v, want the trimmed secret", got, err)
		}
		if hash, err := LoadReadTokenHash(path); err != nil || hash != tokenHash(t, secret) {
			t.Fatalf("hash = %v", err)
		}
	}
}

// TestLoadReadTokenRefusesAnEmptyFile: a file of nothing but space holds no
// secret, and one under 32 bytes can be guessed.
func TestLoadReadTokenRefusesAnEmptyFile(t *testing.T) {
	if _, err := LoadReadToken(tokenFile(t, " \n\t ", 0o600)); !errors.Is(err, ErrTokenEmpty) {
		t.Errorf("empty = %v, want ErrTokenEmpty", err)
	}
	if _, err := LoadReadToken(tokenFile(t, strings.Repeat("a", 31), 0o600)); !errors.Is(err, ErrTokenShort) {
		t.Errorf("short = %v, want ErrTokenShort", err)
	}
}

func TestLoadReadTokenRefusesADirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dir.token")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadReadToken(path); !errors.Is(err, ErrTokenNotRegular) {
		t.Errorf("directory = %v, want ErrTokenNotRegular", err)
	}
}

func TestLoadReadTokenRefusesAFileOverTheCap(t *testing.T) {
	if _, err := LoadReadToken(tokenFile(t, strings.Repeat("a", 4097), 0o600)); !errors.Is(err, ErrTokenTooLarge) {
		t.Errorf("oversize = %v, want ErrTokenTooLarge", err)
	}
}

// TestLoadReadTokenKeepsTheCauseOfAMissingFile: a path that cannot be opened
// says so, and names no content.
func TestLoadReadTokenKeepsTheCauseOfAMissingFile(t *testing.T) {
	_, err := LoadReadToken(filepath.Join(t.TempDir(), "absent.token"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%v", err)
	}
}
