package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Hedronite/vigil/internal/simplexdoc"
)

const (
	readTokenEnv      = "VIGIL_READ_TOKEN_FILE"
	signalTokenEnv    = "VIGIL_SIGNAL_TOKEN_FILE"
	testimonyTokenEnv = "VIGIL_TESTIMONY_TOKEN_FILE"
)

// A token file is read up to maxTokenBytes, and the secret in it, once the
// space around it is trimmed, is at least minTokenBytes: 32 bytes is what
// `openssl rand -hex 16` writes, and shorter can be guessed.
const (
	minTokenBytes = 32
	maxTokenBytes = 4 << 10
)

var (
	// ErrTokenMissing means no read token path was configured.
	ErrTokenMissing = errors.New("read token path is not configured")
	// ErrTokenMode means the token file is readable by others.
	ErrTokenMode = errors.New("token file permissions are too loose")
	// ErrTokenEmpty means the token file has no secret.
	ErrTokenEmpty = errors.New("token file is empty")
	// ErrTokenShort means the secret is under minTokenBytes.
	ErrTokenShort = errors.New("token is shorter than 32 bytes")
	// ErrTokenSymlink means the token path is a symbolic link.
	ErrTokenSymlink = errors.New("token file is a symlink")
	// ErrTokenNotRegular means the token path is not a regular file.
	ErrTokenNotRegular = errors.New("token file is not a regular file")
	// ErrTokenOwner means another user owns the token file.
	ErrTokenOwner = errors.New("token file is owned by another user")
	// ErrTokenTooLarge means the token file is over the size that is read.
	ErrTokenTooLarge = errors.New("token file is too large")
)

// TokenFileError refuses a token file that exists. It names the path and never
// the content. A path that could not be opened at all is not reported this way,
// because it may be a token written where its file's path belongs.
type TokenFileError struct {
	Path string
	Err  error
}

func (e *TokenFileError) Error() string { return e.Path + ": " + e.Err.Error() }

// Unwrap exposes why the file was refused.
func (e *TokenFileError) Unwrap() error { return e.Err }

// SignalTokenPath resolves the signal-token file path from config and environment.
func SignalTokenPath(locator string) (string, error) {
	if path := strings.TrimSpace(os.Getenv(signalTokenEnv)); path != "" {
		return path, nil
	}
	if locator == "" {
		return "", ErrTokenMissing
	}
	return simplexdoc.ResolvePath(locator)
}

// ReadTokenPath resolves the read-token file path from config and environment.
func ReadTokenPath(locator string) (string, error) {
	if path := strings.TrimSpace(os.Getenv(readTokenEnv)); path != "" {
		return path, nil
	}
	if locator == "" {
		return "", ErrTokenMissing
	}
	return simplexdoc.ResolvePath(locator)
}

// TestimonyTokenPath resolves the testimony-token file path from config and environment.
func TestimonyTokenPath(locator string) (string, error) {
	if path := strings.TrimSpace(os.Getenv(testimonyTokenEnv)); path != "" {
		return path, nil
	}
	if locator == "" {
		return "", ErrTokenMissing
	}
	return simplexdoc.ResolvePath(locator)
}

// LoadTestimonyTokenHash resolves the testimony token locator and loads its hash.
func LoadTestimonyTokenHash(locator string) ([32]byte, error) {
	path, err := TestimonyTokenPath(locator)
	if err != nil {
		return [32]byte{}, err
	}
	return LoadReadTokenHash(path)
}

// LoadSignalTokenHash resolves the signal token locator and loads its hash.
func LoadSignalTokenHash(locator string) ([32]byte, error) {
	path, err := SignalTokenPath(locator)
	if err != nil {
		return [32]byte{}, err
	}
	return LoadReadTokenHash(path)
}

// LoadReadToken reads the token file and returns the secret it holds, with the
// space around it trimmed. The path is opened once and the checks and the read
// run on that descriptor, so the file that was checked is the file that is
// read, and nothing here keeps a second copy of the secret.
func LoadReadToken(path string) (string, error) {
	raw, err := readTokenFile(path)
	if err != nil {
		return "", err
	}
	raw = bytesTrimSpace(raw)
	if err := checkTokenLength(len(raw)); err != nil {
		return "", &TokenFileError{Path: path, Err: err}
	}
	return string(raw), nil
}

// LoadReadTokenHash reads the token file and returns the SHA-256 of its content.
func LoadReadTokenHash(path string) ([32]byte, error) {
	var zero [32]byte
	token, err := LoadReadToken(path)
	if err != nil {
		return zero, err
	}
	return sha256.Sum256([]byte(token)), nil
}

// checkTokenLength tells an empty token file from a short secret.
func checkTokenLength(n int) error {
	if n == 0 {
		return ErrTokenEmpty
	}
	if n < minTokenBytes {
		return ErrTokenShort
	}
	return nil
}

// readTokenFile opens the path once and checks and reads that descriptor, so
// the file that was checked is the file that is read.
func readTokenFile(path string) (raw []byte, err error) {
	f, err := openToken(path)
	if isSymlink(err) {
		return nil, &TokenFileError{Path: path, Err: ErrTokenSymlink}
	}
	if err != nil {
		return nil, fmt.Errorf("read token: %w", err)
	}
	defer func() {
		// A close error is a refusal like any other, as for the documents.
		if closeErr := f.Close(); closeErr != nil {
			raw, err = nil, fmt.Errorf("read token: %w", closeErr)
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("read token: %w", err)
	}
	if err := checkTokenInfo(info, os.Geteuid()); err != nil {
		return nil, &TokenFileError{Path: path, Err: err}
	}
	return readCapped(f, path)
}

// readCapped reads one byte past the cap, so an oversize file is told apart
// from one that fills it.
func readCapped(r io.Reader, path string) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxTokenBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read token: %w", err)
	}
	if len(raw) > maxTokenBytes {
		return nil, &TokenFileError{Path: path, Err: ErrTokenTooLarge}
	}
	return raw, nil
}

// checkTokenInfo wants a regular file, mode 0600 or tighter, owned by uid.
func checkTokenInfo(info os.FileInfo, uid int) error {
	if !info.Mode().IsRegular() {
		return ErrTokenNotRegular
	}
	if info.Mode().Perm()&^0o600 != 0 {
		return ErrTokenMode
	}
	if !ownedBy(info, uid) {
		return ErrTokenOwner
	}
	return nil
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func tokenAuthorized(presented []byte, want [32]byte) bool {
	if len(presented) == 0 {
		return false
	}
	got := sha256.Sum256(presented)
	return subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

// bearerToken reads RFC 9110's Bearer credentials: the scheme is
// case-insensitive and is followed by exactly one ASCII space before the
// token. Anything else is no credential, which gets the same 401.
func bearerToken(h string) []byte {
	const scheme = "Bearer"
	if len(h) <= len(scheme) || !strings.EqualFold(h[:len(scheme)], scheme) || h[len(scheme)] != ' ' {
		return nil
	}
	token := h[len(scheme)+1:]
	if token == "" || token[0] == ' ' {
		return nil
	}
	return []byte(strings.TrimSpace(token))
}
