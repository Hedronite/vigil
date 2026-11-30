package augurdoc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// TestReasonCodesMatchTheSchema keeps the decoder's closed enum and the vendored
// schema's enum the same list. A code the schema carries and the decoder refuses
// would make a valid verdict unavailable; a code the decoder carries and the
// schema refuses would let through a document the pinned contract does not
// admit.
func TestReasonCodesMatchTheSchema(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the test file")
	}
	path := filepath.Join(filepath.Dir(file), "..", "..", "schema", "augur.verdict.v0.schema.json")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the schema: %v", err)
	}
	var doc struct {
		Defs struct {
			Reason struct {
				Enum []string `json:"enum"`
			} `json:"reason"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("decode the schema: %v", err)
	}
	want := slices.Clone(doc.Defs.Reason.Enum)
	got := slices.Clone(reasonCodes)
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("reason codes = %v, want the schema's %v", got, want)
	}
}
