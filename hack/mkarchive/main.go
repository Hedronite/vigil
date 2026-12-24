// Command mkarchive writes a deterministic .tar.gz: the same inputs and the
// same Go toolchain give the same bytes on every machine.
//
// It exists because tar(1) differs between macOS and Linux, and a release must
// be reproducible from either. Standard library only.
//
//	mkarchive -out FILE -dir NAME -mtime UNIX [-exec NAME]... NAME=SRC...
//
// Every entry lands under the top directory NAME/. Entries are sorted by name,
// carry uid and gid 0 with empty user and group names and the given time, and
// have mode 0644, or 0755 for a name given with -exec. The gzip header has no
// file name and no time.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const usage = "usage: mkarchive -out FILE -dir NAME -mtime UNIX [-exec NAME] NAME=SRC (one or more)"

func main() { os.Exit(status(os.Args[1:], os.Stderr)) }

// status runs the command and reports a failure on errs.
func status(args []string, errs io.Writer) int {
	err := run(args)
	if err == nil {
		return 0
	}
	if _, printErr := fmt.Fprintf(errs, "mkarchive: %v\n", err); printErr != nil {
		return 2
	}
	return 1
}

// archive is what one invocation asks for.
type archive struct {
	out, dir string
	when     time.Time
	entries  []entry
}

type entry struct {
	name, source string
	mode         int64
}

func run(args []string) error {
	asked, err := parse(args)
	if err != nil {
		return err
	}
	body, err := pack(asked)
	if err != nil {
		return err
	}
	cleaned := filepath.Clean(asked.out)
	base := filepath.Base(cleaned)
	if base == "" || base == "." || base == ".." {
		return errors.New("write the archive: invalid output name")
	}
	root, err := os.OpenRoot(filepath.Dir(cleaned))
	if err != nil {
		return fmt.Errorf("write the archive: %w", err)
	}
	writeErr := root.WriteFile(base, body, 0o644)
	closeErr := root.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return fmt.Errorf("write the archive: %w", err)
	}
	return nil
}

func parse(args []string) (archive, error) {
	flags := flag.NewFlagSet("mkarchive", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	out := flags.String("out", "", "archive file to write")
	dir := flags.String("dir", "", "top-level directory inside the archive")
	mtime := flags.Int64("mtime", -1, "time of every entry, in Unix seconds")
	var executables []string
	flags.Func("exec", "entry name that gets mode 0755 (repeatable)", func(name string) error {
		executables = append(executables, name)
		return nil
	})
	if err := flags.Parse(args); err != nil {
		return archive{}, fmt.Errorf("%s: %w", usage, err)
	}
	if *out == "" || *mtime < 0 || flags.NArg() == 0 {
		return archive{}, errors.New(usage)
	}
	if !plain(*dir) {
		return archive{}, errors.New("-dir must be a single path element")
	}
	entries, err := entriesOf(flags.Args(), executables)
	if err != nil {
		return archive{}, err
	}
	return archive{out: *out, dir: *dir, when: time.Unix(*mtime, 0).UTC(), entries: entries}, nil
}

// plain says whether name is one path element that stays where it is put.
func plain(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.Contains(name, "\\") && path.Base(name) == name && name != "/"
}

// entriesOf reads NAME=SRC arguments into entries sorted by name.
func entriesOf(specs, executables []string) ([]entry, error) {
	entries := make([]entry, 0, len(specs))
	for _, spec := range specs {
		name, source, found := strings.Cut(spec, "=")
		if !found || !plain(name) || source == "" {
			return nil, fmt.Errorf("bad entry %q: want NAME=SRC with a plain NAME", spec)
		}
		mode := int64(0o644)
		if slices.Contains(executables, name) {
			mode = 0o755
		}
		entries = append(entries, entry{name: name, source: source, mode: mode})
	}
	slices.SortFunc(entries, func(a, b entry) int { return strings.Compare(a.name, b.name) })
	for i := 1; i < len(entries); i++ {
		if entries[i].name == entries[i-1].name {
			return nil, fmt.Errorf("duplicate entry %q", entries[i].name)
		}
	}
	return entries, nil
}

// pack builds the whole archive in memory, so a failure leaves no partial file.
func pack(asked archive) ([]byte, error) {
	var compressed bytes.Buffer
	// A zero gzip header: no name, no comment, no time.
	zipped, err := gzip.NewWriterLevel(&compressed, gzip.BestCompression)
	if err != nil {
		return nil, fmt.Errorf("compress: %w", err)
	}
	files := tar.NewWriter(zipped)
	top := &tar.Header{Typeflag: tar.TypeDir, Name: asked.dir + "/", Mode: 0o755, ModTime: asked.when, Format: tar.FormatUSTAR}
	if err := files.WriteHeader(top); err != nil {
		return nil, fmt.Errorf("write %s: %w", top.Name, err)
	}
	for _, e := range asked.entries {
		if err := add(files, asked, e); err != nil {
			return nil, err
		}
	}
	if err := errors.Join(files.Close(), zipped.Close()); err != nil {
		return nil, fmt.Errorf("finish the archive: %w", err)
	}
	return compressed.Bytes(), nil
}

// add writes one regular file under the top directory.
func add(files *tar.Writer, asked archive, e entry) error {
	body, err := regular(e.source)
	if err != nil {
		return err
	}
	header := &tar.Header{
		Typeflag: tar.TypeReg, Name: asked.dir + "/" + e.name, Size: int64(len(body)), Mode: e.mode,
		ModTime: asked.when, Format: tar.FormatUSTAR,
	}
	if err := files.WriteHeader(header); err != nil {
		return fmt.Errorf("write %s: %w", header.Name, err)
	}
	if _, err := files.Write(body); err != nil {
		return fmt.Errorf("write %s: %w", header.Name, err)
	}
	return nil
}

// regular reads a source that is a regular file.
func regular(source string) ([]byte, error) {
	info, err := os.Stat(source)
	if err != nil {
		return nil, fmt.Errorf("read an entry: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", source)
	}
	body, err := os.ReadFile(source)
	if err != nil {
		return nil, fmt.Errorf("read an entry: %w", err)
	}
	return body, nil
}
