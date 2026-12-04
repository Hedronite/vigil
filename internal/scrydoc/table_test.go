package scrydoc

import "testing"

// TestTheReasonCapHoldsScrysTable: Scry lists each code once, so the cap must
// be at least the table. A re-vendored schema that adds a code fails here.
func TestTheReasonCapHoldsScrysTable(t *testing.T) {
	if len(reasonCodes) != MaxReasons {
		t.Fatalf("the table holds %d codes and the cap is %d", len(reasonCodes), MaxReasons)
	}
}
