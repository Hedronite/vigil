//go:build unix

package scrydoc_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/scrydoc"
)

// vendored is one case's status document.
func vendored(tb testing.TB, name string) []byte {
	tb.Helper()
	return readFile(tb, filepath.Join(casesDir(tb), name, "status.json"))
}

func write(t *testing.T, body []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "status.json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	return path
}

// TestResolvePath: an absolute path or env:NAME holding one. Nothing relative,
// nothing with a dot segment, no URL.
func TestResolvePath(t *testing.T) {
	t.Setenv("VIGIL_TEST_SCRY", "/var/lib/vigil/status.json")
	t.Setenv("VIGIL_TEST_SCRY_SPACE", "/var/lib/a dir/status.json")
	for ref, want := range map[string]string{
		"/var/lib/vigil/status.json": "/var/lib/vigil/status.json",
		"/var/lib/vigil/..status":    "/var/lib/vigil/..status",
		"env:VIGIL_TEST_SCRY":        "/var/lib/vigil/status.json",
		"env:VIGIL_TEST_SCRY_SPACE":  "/var/lib/a dir/status.json",
	} {
		got, err := scrydoc.ResolvePath(ref)
		if err != nil || got != want {
			t.Errorf("%q = %q, %v; want %q", ref, got, err, want)
		}
	}

	t.Setenv("VIGIL_TEST_SCRY_EMPTY", "")
	t.Setenv("VIGIL_TEST_SCRY_RELATIVE", "state/status.json")
	t.Setenv("VIGIL_TEST_SCRY_DOTS", "/var/lib/../etc/shadow")
	t.Setenv("VIGIL_TEST_SCRY_URL", "http://example.invalid/status.json")
	t.Setenv("VIGIL_TEST_SCRY_CHAIN", "env:VIGIL_TEST_SCRY")
	t.Setenv("lower_case", "/var/lib/vigil/status.json")
	for _, ref := range []string{
		"", "status.json", "./status.json", "~/status.json",
		"/var/lib/../etc/shadow", "/var/./status.json", "/..",
		"http://example.invalid/status.json", "file:///var/lib/status.json",
		"env:", "env:VIGIL_TEST_SCRY_UNSET", "env:VIGIL_TEST_SCRY_EMPTY", "env:VIGIL_TEST_SCRY_RELATIVE",
		"env:VIGIL_TEST_SCRY_DOTS", "env:VIGIL_TEST_SCRY_URL", "env:VIGIL_TEST_SCRY_CHAIN", "env:lower_case",
		"ENV:VIGIL_TEST_SCRY",
	} {
		got, err := scrydoc.ResolvePath(ref)
		if got != "" {
			t.Errorf("%q resolved to %q", ref, got)
		}
		wantUnavailable(t, err, reasons.SourceUnavailable)
	}
}

// TestReadFileBounds: exactly the cap is read, one byte more is refused.
func TestReadFileBounds(t *testing.T) {
	if scrydoc.MaxBytes != 4<<20 {
		t.Fatalf("MaxBytes = %d, want 4 MiB", scrydoc.MaxBytes)
	}
	doc := vendored(t, "green")
	full := append(doc, bytes.Repeat([]byte(" "), scrydoc.MaxBytes-len(doc))...)
	body, _, err := scrydoc.ReadFile(t.Context(), write(t, full))
	if err != nil || len(body) != scrydoc.MaxBytes {
		t.Fatalf("at the cap: %d bytes, %v", len(body), err)
	}
	if _, err := scrydoc.Decode(body); err != nil {
		t.Errorf("a padded document no longer decodes: %v", err)
	}
	body, _, err = scrydoc.ReadFile(t.Context(), write(t, append(full, ' ')))
	if body != nil {
		t.Errorf("one byte over still returned %d bytes", len(body))
	}
	wantUnavailable(t, err, reasons.SourceUnavailable)
}

// TestReadFileRefusals: only a readable regular file is a document. A pipe
// must be refused without waiting for a writer.
func TestReadFileRefusals(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	cases := map[string]string{
		"missing":   filepath.Join(dir, "none.json"),
		"directory": dir,
		"pipe":      pipe,
		"device":    "/dev/null",
	}
	if os.Geteuid() != 0 {
		locked := write(t, vendored(t, "green"))
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatalf("chmod: %v", err)
		}
		cases["unreadable"] = locked
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() {
				body, _, err := scrydoc.ReadFile(context.Background(), path)
				if body != nil {
					err = errors.New("a body came back")
				}
				done <- err
			}()
			select {
			case err := <-done:
				wantUnavailable(t, err, reasons.SourceUnavailable)
			case <-time.After(10 * time.Second):
				t.Fatal("the read blocked")
			}
		})
	}
}

// TestReadCancelled: a cancelled call says so. That is not a statement about
// the source, so it is not an UnavailableError.
func TestReadCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	seen, err := scrydoc.Read(ctx, write(t, vendored(t, "green")), time.Now())
	if seen != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("read = %v, %v; want context.Canceled", seen, err)
	}
	if gone, ok := errors.AsType[*scrydoc.UnavailableError](err); ok {
		t.Errorf("cancellation reported as %s", gone.DetailCode)
	}
}

// TestReadSighting: received_at is the file's modification time in UTC, and
// never later than the caller's clock.
func TestReadSighting(t *testing.T) {
	path := write(t, vendored(t, "green"))
	modified := time.Date(2026, 11, 13, 20, 0, 5, 0, time.FixedZone("east", 3600))
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	link := filepath.Join(t.TempDir(), "link.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	t.Setenv("VIGIL_TEST_SCRY", link)
	for name, tc := range map[string]struct{ now, want time.Time }{
		"the file is older": {now: modified.Add(time.Minute), want: modified},
		"same instant":      {now: modified, want: modified},
		"the file is ahead": {now: modified.Add(-time.Minute), want: modified.Add(-time.Minute)},
	} {
		seen, err := scrydoc.Read(t.Context(), "env:VIGIL_TEST_SCRY", tc.now)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !seen.ReceivedAt.Equal(tc.want) || seen.ReceivedAt.Location() != time.UTC {
			t.Errorf("%s: received_at = %v, want %v in UTC", name, seen.ReceivedAt, tc.want.UTC())
		}
	}
}

// TestReadPassesRefusalsOn: each stage's refusal reaches the caller unchanged.
func TestReadPassesRefusalsOn(t *testing.T) {
	for ref, code := range map[string]string{
		"relative.json":                                         reasons.SourceUnavailable,
		filepath.Join(t.TempDir(), "none.json"):                 reasons.SourceUnavailable,
		write(t, []byte("{")):                                   reasons.SourceUnavailable,
		write(t, []byte(`{"schema":"scry.status/v1"}`)):         reasons.SchemaMajor,
		write(t, bytes.Repeat([]byte("1"), scrydoc.MaxBytes+1)): reasons.SourceUnavailable,
	} {
		seen, err := scrydoc.Read(t.Context(), ref, time.Now())
		if seen != nil {
			t.Errorf("%s: an observation came back", ref)
		}
		wantUnavailable(t, err, code)
	}
}
