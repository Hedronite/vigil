package signals

import (
	"strings"
	"testing"
	"unicode"
)

func TestNoteByteLimits(t *testing.T) {
	if !NoteOK(" ") {
		t.Fatal("space should be allowed")
	}
	if !NoteOK(strings.Repeat("a", 280)) {
		t.Fatal("280 ASCII should be accepted")
	}
	if NoteOK(strings.Repeat("a", 281)) {
		t.Fatal("281 ASCII should be refused")
	}
	twoByte := strings.Repeat("\u00e9", 140)
	if len(twoByte) != 280 {
		t.Fatalf("fixture len = %d, want 280 bytes", len(twoByte))
	}
	if !NoteOK(twoByte) {
		t.Fatal("140 two-byte runes (280 bytes) should be accepted")
	}
	tooMany := strings.Repeat("\u00e9", 141)
	if len(tooMany) != 282 {
		t.Fatalf("fixture len = %d, want 282 bytes", len(tooMany))
	}
	if NoteOK(tooMany) {
		t.Fatal("141 two-byte runes should be refused")
	}
}

func TestNoteRefusals(t *testing.T) {
	bad := map[string]rune{
		"C0 below 0x20":          0x1f,
		"DEL":                    0x7f,
		"C1 high bound":          0x9f,
		"zero-width space":       0x200b,
		"left-to-right mark":     0x200e,
		"right-to-left override": 0x202e,
		"word joiner":            0x2060,
		"line separator":         0x2028,
		"paragraph separator":    0x2029,
		"byte-order mark":        0xfeff,
	}
	for name, r := range bad {
		t.Run(name, func(t *testing.T) {
			if NoteOK("a" + string(r) + "b") {
				t.Fatalf("%U should be refused", r)
			}
		})
	}
}

// TestNoteC1Boundaries pins both comparisons on the C1 control range and the
// printable bounds beside them: 0x80 and 0x9f are refused, 0x7f is DEL, and
// 0xa0 is the first code after C1, not part of it.
func TestNoteC1Boundaries(t *testing.T) {
	cases := []struct {
		name string
		r    rune
		ok   bool
	}{
		{"unit separator 0x1f", 0x1f, false},
		{"space 0x20", 0x20, true},
		{"tilde 0x7e", 0x7e, true},
		{"DEL 0x7f", 0x7f, false},
		{"C1 low bound 0x80", 0x80, false},
		{"C1 high bound 0x9f", 0x9f, false},
		{"no-break space 0xa0", 0xa0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NoteOK(string(tc.r)); got != tc.ok {
				t.Fatalf("NoteOK(%U) = %v, want %v", tc.r, got, tc.ok)
			}
		})
	}
}

// FuzzNoteRefusesFormatRunes: an accepted note never carries a format character
// or a byte-order mark, whatever else it holds.
func FuzzNoteRefusesFormatRunes(f *testing.F) {
	f.Add("note")
	f.Add("a\u202eb")
	f.Add("a\u200bb")
	f.Add("a\ufeffb")
	f.Fuzz(func(t *testing.T, note string) {
		if len(note) > MaxNoteBytes || !NoteOK(note) {
			return
		}
		for _, r := range note {
			if unicode.Is(unicode.Cf, r) || r == '\uFEFF' {
				t.Fatalf("accepted note holds %U", r)
			}
		}
	})
}
