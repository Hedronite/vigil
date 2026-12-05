package feed

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// planted marks a file's content, so an error that echoes it is caught.
var planted = strings.Repeat("q9x", 12)

// files is the two inputs, each of which the same refusals apply to.
var files = []struct {
	name, good, flag string
	point            func(*Options, string)
}{
	{"url", "http://" + planted + ".invalid", "--url-file", func(o *Options, p string) { o.URLFile = p }},
	{"read.token", planted, "--token-file", func(o *Options, p string) { o.TokenFile = p }},
}

// refused opens the feed with one file replaced and wants that file refused:
// the error is a *FileError for the reason, names the path and never shows the
// content.
func refused(t *testing.T, point func(*Options, string), path string, want error) {
	t.Helper()
	opts := options(t, "http://127.0.0.1:1", newClock())
	point(&opts, path)
	f, err := Open(opts)
	var fe *FileError
	if f != nil || !errors.As(err, &fe) {
		t.Fatalf("Open = %v, %v; want a *FileError", f, err)
	}
	if !errors.Is(err, want) {
		t.Errorf("error %q, want %q", err, want)
	}
	// What a user would see on the screen.
	shown := fmt.Sprint(err)
	if !strings.Contains(shown, path) {
		t.Errorf("error %q does not name the file %q", err, path)
	}
	if strings.Contains(shown, planted) {
		t.Errorf("error %q shows the file's content", err)
	}
}

func TestFileModesOtherThan0600AreRefused(t *testing.T) {
	for _, file := range files {
		for _, mode := range []os.FileMode{0o644, 0o640, 0o604, 0o660, 0o700, 0o400} {
			t.Run(file.name+" "+mode.String(), func(t *testing.T) {
				path := write(t, t.TempDir(), file.name, file.good, mode)
				refused(t, file.point, path, ErrMode)
			})
		}
	}
}

func TestWhatIsNotARegularFileIsRefused(t *testing.T) {
	for _, file := range files {
		t.Run(file.name+" symlink", func(t *testing.T) {
			dir := t.TempDir()
			link := filepath.Join(dir, "link")
			if err := os.Symlink(write(t, dir, file.name, file.good, 0o600), link); err != nil {
				t.Fatal(err)
			}
			refused(t, file.point, link, ErrSymlink)
		})
		t.Run(file.name+" dangling symlink", func(t *testing.T) {
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(filepath.Join(t.TempDir(), "absent"), link); err != nil {
				t.Fatal(err)
			}
			refused(t, file.point, link, ErrSymlink)
		})
		t.Run(file.name+" directory", func(t *testing.T) {
			refused(t, file.point, t.TempDir(), ErrNotRegular)
		})
		t.Run(file.name+" fifo", func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "pipe")
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
			refused(t, file.point, path, ErrNotRegular)
		})
	}
}

// unopened opens the feed with one path nothing can be opened at, and wants an
// error that names the flag and shows none of what was typed.
func unopened(t *testing.T, flag string, point func(*Options, string), path string, want error) {
	t.Helper()
	opts := options(t, "http://127.0.0.1:1", newClock())
	point(&opts, path)
	f, err := Open(opts)
	var fe *FileError
	if f != nil || !errors.As(err, &fe) || !errors.Is(err, want) {
		t.Fatalf("Open = %v, %v; want a *FileError for %v", f, err, want)
	}
	shown := fmt.Sprintf("%v %+v %#v", err, err, *fe)
	if strings.Contains(shown, path) || strings.Contains(shown, planted) {
		t.Errorf("the error shows what was typed: %s", shown)
	}
	if !strings.Contains(shown, flag) || !strings.Contains(shown, "default ~/.config/vigil/") {
		t.Errorf("error %q does not say where the file is chosen", err)
	}
}

// TestAFileThatCannotBeOpenedIsNamedByItsFlag: a path nothing opens at may be
// the token typed in the wrong place, with or without a separator in it.
func TestAFileThatCannotBeOpenedIsNamedByItsFlag(t *testing.T) {
	for _, file := range files {
		for name, path := range map[string]string{
			"missing":              filepath.Join(t.TempDir(), planted),
			"a token with slashes": planted + "/" + planted + "==",
			"a bare token":         planted,
		} {
			t.Run(file.name+" "+name, func(t *testing.T) {
				unopened(t, file.flag, file.point, path, fs.ErrNotExist)
			})
		}
		t.Run(file.name+" unreadable", func(t *testing.T) {
			path := write(t, t.TempDir(), planted, file.good, 0)
			unopened(t, file.flag, file.point, path, fs.ErrPermission)
		})
		t.Run(file.name+" under a file", func(t *testing.T) {
			path := filepath.Join(write(t, t.TempDir(), "plain", "x", 0o600), planted)
			unopened(t, file.flag, file.point, path, syscall.ENOTDIR)
		})
	}
}

func TestFileContentIsRefused(t *testing.T) {
	long := planted + strings.Repeat("a", maxFile)
	for _, file := range files {
		for _, tc := range []struct {
			name, content string
			want          error
		}{
			{"empty", "", ErrContent},
			{"a newline alone", "\n", ErrContent},
			{"two newlines", file.good + "\n\n", ErrContent},
			{"two lines", file.good + "\n" + file.good + "\n", ErrContent},
			{"a carriage return", file.good + "\r\n", ErrContent},
			{"a space", file.good + " x", ErrContent},
			{"a leading space", " " + file.good, ErrContent},
			{"a control byte", file.good + "\x01", ErrContent},
			{"a delete byte", file.good + "\x7f", ErrContent},
			{"a byte above ASCII", file.good + "é", ErrContent},
			{"too large", long, ErrTooLarge},
		} {
			t.Run(file.name+" "+tc.name, func(t *testing.T) {
				path := write(t, t.TempDir(), file.name, tc.content, 0o600)
				refused(t, file.point, path, tc.want)
			})
		}
	}
}

func TestAnUnusableURLIsRefusedWithoutEchoingIt(t *testing.T) {
	for _, content := range []string{
		"ftp://" + planted, planted, "http://user:" + planted + "@example.invalid",
		"http://example.invalid?t=" + planted, "http://example.invalid#" + planted,
	} {
		path := write(t, t.TempDir(), "url", content, 0o600)
		refused(t, files[0].point, path, ErrURL)
	}
}

// TestOneTrailingNewlineIsTrimmed: both files may end with one newline or
// none, and a file exactly at the size cap is read.
func TestOneTrailingNewlineIsTrimmed(t *testing.T) {
	for _, end := range []string{"", "\n"} {
		s, clk := newStub(t), newClock()
		opts := options(t, s.srv.URL, clk)
		dir := t.TempDir()
		opts.URLFile = write(t, dir, "url", s.srv.URL+end, 0o600)
		opts.TokenFile = write(t, dir, "read.token", secret+end, 0o600)
		f := open(t, opts)
		f.Poll(t.Context())
		got := s.requests()
		if len(got) == 0 || got[0].auth != "Bearer "+secret {
			t.Errorf("ending %q: requests = %+v", end, got)
		}
	}
	opts := options(t, "http://127.0.0.1:1", newClock())
	opts.TokenFile = write(t, t.TempDir(), "read.token", strings.Repeat("a", maxFile), 0o600)
	open(t, opts)
}

// TestEveryPrintableByteIsAccepted: the first and the last printable ASCII
// bytes after the space are part of a token.
func TestEveryPrintableByteIsAccepted(t *testing.T) {
	var all strings.Builder
	for c := byte('!'); c <= '~'; c++ {
		all.WriteByte(c)
	}
	s, clk := newStub(t), newClock()
	opts := options(t, s.srv.URL, clk)
	opts.TokenFile = write(t, t.TempDir(), "read.token", all.String(), 0o600)
	f := open(t, opts)
	f.Poll(t.Context())
	if got := s.requests(); len(got) == 0 || got[0].auth != "Bearer "+all.String() {
		t.Errorf("requests = %+v", got)
	}
}

func TestAFileOfAnotherUserIsRefused(t *testing.T) {
	path := write(t, t.TempDir(), "read.token", secret, 0o600)
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkInfo(info, os.Geteuid()); err != nil {
		t.Errorf("own file refused: %v", err)
	}
	if err := checkInfo(info, os.Geteuid()+1); !errors.Is(err, ErrOwner) {
		t.Errorf("another user's file: %v, want %v", err, ErrOwner)
	}
}

// TestTheEnvironmentCarriesNoToken: the token comes from the named file and
// from nowhere else.
func TestTheEnvironmentCarriesNoToken(t *testing.T) {
	for _, name := range []string{"VIGIL_READ_TOKEN_FILE", "VIGIL_READ_TOKEN", "VIGIL_TOKEN", "OCULI_TOKEN"} {
		t.Setenv(name, planted)
	}
	s, _, _ := polled(t)
	for _, r := range s.requests() {
		if r.auth != "Bearer "+secret {
			t.Errorf("Authorization = %q", r.auth)
		}
	}
}

func TestDefaultFilesAreUnderTheHomeDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	urlFile, tokenFile, err := DefaultFiles()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".config", "vigil", "url"); urlFile != want {
		t.Errorf("url file = %q, want %q", urlFile, want)
	}
	if want := filepath.Join(home, ".config", "vigil", "read.token"); tokenFile != want {
		t.Errorf("token file = %q, want %q", tokenFile, want)
	}
	t.Setenv("HOME", "")
	if _, _, err := DefaultFiles(); err == nil {
		t.Error("no home directory, and no error")
	}
}
