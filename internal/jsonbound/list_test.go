package jsonbound

import (
	"slices"
	"testing"
)

// TestListCollectsInPieces: values go into pieces that double up to the bound,
// each filled before the next is made, so nothing is copied before the join.
func TestListCollectsInPieces(t *testing.T) {
	var l list[int]
	if got := l.join(); got == nil || len(got) != 0 {
		t.Fatalf("empty join = %#v", got)
	}
	const total = 3*chunk + 7
	want := make([]int, total)
	for i := range want {
		want[i] = i
		l.add(i)
	}
	size := 4
	for i, piece := range l.full {
		if len(piece) != size || cap(piece) != size {
			t.Fatalf("piece %d holds %d of %d, want %d", i, len(piece), cap(piece), size)
		}
		size = min(2*size, chunk)
	}
	if cap(l.last) != chunk {
		t.Fatalf("last piece %d", cap(l.last))
	}
	if got := l.join(); !slices.Equal(got, want) {
		t.Fatalf("join holds %d values out of order", len(got))
	}
}
