package scrydoc_test

import (
	"testing"

	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/scrydoc"
)

// reasonList is n copies of one valid code.
func reasonList(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = "node_not_ready"
	}
	return out
}

// TestReasonsAreCapped: a document may carry as many reason codes as Scry's
// table holds and not one more.
func TestReasonsAreCapped(t *testing.T) {
	doc, err := scrydoc.Decode(mutated(t, edit{"reasons", reasonList(scrydoc.MaxReasons)}))
	if err != nil {
		t.Fatalf("at the cap: %v", err)
	}
	if got := len(scrydoc.Project(doc).Reasons); got != scrydoc.MaxReasons {
		t.Fatalf("%d reasons in the block, want %d", got, scrydoc.MaxReasons)
	}
	_, err = scrydoc.Decode(mutated(t, edit{"reasons", reasonList(scrydoc.MaxReasons + 1)}))
	wantUnavailable(t, err, reasons.SourceUnavailable)
}
