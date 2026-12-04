package server

import (
	"strconv"
	"testing"
	"time"
)

// TestSightingsHoldOneEntryPerKey: a file authority whose document changes on
// every write does not grow the serve memory.
func TestSightingsHoldOneEntryPerKey(t *testing.T) {
	st := NewState()
	start := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	keys := []string{"simplex", "augur", "scry", "cubit/lab"}
	for i := range 500 {
		at := start.Add(time.Duration(i) * time.Second)
		for _, key := range keys {
			st.ReceivedAt(key, at, []byte(strconv.Itoa(i)), at)
		}
	}
	if n := len(st.sightings); n != len(keys) {
		t.Fatalf("%d sightings for %d keys", n, len(keys))
	}
	last := start.Add(499 * time.Second)
	if got := st.ReceivedAt("simplex", last, []byte("499"), last.Add(time.Hour)); !got.Equal(last) {
		t.Fatalf("the held sighting moved to %v", got)
	}
}

// TestASightingIsPerDocumentIdentity: another generated_at with the same bytes
// is another document, and so is the same time with other bytes.
func TestASightingIsPerDocumentIdentity(t *testing.T) {
	st := NewState()
	at := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	st.ReceivedAt("simplex", at, []byte("a"), at)
	later := at.Add(time.Minute)
	if got := st.ReceivedAt("simplex", at.Add(time.Second), []byte("a"), later); !got.Equal(later) {
		t.Fatalf("another generated_at kept %v", got)
	}
	latest := later.Add(time.Minute)
	if got := st.ReceivedAt("simplex", at.Add(time.Second), []byte("b"), latest); !got.Equal(latest) {
		t.Fatalf("other bytes kept %v", got)
	}
}
