//go:build unix

package server

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestCachedLoadsAgainOnlyWhenTheFileChanges: the same file is loaded once; a
// rename onto it, a rewrite of another size and a new time each load it again.
func TestCachedLoadsAgainOnlyWhenTheFileChanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "document.json")
	at := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	write := func(name, body string, modified time.Time) {
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(name, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	st := NewState()
	loads := 0
	read := func() string {
		t.Helper()
		value, err := Cached(st, "simplex", path, func() (string, error) {
			loads++
			body, err := os.ReadFile(path)
			return string(body), err
		})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	expect := func(step, want string, count int) {
		t.Helper()
		if got := read(); got != want || loads != count {
			t.Fatalf("%s: %q after %d loads, want %q after %d", step, got, loads, want, count)
		}
	}
	write(path, "one", at)
	expect("first", "one", 1)
	expect("unchanged", "one", 1)
	next := filepath.Join(dir, "next")
	write(next, "two", at)
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
	expect("renamed onto, same size and time", "two", 2)
	write(path, "three", at)
	expect("another size", "three", 3)
	write(path, "seven", at.Add(time.Second))
	expect("another time", "seven", 4)
	expect("unchanged again", "seven", 4)
}

// TestCachedKeepsNoFailure: a failed load and a missing file are tried again,
// and two keys do not share a value.
func TestCachedKeepsNoFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "document.json")
	st := NewState()
	loads := 0
	gone := errors.New("gone")
	load := func() (int, error) { loads++; return loads, gone }
	for want := 1; want <= 2; want++ {
		if got, err := Cached(st, "a", path, load); got != want || !errors.Is(err, gone) {
			t.Fatalf("missing file: %d %v", got, err)
		}
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for want := 3; want <= 4; want++ {
		if got, err := Cached(st, "a", path, load); got != want || !errors.Is(err, gone) {
			t.Fatalf("failed load: %d %v", got, err)
		}
	}
	good := func() (int, error) { loads++; return loads, nil }
	for _, key := range []string{"a", "a", "b", "b"} {
		if _, err := Cached(st, key, path, good); err != nil {
			t.Fatal(err)
		}
	}
	if loads != 6 {
		t.Fatalf("%d loads, want one more for each key", loads)
	}
}
