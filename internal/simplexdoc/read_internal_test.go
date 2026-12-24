//go:build unix

package simplexdoc

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/reasons"
)

type fakeInfo struct {
	mode     fs.FileMode
	modified time.Time
}

func (i fakeInfo) Name() string       { return "simplex.json" }
func (i fakeInfo) Size() int64        { return 0 }
func (i fakeInfo) Mode() fs.FileMode  { return i.mode }
func (i fakeInfo) ModTime() time.Time { return i.modified }
func (i fakeInfo) IsDir() bool        { return false }
func (i fakeInfo) Sys() any           { return nil }

type fakeFile struct {
	*bytes.Reader
	info     fakeInfo
	statErr  error
	closeErr error
}

func (f *fakeFile) Stat() (fs.FileInfo, error) { return f.info, f.statErr }
func (f *fakeFile) Close() error               { return f.closeErr }

func TestReadFileCloseError(t *testing.T) {
	closeErr := errors.New("close refused")
	modified := time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)
	body, gotModified, err := readFile(t.Context(), "simplex.json",
		func(string, int, fs.FileMode) (openedFile, error) {
			return &fakeFile{
				Reader:   bytes.NewReader([]byte(`{}`)),
				info:     fakeInfo{mode: 0o600, modified: modified},
				closeErr: closeErr,
			}, nil
		})
	if body != nil || !gotModified.IsZero() {
		t.Fatalf("close failure returned body %q modified %v", body, gotModified)
	}
	if !errors.Is(err, closeErr) {
		t.Fatalf("error %v does not wrap the close failure", err)
	}
	var unavailableErr *UnavailableError
	if !errors.As(err, &unavailableErr) || unavailableErr.DetailCode != reasons.SourceUnavailable {
		t.Fatalf("error = %#v, want an unavailable source", err)
	}
	if got, want := fmt.Sprint(err), "simplex document source_unavailable: close refused"; got != want {
		t.Errorf("error text = %q, want %q", got, want)
	}
}

func TestReadFileKeepsEarlierErrorOverCloseError(t *testing.T) {
	closeErr := errors.New("close refused")
	statErr := errors.New("stat refused")
	_, _, err := readFile(t.Context(), "simplex.json",
		func(string, int, fs.FileMode) (openedFile, error) {
			return &fakeFile{
				Reader:   bytes.NewReader(nil),
				info:     fakeInfo{mode: fs.ModeDir},
				statErr:  statErr,
				closeErr: closeErr,
			}, nil
		})
	if !errors.Is(err, statErr) {
		t.Fatalf("error = %v, want the stat failure", err)
	}
	if errors.Is(err, closeErr) {
		t.Fatalf("error = %v, the close failure replaced the stat failure", err)
	}
}
