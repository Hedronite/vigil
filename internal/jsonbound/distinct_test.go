package jsonbound

import (
	"slices"
	"strconv"
	"testing"
)

// TestDistinctIsExactWhenHashesMeet: with every hash alike, different strings
// are all kept and a repeat is still refused, in an early piece or the last.
func TestDistinctIsExactWhenHashesMeet(t *testing.T) {
	d := newDistinct(func(string) uint64 { return 7 })
	var want []string
	for i := range chunk + 10 {
		value := strconv.Itoa(i)
		want = append(want, value)
		if !d.add(value) {
			t.Fatalf("%s: refused", value)
		}
	}
	for _, repeat := range []string{"0", strconv.Itoa(chunk + 9)} {
		if d.add(repeat) {
			t.Errorf("%s: kept twice", repeat)
		}
	}
	if got := d.held.join(); !slices.Equal(got, want) {
		t.Fatalf("%d strings, want %d", len(got), len(want))
	}
}
