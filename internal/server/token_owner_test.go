//go:build unix

package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestATokenOwnedByAnotherUserIsRefused: a test cannot give a file away without
// root, so the check is asked about the same file as another user would be.
func TestATokenOwnedByAnotherUserIsRefused(t *testing.T) {
	info, err := os.Lstat(tokenFile(t, "s", 0o600))
	if err != nil {
		t.Fatal(err)
	}
	if err := checkTokenInfo(info, os.Geteuid()); err != nil {
		t.Fatalf("own file: %v", err)
	}
	if err := checkTokenInfo(info, os.Geteuid()+1); !errors.Is(err, ErrTokenOwner) {
		t.Fatalf("another user's file: %v", err)
	}
}

// TestAMissingTokenIsNotATokenFileError: a path that does not exist may be a
// token pasted where its file's path belongs, so it is not marked printable.
func TestAMissingTokenIsNotATokenFileError(t *testing.T) {
	_, err := LoadReadTokenHash("/nonexistent/absent.token")
	var refused *TokenFileError
	if err == nil || errors.As(err, &refused) {
		t.Fatalf("%v", err)
	}
}

// TestEachRefusedTokenFileIsNamedWithItsReason: the refusal of a file that
// exists carries its path and the rule that failed, and nothing else, so the
// content cannot ride along.
func TestEachRefusedTokenFileIsNamedWithItsReason(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link.token")
	if err := os.Symlink(tokenFile(t, planted, 0o600), link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo.token")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	loose := tokenFile(t, planted, 0o600)
	if err := os.Chmod(loose, 0o640); err != nil {
		t.Fatal(err)
	}
	for path, reason := range map[string]error{
		link: ErrTokenSymlink,
		fifo: ErrTokenNotRegular,
		tokenFile(t, strings.Repeat("a", maxTokenBytes+1), 0o600): ErrTokenTooLarge,
		tokenFile(t, " \n", 0o600):                                ErrTokenEmpty,
		loose:                                                     ErrTokenMode,
	} {
		_, err := LoadReadTokenHash(path)
		var refused *TokenFileError
		if !errors.As(err, &refused) || refused.Path != path || !errors.Is(refused.Err, reason) {
			t.Errorf("%v, want %s: %v", err, path, reason)
		}
	}
}

// TestATokenFileRefusalReadsAsPathThenReason: the line an operator reads.
func TestATokenFileRefusalReadsAsPathThenReason(t *testing.T) {
	refused := &TokenFileError{Path: "/etc/vigil/read.token", Err: ErrTokenSymlink}
	if got := fmt.Sprint(refused); got != "/etc/vigil/read.token: token file is a symlink" {
		t.Fatalf("%q", got)
	}
}
