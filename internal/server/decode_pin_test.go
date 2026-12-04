package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// How many pushes are decoded at once is a promise in docs/semantics.md, and
// the listener's memory at the cap is sized by it. A change to either one
// without the other fails here.
func TestTheDocumentedDecodeLimitIsTheOneEnforced(t *testing.T) {
	if got := cap(NewTestimonyStore().decodes); maxDecodes != 2 || got != 2 {
		t.Fatalf("maxDecodes=%d, slots=%d, want 2", maxDecodes, got)
	}
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "semantics.md"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "At most two pushed documents are decoded at once"; !strings.Contains(string(doc), want) {
		t.Fatalf("docs/semantics.md no longer says %q", want)
	}
}
