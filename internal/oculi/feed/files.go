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

// FileError refuses the url file or the token file. It names which and where,
// and never what the file holds.
type FileError struct {
	// What is "url file" or "token file".
	What string
	// Path is the path as given.
	Path string
	// Err is why.
	Err error
}

// Error implements error. A path with no separator is left out: it may be a
// token typed where the path of its file belongs.
func (e *FileError) Error() string {
	if !strings.ContainsRune(e.Path, filepath.Separator) {
		return e.What + ": " + e.Err.Error()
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
	line, err := lineOf(path)
	if err != nil {
		return "", &FileError{What: what, Path: path, Err: err}
	}
	return line, nil
}

func lineOf(path string) (line string, err error) {
	f, err := openNoFollow(path)
	if isSymlink(err) {
		return "", ErrSymlink
	}
	if err != nil {
		return "", bare(err)
	}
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

// bare drops the path from a file system error, which FileError decides
// whether to show.
func bare(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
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
