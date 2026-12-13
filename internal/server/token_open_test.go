//go:build unix

package server

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const planted = "planted-secret-value-of-32-bytes-and-more"

// refusedToken loads a path that must be refused and, when want is given,
// holds the refusal to its reason.
func refusedToken(t *testing.T, path string, want ...error) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := LoadReadTokenHash(path)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("%s was accepted", filepath.Base(path))
		}
		for _, reason := range want {
			if !errors.Is(err, reason) {
				t.Fatalf("refusal %q, want %q", err, reason)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the token open hung")
	}
}

// refusedTokenFile is refusedToken for the exported reader the gate uses, so
// both loaders are held to the same file rules.
func refusedTokenFile(t *testing.T, path string, want ...error) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := LoadReadToken(path)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("%s was accepted", filepath.Base(path))
		}
		for _, reason := range want {
			if !errors.Is(err, reason) {
				t.Fatalf("refusal %q, want %q", err, reason)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the token open hung")
	}
}

// TestLoadReadTokenRefusesALinkOrAPipe: the reader the gate uses follows no
// symlink and waits on no pipe, as the server's does.
func TestLoadReadTokenRefusesALinkOrAPipe(t *testing.T) {
	target := tokenFile(t, planted, 0o600)
	link := filepath.Join(t.TempDir(), "link.token")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	refusedTokenFile(t, link, ErrTokenSymlink)

	fifo := filepath.Join(t.TempDir(), "fifo.token")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	refusedTokenFile(t, fifo, ErrTokenNotRegular)
}

// TestLoadReadTokenRefusesALooseMode: a token the group or the world can read
// is refused by the reader the gate uses too.
func TestLoadReadTokenRefusesALooseMode(t *testing.T) {
	for _, mode := range []os.FileMode{0o640, 0o604, 0o644, 0o666} {
		refusedTokenFile(t, chmodToken(t, planted, mode), ErrTokenMode)
	}
	for _, mode := range []os.FileMode{0o600, 0o400} {
		got, err := LoadReadToken(chmodToken(t, " "+planted+"\n", mode))
		if err != nil || got != planted {
			t.Errorf("mode %o: %q %v", mode, got, err)
		}
	}
}

func chmodToken(t *testing.T, secret string, mode os.FileMode) string {
	t.Helper()
	path := tokenFile(t, secret, 0o600)
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestASymlinkedTokenIsRefused(t *testing.T) {
	target := tokenFile(t, planted, 0o600)
	link := filepath.Join(t.TempDir(), "link.token")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	refusedToken(t, link)
}

func TestAFIFOTokenIsRefusedPromptly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fifo.token")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	refusedToken(t, path)
}

func TestADirectoryTokenIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dir.token")
	if err := os.Mkdir(path, 0o600); err != nil {
		t.Fatal(err)
	}
	refusedToken(t, path)
}

func TestATokenLooserThan0600IsRefused(t *testing.T) {
	for _, mode := range []os.FileMode{0o700, 0o640, 0o604, 0o601, 0o610, 0o644, 0o666} {
		refusedToken(t, chmodToken(t, planted, mode), ErrTokenMode)
	}
}

func TestATokenAt0600OrTighterLoads(t *testing.T) {
	for _, mode := range []os.FileMode{0o600, 0o400} {
		got, err := LoadReadTokenHash(chmodToken(t, " "+planted+"\n", mode))
		if err != nil || got != tokenHash(t, planted) {
			t.Errorf("mode %o: %v", mode, err)
		}
	}
}

func TestTheTokenCapIsExact(t *testing.T) {
	at := strings.Repeat("a", 4096)
	got, err := LoadReadTokenHash(tokenFile(t, at, 0o600))
	if err != nil || got != tokenHash(t, at) {
		t.Fatalf("a token at the cap: %v", err)
	}
	refusedToken(t, tokenFile(t, planted+strings.Repeat("a", 4097-len(planted)), 0o600))
}

func TestAnEmptyTokenIsRefused(t *testing.T) {
	refusedToken(t, tokenFile(t, " \n", 0o600), ErrTokenEmpty)
}

// TestATokenUnder32BytesIsRefused: the length is that of the trimmed secret,
// and 32 bytes is enough.
func TestATokenUnder32BytesIsRefused(t *testing.T) {
	for _, secret := range []string{"a", strings.Repeat("a", 31), "  " + strings.Repeat("a", 31) + "  \n"} {
		refusedToken(t, tokenFile(t, secret, 0o600), ErrTokenShort)
	}
	at := strings.Repeat("a", 32)
	if got, err := LoadReadTokenHash(tokenFile(t, at+"\n", 0o600)); err != nil || got != tokenHash(t, at) {
		t.Fatalf("32 bytes: %v", err)
	}
}

// TestAMissingTokenKeepsItsCause: errors.Is still sees why the open failed.
func TestAMissingTokenKeepsItsCause(t *testing.T) {
	_, err := LoadReadTokenHash(filepath.Join(t.TempDir(), "absent.token"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%v", err)
	}
}
