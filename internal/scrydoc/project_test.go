package scrydoc_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/scrydoc"
)

// casesDir is the vendored Scry cases.
func casesDir(tb testing.TB) string {
	tb.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		tb.Fatalf("cannot locate the test file")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "testdata", "scry")
}

// caseNames is every vendored case, and there are eight of them.
func caseNames(tb testing.TB) []string {
	tb.Helper()
	entries, err := os.ReadDir(casesDir(tb))
	if err != nil {
		tb.Fatalf("read the cases: %v", err)
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	if len(names) != 8 {
		tb.Fatalf("found %d vendored cases, want 8", len(names))
	}
	return names
}

func readFile(tb testing.TB, path string) []byte {
	tb.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		tb.Fatalf("read %s: %v", path, err)
	}
	return body
}

// canonical is the goldens' encoding: two-space indent, no HTML escaping, a
// trailing newline.
func canonical(tb testing.TB, value any) []byte {
	tb.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(value); err != nil {
		tb.Fatalf("encode: %v", err)
	}
	return buf.Bytes()
}

// decodeCase reads and decodes one vendored status document.
func decodeCase(tb testing.TB, name string) *scrydoc.Document {
	tb.Helper()
	doc, err := scrydoc.Decode(readFile(tb, filepath.Join(casesDir(tb), name, "status.json")))
	if err != nil {
		tb.Fatalf("%s: decode: %v", name, err)
	}
	return doc
}

// TestProjectMatchesTheVendoredGoldens: for every vendored case, the block is
// byte for byte what Scry's own mapping produced from the same document.
func TestProjectMatchesTheVendoredGoldens(t *testing.T) {
	for _, name := range caseNames(t) {
		t.Run(name, func(t *testing.T) {
			block := scrydoc.Project(decodeCase(t, name))
			want := readFile(t, filepath.Join(casesDir(t), name, "block.json"))
			if got := canonical(t, block); !bytes.Equal(got, want) {
				t.Errorf("block = %s, want %s", got, want)
			}
		})
	}
}

// TestProjectUnobservedIsTheMinimalShape: a cluster Scry could not observe has
// a severity of null and no counts, and a file Vigil could not use says only
// that nothing was observed.
func TestProjectUnobservedIsTheMinimalShape(t *testing.T) {
	block := scrydoc.Project(decodeCase(t, "unobserved-auth"))
	if block.Observed || block.Severity != nil || block.Counts != nil {
		t.Fatalf("unobserved block = %+v", block)
	}
	if got, want := canonical(t, block), readFile(t, filepath.Join(casesDir(t), "unobserved-auth", "block.json")); !bytes.Equal(got, want) {
		t.Errorf("unobserved block = %s, want %s", got, want)
	}

	minimal := canonical(t, scrydoc.Refused())
	if want := []byte("{\n  \"observed\": false\n}\n"); !bytes.Equal(minimal, want) {
		t.Errorf("refused block = %s, want %s", minimal, want)
	}
}

// TestProjectCounts: the four counts are the cluster's shape, and an absent
// member counts zero rather than guessing.
func TestProjectCounts(t *testing.T) {
	at := time.Date(2026, 11, 13, 20, 0, 0, 0, time.UTC)
	green, red := "GREEN", "RED"
	for name, tc := range map[string]struct {
		doc  scrydoc.Document
		want *scrydoc.Counts
	}{
		"both members": {scrydoc.Document{Observed: true, Severity: &green, GeneratedAt: at, Cluster: "lab",
			Nodes: &scrydoc.Nodes{Total: 2, Ready: 1}, Readyz: new(true)},
			&scrydoc.Counts{NodesTotal: 2, NodesReady: 1, ReadyzPass: 1}},
		"no readyz answer": {scrydoc.Document{Observed: true, Severity: &red, GeneratedAt: at, Cluster: "lab",
			Nodes: &scrydoc.Nodes{Total: 0, Ready: 0}},
			&scrydoc.Counts{}},
		"no nodes at all": {scrydoc.Document{Observed: true, Severity: &green, GeneratedAt: at, Cluster: "lab"},
			&scrydoc.Counts{}},
		"readyz failed": {scrydoc.Document{Observed: true, Severity: &red, GeneratedAt: at, Cluster: "lab", Readyz: new(false)},
			&scrydoc.Counts{ReadyzFail: 1}},
		"unobserved has no counts": {scrydoc.Document{GeneratedAt: at, Cluster: "lab"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			block := scrydoc.Project(&tc.doc)
			switch {
			case tc.want == nil && block.Counts != nil:
				t.Fatalf("counts = %+v, want none", block.Counts)
			case tc.want == nil:
			case block.Counts == nil:
				t.Fatalf("counts missing, want %+v", tc.want)
			case *block.Counts != *tc.want:
				t.Fatalf("counts = %+v, want %+v", *block.Counts, *tc.want)
			}
			if block.Observed != tc.doc.Observed || block.ClusterAlias != "lab" {
				t.Errorf("block = %+v", block)
			}
		})
	}
}

// TestProjectReasonsAreNeverNull: a document with no reasons writes [].
func TestProjectReasonsAreNeverNull(t *testing.T) {
	severity := "GREEN"
	block := scrydoc.Project(&scrydoc.Document{
		Observed: true, Severity: &severity, Cluster: "lab",
		GeneratedAt: time.Date(2026, 11, 13, 20, 0, 0, 0, time.UTC),
	})
	if !bytes.Contains(canonical(t, block), []byte(`"reasons": []`)) {
		t.Errorf("block = %s", canonical(t, block))
	}
}
