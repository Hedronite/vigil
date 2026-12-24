package feed

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// maxFile is the most either file may hold.
const maxFile = 4 << 10

// Why a file is refused.
var (
	ErrSymlink    = errors.New("is a symlink")
	ErrNotRegular = errors.New("is not a regular file")
	ErrMode       = errors.New("mode is not 0600")
	ErrOwner      = errors.New("is owned by another user")
	ErrTooLarge   = errors.New("is too large")
	ErrContent    = errors.New("is not one line of printable ASCII without spaces")
	ErrURL        = errors.New("does not hold a usable http or https base URL")
)

// The two files, as an error names them.
const (
	urlFileName   = "url file"
	tokenFileName = "token file"
)

// whereFrom is how each file is chosen: by its flag, or the usual place.
var whereFrom = map[string]string{
	urlFileName:   "--url-file, default ~/.config/vigil/url",
	tokenFileName: "--token-file, default ~/.config/vigil/read.token",
}

// FileError refuses the url file or the token file. It names which and why,
// and never what the file holds.
type FileError struct {
	// What is "url file" or "token file".
	What string
	// Path is the file that was refused. It is empty when nothing could be
	// opened: what was typed there may be the token itself.
	Path string
	// Err is why.
	Err error
}

// Error implements error.
func (e *FileError) Error() string {
	if e.Path == "" {
		return e.What + " cannot be opened: " + e.Err.Error() + " (" + whereFrom[e.What] + ")"
	}
	return e.What + " " + e.Path + ": " + e.Err.Error()
}

// Unwrap exposes why the file was refused.
func (e *FileError) Unwrap() error { return e.Err }

// DefaultFiles are the url and token files used when no flag names others.
func DefaultFiles() (urlFile, tokenFile string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", fmt.Errorf("find the home directory: %w", err)
	}
	dir := filepath.Join(home, ".config", "vigil")
	return filepath.Join(dir, "url"), filepath.Join(dir, "read.token"), nil
}

// readLine reads the one line a file holds. The file is opened once, without
// following a symlink, and checked and read through that descriptor.
func readLine(what, path string) (string, error) {
	f, err := openNoFollow(path)
	switch {
	case isSymlink(err):
		return "", &FileError{What: what, Path: path, Err: ErrSymlink}
	case err != nil:
		return "", &FileError{What: what, Err: bare(err)}
	}
	line, err := lineOf(f)
	if err != nil {
		return "", &FileError{What: what, Path: path, Err: err}
	}
	return line, nil
}

// lineOf checks and reads an open file, and closes it.
func lineOf(f *os.File) (line string, err error) {
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			line, err = "", bare(closeErr)
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return "", bare(err)
	}
	if err := checkInfo(info, os.Geteuid()); err != nil {
		return "", err
	}
	return oneLine(f)
}

// bare drops the path from a file system error: FileError says what may be
// shown.
func bare(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}

// checkInfo wants a regular file of mode 0600 owned by uid.
func checkInfo(info os.FileInfo, uid int) error {
	if !info.Mode().IsRegular() {
		return ErrNotRegular
	}
	if info.Mode().Perm() != 0o600 {
		return ErrMode
	}
	if !ownedBy(info, uid) {
		return ErrOwner
	}
	return nil
}

// oneLine reads at most maxFile bytes of printable ASCII, with one newline at
// the end trimmed.
func oneLine(r io.Reader) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxFile+1))
	if err != nil {
		return "", bare(err)
	}
	if len(raw) > maxFile {
		return "", ErrTooLarge
	}
	line := strings.TrimSuffix(string(raw), "\n")
	if line == "" || strings.IndexFunc(line, func(c rune) bool { return c <= ' ' || c > '~' }) >= 0 {
		return "", ErrContent
	}
	return line, nil
}
