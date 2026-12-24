package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const when = 1_700_000_000

// inputs writes three source files and returns the NAME=SRC arguments, out of
// order.
func inputs(t *testing.T) []string {
	t.Helper()
	dir := t.TempDir()
	var specs []string
	for _, name := range []string{"tool", "README.md", "LICENSE"} {
		source := filepath.Join(dir, "src-"+name)
		if err := os.WriteFile(source, []byte("body of "+name), 0o600); err != nil {
			t.Fatal(err)
		}
		specs = append(specs, name+"="+source)
	}
	return specs
}

func build(t *testing.T, specs []string) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "a.tar.gz")
	var errs bytes.Buffer
	args := append([]string{"-out", out, "-dir", "tool_1", "-mtime", "1700000000", "-exec", "tool"}, specs...)
	if code := status(args, &errs); code != 0 || errs.Len() != 0 {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// TestRelativeOutNamesTheArchive: the release script names -out relative to the
// repository root, and the write lands exactly there.
func TestRelativeOutNamesTheArchive(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	var errs bytes.Buffer
	args := append([]string{"-out", "dist/archive.tar.gz", "-dir", "tool_1", "-mtime", "1700000000"}, inputs(t)...)
	if code := status(args, &errs); code != 0 || errs.Len() != 0 {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "dist", "archive.tar.gz")); err != nil {
		t.Fatalf("archive was not written under the relative target: %v", err)
	}
}

// TestInvalidOutNameIsRefused: a path with no base name is refused before
// opening a root, so it never writes into the current directory.
func TestInvalidOutNameIsRefused(t *testing.T) {
	specs := inputs(t)
	for _, out := range []string{".", ".."} {
		var errs bytes.Buffer
		args := append([]string{"-out", out, "-dir", "tool_1", "-mtime", "1700000000"}, specs...)
		if code := status(args, &errs); code != 1 || !strings.Contains(errs.String(), "invalid output name") {
			t.Errorf("-out %q: exit %d, stderr %q", out, code, errs.String())
		}
	}
}

// TestTheArchiveIsDeterministic: the same inputs give the same bytes, whatever
// order they are named in and whenever the sources were written.
func TestTheArchiveIsDeterministic(t *testing.T) {
	specs := inputs(t)
	first := build(t, specs)
	reversed := slices.Clone(specs)
	slices.Reverse(reversed)
	later := time.Now().Add(time.Hour)
	for _, spec := range specs {
		_, source, _ := strings.Cut(spec, "=")
		if err := os.Chtimes(source, later, later); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(source, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(first, build(t, reversed)) {
		t.Fatal("the same inputs gave other bytes")
	}
}

// TestTheArchiveCarriesNothingOfTheMachine: sorted names under one directory,
// root-owned with no names, the given time, fixed modes and a bare gzip header.
func TestTheArchiveCarriesNothingOfTheMachine(t *testing.T) {
	zipped, err := gzip.NewReader(bytes.NewReader(build(t, inputs(t))))
	if err != nil {
		t.Fatal(err)
	}
	if zipped.Name != "" || zipped.Comment != "" || !zipped.ModTime.IsZero() {
		t.Errorf("gzip header: %q %q %v", zipped.Name, zipped.Comment, zipped.ModTime)
	}
	files := tar.NewReader(zipped)
	var names []string
	modes := map[string]int64{"tool_1/": 0o755, "tool_1/LICENSE": 0o644, "tool_1/README.md": 0o644, "tool_1/tool": 0o755}
	for {
		header, err := files.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, header.Name)
		if header.Uid != 0 || header.Gid != 0 || header.Uname != "" || header.Gname != "" || header.ModTime.Unix() != when || header.Mode != modes[header.Name] {
			t.Errorf("%s: %d:%d %q:%q mode %o time %d", header.Name, header.Uid, header.Gid, header.Uname, header.Gname, header.Mode, header.ModTime.Unix())
		}
		body, err := io.ReadAll(files)
		if err != nil {
			t.Fatal(err)
		}
		if name := strings.TrimPrefix(header.Name, "tool_1/"); name != "" && string(body) != "body of "+name {
			t.Errorf("%s holds %q", header.Name, body)
		}
	}
	if want := []string{"tool_1/", "tool_1/LICENSE", "tool_1/README.md", "tool_1/tool"}; !slices.Equal(names, want) {
		t.Errorf("entries %q, want %q", names, want)
	}
}

// TestRefusals: a request that is incomplete, would leave the top directory,
// names an entry twice or a source that is not a regular file writes nothing.
func TestRefusals(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "file")
	if err := os.WriteFile(source, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "a.tar.gz")
	ok := "a=" + source
	base := func(extra ...string) []string {
		return append([]string{"-out", out, "-dir", "d", "-mtime", "0"}, extra...)
	}
	for name, args := range map[string][]string{
		"no arguments":       nil,
		"no out":             {"-dir", "d", "-mtime", "0", ok},
		"out is dot":         {"-out", ".", "-dir", "d", "-mtime", "0", ok},
		"out is dotdot":      {"-out", "..", "-dir", "d", "-mtime", "0", ok},
		"out is directory":   {"-out", dir, "-dir", "d", "-mtime", "0", ok},
		"no dir":             {"-out", out, "-mtime", "0", ok},
		"no mtime":           {"-out", out, "-dir", "d", ok},
		"negative mtime":     {"-out", out, "-dir", "d", "-mtime", "-1", ok},
		"no entry":           base(),
		"unknown flag":       base("-x", ok),
		"dir with a slash":   {"-out", out, "-dir", "a/b", "-mtime", "0", ok},
		"dir that climbs":    {"-out", out, "-dir", "..", "-mtime", "0", ok},
		"dir that is dot":    {"-out", out, "-dir", ".", "-mtime", "0", ok},
		"dir at the root":    {"-out", out, "-dir", "/", "-mtime", "0", ok},
		"dir with backslash": {"-out", out, "-dir", `a\b`, "-mtime", "0", ok},
		"entry without =":    base("a"),
		"entry without name": base("=" + source),
		"entry without src":  base("a="),
		"entry that climbs":  base("..=" + source),
		"entry with a slash": base("a/b=" + source),
		"duplicate entry":    base(ok, "b="+source, ok),
		"missing source":     base("a=" + filepath.Join(dir, "absent")),
		"source a directory": base("a=" + dir),
		"name too long":      base(strings.Repeat("n", 300) + "=" + source),
		"dir too long":       {"-out", out, "-dir", strings.Repeat("d", 300), "-mtime", "0", ok},
	} {
		var errs bytes.Buffer
		if code := status(args, &errs); code != 1 || !strings.HasPrefix(errs.String(), "mkarchive: ") {
			t.Errorf("%s: exit %d, %q", name, code, errs.String())
		}
		if _, err := os.Stat(out); !os.IsNotExist(err) {
			t.Fatalf("%s: wrote an archive", name)
		}
	}
	var errs bytes.Buffer
	if code := status([]string{"-out", filepath.Join(dir, "no", "such", "dir"), "-dir", "d", "-mtime", "0", ok}, &errs); code != 1 {
		t.Errorf("unwritable out: exit %d", code)
	}
}

type broken struct{}

func (broken) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestAFailureThatCannotBeReported(t *testing.T) {
	if code := status(nil, broken{}); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}

// TestIncompleteRequestsGetTheUsageLine: each missing argument is the usage
// refusal itself, and a time of zero is a time.
func TestIncompleteRequestsGetTheUsageLine(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "file")
	if err := os.WriteFile(source, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out, spec := filepath.Join(dir, "a.tar.gz"), "a="+source
	for name, args := range map[string][]string{
		"no out":         {"-dir", "d", "-mtime", "0", spec},
		"no mtime":       {"-out", out, "-dir", "d", spec},
		"negative mtime": {"-out", out, "-dir", "d", "-mtime", "-1", spec},
		"no entry":       {"-out", out, "-dir", "d", "-mtime", "0"},
	} {
		var errs bytes.Buffer
		if code := status(args, &errs); code != 1 || errs.String() != "mkarchive: "+usage+"\n" {
			t.Errorf("%s: exit %d, %q", name, code, errs.String())
		}
	}
	var errs bytes.Buffer
	if code := status([]string{"-out", out, "-dir", "d", "-mtime", "0", spec}, &errs); code != 0 {
		t.Fatalf("time zero: exit %d, %q", code, errs.String())
	}
}
