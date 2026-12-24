//go:build unix

package augurdoc_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/reasons"
)

// vendored is one case's verdict document.
func vendored(tb testing.TB, name string) []byte {
	tb.Helper()
	return readFile(tb, filepath.Join(casesDir(tb), name, "verdict.json"))
}

func write(t *testing.T, body []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "verdict.json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	return path
}

// TestResolvePath: an absolute path or env:NAME holding one. Nothing relative,
// nothing with a dot segment, no URL.
func TestResolvePath(t *testing.T) {
	t.Setenv("VIGIL_TEST_AUGUR", "/var/lib/vigil/verdict.json")
	t.Setenv("VIGIL_TEST_AUGUR_SPACE", "/var/lib/a dir/verdict.json")
	for ref, want := range map[string]string{
		"/var/lib/vigil/verdict.json": "/var/lib/vigil/verdict.json",
		"/var/lib/vigil/..verdict":    "/var/lib/vigil/..verdict",
		"env:VIGIL_TEST_AUGUR":        "/var/lib/vigil/verdict.json",
		"env:VIGIL_TEST_AUGUR_SPACE":  "/var/lib/a dir/verdict.json",
	} {
		got, err := augurdoc.ResolvePath(ref)
		if err != nil || got != want {
			t.Errorf("%q = %q, %v; want %q", ref, got, err, want)
		}
	}

	t.Setenv("VIGIL_TEST_AUGUR_EMPTY", "")
	t.Setenv("VIGIL_TEST_AUGUR_RELATIVE", "state/verdict.json")
	t.Setenv("VIGIL_TEST_AUGUR_DOTS", "/var/lib/../etc/shadow")
	t.Setenv("VIGIL_TEST_AUGUR_URL", "http://example.invalid/verdict.json")
	t.Setenv("VIGIL_TEST_AUGUR_CHAIN", "env:VIGIL_TEST_AUGUR")
	t.Setenv("lower_case", "/var/lib/vigil/verdict.json")
	for _, ref := range []string{
		"", "verdict.json", "./verdict.json", "~/verdict.json",
		"/var/lib/../etc/shadow", "/var/./verdict.json", "/..",
		"http://example.invalid/verdict.json", "file:///var/lib/verdict.json",
		"env:", "env:VIGIL_TEST_AUGUR_UNSET", "env:VIGIL_TEST_AUGUR_EMPTY", "env:VIGIL_TEST_AUGUR_RELATIVE",
		"env:VIGIL_TEST_AUGUR_DOTS", "env:VIGIL_TEST_AUGUR_URL", "env:VIGIL_TEST_AUGUR_CHAIN", "env:lower_case",
		"ENV:VIGIL_TEST_AUGUR",
	} {
		got, err := augurdoc.ResolvePath(ref)
		if got != "" {
			t.Errorf("%q resolved to %q", ref, got)
		}
		wantUnavailable(t, err, reasons.SourceUnavailable)
	}
}

// TestReadFileBounds: exactly the cap is read, one byte more is refused.
func TestReadFileBounds(t *testing.T) {
	if augurdoc.MaxBytes != 4<<20 {
		t.Fatalf("MaxBytes = %d, want 4 MiB", augurdoc.MaxBytes)
	}
	doc := vendored(t, "green-watchdog-only")
	full := append(doc, bytes.Repeat([]byte(" "), augurdoc.MaxBytes-len(doc))...)
	body, _, err := augurdoc.ReadFile(t.Context(), write(t, full))
	if err != nil || len(body) != augurdoc.MaxBytes {
		t.Fatalf("at the cap: %d bytes, %v", len(body), err)
	}
	if _, err := augurdoc.Decode(body); err != nil {
		t.Errorf("a padded document no longer decodes: %v", err)
	}
	body, _, err = augurdoc.ReadFile(t.Context(), write(t, append(full, ' ')))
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
		locked := write(t, vendored(t, "green-watchdog-only"))
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatalf("chmod: %v", err)
		}
		cases["unreadable"] = locked
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() {
				body, _, err := augurdoc.ReadFile(context.Background(), path)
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
	seen, err := augurdoc.Read(ctx, write(t, vendored(t, "green-watchdog-only")), time.Now())
	if seen != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("read = %v, %v; want context.Canceled", seen, err)
	}
	if gone, ok := errors.AsType[*augurdoc.UnavailableError](err); ok {
		t.Errorf("cancellation reported as %s", gone.DetailCode)
	}
}

// TestReadSighting: received_at is the file's modification time in UTC, and
// never later than the caller's clock.
func TestReadSighting(t *testing.T) {
	path := write(t, vendored(t, "green-watchdog-only"))
	modified := time.Date(2026, 11, 13, 18, 0, 5, 0, time.FixedZone("east", 3600))
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	link := filepath.Join(t.TempDir(), "link.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	t.Setenv("VIGIL_TEST_AUGUR", link)
	for name, tc := range map[string]struct{ now, want time.Time }{
		"the file is older": {now: modified.Add(time.Minute), want: modified},
		"same instant":      {now: modified, want: modified},
		"the file is ahead": {now: modified.Add(-time.Minute), want: modified.Add(-time.Minute)},
	} {
		seen, err := augurdoc.Read(t.Context(), "env:VIGIL_TEST_AUGUR", tc.now)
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
		"relative.json":                                          reasons.SourceUnavailable,
		filepath.Join(t.TempDir(), "none.json"):                  reasons.SourceUnavailable,
		write(t, []byte("{")):                                    reasons.SourceUnavailable,
		write(t, []byte(`{"apiVersion":"augur.verdict/v1"}`)):    reasons.SchemaMajor,
		write(t, bytes.Repeat([]byte("1"), augurdoc.MaxBytes+1)): reasons.SourceUnavailable,
	} {
		seen, err := augurdoc.Read(t.Context(), ref, time.Now())
		if seen != nil {
			t.Errorf("%s: an observation came back", ref)
		}
		wantUnavailable(t, err, code)
	}
}
