package schematest_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// recordedDigest is every schema_sha256 line of a SOURCE file.
var recordedDigest = regexp.MustCompile(`(?m)^schema_sha256:(.*)$`)

// TestVendoredSimplexSchemaDigest: the vendored schema has the digest its
// SOURCE records, so an edit to the copy fails here without a network.
// scripts/check-vendor.sh compares the same files with upstream.
func TestVendoredSimplexSchemaDigest(t *testing.T) {
	root := repoRoot(t)
	source, err := os.ReadFile(filepath.Join(root, "testdata", "simplex", "SOURCE"))
	if err != nil {
		t.Fatalf("read SOURCE: %v", err)
	}
	recorded := recordedDigest.FindAllSubmatch(source, -1)
	if len(recorded) != 1 {
		t.Fatalf("SOURCE records schema_sha256 %d times, want once", len(recorded))
	}
	schema, err := os.ReadFile(filepath.Join(root, "schema", "simplex.probe.v0.schema.json"))
	if err != nil {
		t.Fatalf("read the vendored schema: %v", err)
	}
	sum := sha256.Sum256(schema)
	if got, want := hex.EncodeToString(sum[:]), strings.TrimSpace(string(recorded[0][1])); got != want {
		t.Fatalf("the vendored schema has sha256 %s, SOURCE records %q", got, want)
	}
}

// TestVendoredAugurDigests: every file the Augur SOURCE lists has the sha256 it
// records, so an edit to a copy fails here without a network.
// scripts/check-vendor.sh compares the same files with upstream and pins the
// exact file set.
func TestVendoredAugurDigests(t *testing.T) {
	root := repoRoot(t)
	source, err := os.ReadFile(filepath.Join(root, "testdata", "augur", "SOURCE"))
	if err != nil {
		t.Fatalf("read SOURCE: %v", err)
	}
	listed := 0
	for _, line := range strings.Split(string(source), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 4 || fields[0] != "-" {
			continue
		}
		listed++
		local, want := fields[1], fields[2]
		got, err := digestOf(filepath.Join(root, filepath.FromSlash(local)))
		if err != nil {
			t.Errorf("%s: %v", local, err)
			continue
		}
		if got != want {
			t.Errorf("%s has sha256 %s, SOURCE records %s", local, got, want)
		}
	}
	if listed < 3 {
		t.Fatalf("SOURCE lists %d files, want the two schemas and the cases", listed)
	}
}

// TestVendoredScryDigests: every file the Scry SOURCE lists has the sha256 it
// records, so an edit to a copy fails here without a network.
// scripts/check-vendor.sh compares the same files with upstream and pins the
// exact file set.
func TestVendoredScryDigests(t *testing.T) {
	root := repoRoot(t)
	source, err := os.ReadFile(filepath.Join(root, "testdata", "scry", "SOURCE"))
	if err != nil {
		t.Fatalf("read SOURCE: %v", err)
	}
	listed := 0
	for _, line := range strings.Split(string(source), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 4 || fields[0] != "-" {
			continue
		}
		listed++
		local, want := fields[1], fields[2]
		got, err := digestOf(filepath.Join(root, filepath.FromSlash(local)))
		if err != nil {
			t.Errorf("%s: %v", local, err)
			continue
		}
		if got != want {
			t.Errorf("%s has sha256 %s, SOURCE records %s", local, got, want)
		}
	}
	if listed != 17 {
		t.Fatalf("SOURCE lists %d files, want the schema and sixteen case files", listed)
	}
}

// digestOf is a file's sha256, in the form a SOURCE line records.
func digestOf(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
