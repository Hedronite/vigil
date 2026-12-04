//go:build linux || darwin

package server

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// counted is a cache over one file that counts how often the file is read and
// how often its bytes are projected.
type counted struct {
	t               *testing.T
	st              *State
	path            string
	reads, projects int
}

func (c *counted) read(key string) (string, error) {
	file, err := Cached(c.st, key, c.path,
		func() ([]byte, time.Time, error) {
			c.reads++
			body, err := os.ReadFile(c.path)
			return body, time.Time{}, err
		},
		func(body []byte) string {
			c.projects++
			return string(body)
		})
	return file.Value, err
}

func (c *counted) expect(step, want string, reads, projects int) {
	c.t.Helper()
	got, err := c.read("simplex")
	if err != nil || got != want || c.reads != reads || c.projects != projects {
		c.t.Fatalf("%s: %q after %d reads and %d projections (%v), want %q after %d and %d",
			step, got, c.reads, c.projects, err, want, reads, projects)
	}
}

func put(t *testing.T, path, body string, modified time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
}

// later is a State that looks at every file an hour from now, so its times have
// settled.
func later() *State {
	st := NewState()
	st.Clock = func() time.Time { return time.Now().Add(time.Hour) }
	return st
}

// TestCachedOpensASettledFileOnlyWhenItChanges: an unchanged file is not
// opened. A rename onto it, a rewrite, a restored modification time and a
// chmod each open it again, and the bytes are projected only when they differ.
func TestCachedOpensASettledFileOnlyWhenItChanges(t *testing.T) {
	dir := t.TempDir()
	c := &counted{t: t, st: later(), path: filepath.Join(dir, "document.json")}
	at := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	put(t, c.path, "one", at)
	c.expect("first", "one", 1, 1)
	c.expect("unchanged", "one", 1, 1)
	next := filepath.Join(dir, "next")
	put(t, next, "two", at)
	if err := os.Rename(next, c.path); err != nil {
		t.Fatal(err)
	}
	c.expect("renamed onto, same size and time", "two", 2, 2)
	put(t, c.path, "six", at)
	c.expect("rewritten in place, same size and time restored", "six", 3, 3)
	put(t, c.path, "three", at.Add(time.Second))
	c.expect("another size and time", "three", 4, 4)
	if err := os.Chmod(c.path, 0o400); err != nil {
		t.Fatal(err)
	}
	c.expect("chmod, same bytes", "three", 5, 4)
	c.expect("unchanged again", "three", 5, 4)
}

// TestCachedReadsAnUnsettledFileAgain: on a filesystem whose times are coarse
// two writes can leave one identity. Until the times are more than a second
// old when looked at, the file is read every time, and projected when its bytes
// differ.
func TestCachedReadsAnUnsettledFileAgain(t *testing.T) {
	written := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	at := written.Add(200 * time.Millisecond)
	c := &counted{t: t, st: NewState(), path: filepath.Join(t.TempDir(), "document.json")}
	c.st.Clock = func() time.Time { return at }
	c.st.identify = func(string) (identity, bool) {
		return identity{inode: 1, size: 3, modified: written, changed: written}, true
	}
	put(t, c.path, "one", written)
	c.expect("first", "one", 1, 1)
	put(t, c.path, "two", written)
	c.expect("rewritten within the same tick", "two", 2, 2)
	c.expect("still unsettled, same bytes", "two", 3, 2)
	at = written.Add(time.Second)
	c.expect("exactly a second old", "two", 4, 2)
	put(t, c.path, "six", written)
	at = written.Add(time.Second + time.Nanosecond)
	c.expect("read once more now that it settles", "six", 5, 3)
	put(t, c.path, "ten", written)
	c.expect("trusted: the identity is the same", "six", 5, 3)
}

// TestSettledAt: both times have to be old; a time in the future never is.
func TestSettledAt(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	old, fresh, ahead := now.Add(-time.Minute), now.Add(-time.Millisecond), now.Add(time.Hour)
	for name, tc := range map[string]struct {
		modified, changed time.Time
		want              bool
	}{
		"both old":           {old, old, true},
		"modified a second":  {now.Add(-time.Second), old, false},
		"changed a second":   {old, now.Add(-time.Second), false},
		"just over a second": {now.Add(-time.Second - 1), now.Add(-time.Second - 1), true},
		"modified new":       {fresh, old, false},
		"changed new":        {old, fresh, false},
		"both new":           {fresh, fresh, false},
		"ahead":              {ahead, old, false},
	} {
		if got := (identity{modified: tc.modified, changed: tc.changed}).settledAt(now); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// TestCachedKeepsNoFailure: a failed read is tried again, a path that cannot be
// stated is read every time, and two keys do not share a file.
func TestCachedKeepsNoFailure(t *testing.T) {
	c := &counted{t: t, st: later(), path: filepath.Join(t.TempDir(), "document.json")}
	for want := 1; want <= 2; want++ {
		if _, err := c.read("a"); !errors.Is(err, os.ErrNotExist) || c.reads != want {
			t.Fatalf("missing file: %v after %d reads", err, c.reads)
		}
	}
	put(t, c.path, "one", time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC))
	for _, step := range []struct {
		key   string
		reads int
	}{{"a", 3}, {"a", 3}, {"b", 4}, {"b", 4}} {
		if got, err := c.read(step.key); err != nil || got != "one" || c.reads != step.reads {
			t.Fatalf("%s: %q %v after %d reads", step.key, got, err, c.reads)
		}
	}
	c.st.identify = func(string) (identity, bool) { return identity{}, false }
	for want := 5; want <= 6; want++ {
		if got, err := c.read("a"); err != nil || got != "one" || c.reads != want {
			t.Fatalf("no stat: %q %v after %d reads", got, err, c.reads)
		}
	}
}
