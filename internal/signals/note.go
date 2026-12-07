package signals

import (
	"unicode"
	"unicode/utf8"
)

// NoteOK reports whether note satisfies the byte and character refusals (#2, #6).
func NoteOK(note string) bool {
	if len(note) > MaxNoteBytes {
		return false
	}
	if !utf8.ValidString(note) {
		return false
	}
	for _, r := range note {
		if forbiddenRune(r) {
			return false
		}
	}
	return true
}

func forbiddenRune(r rune) bool {
	if r < 0x20 || r == 0x7f {
		return true
	}
	if r >= 0x80 && r <= 0x9f {
		return true
	}
	// Format characters draw nothing and reorder what they sit among; a
	// byte-order mark is refused as well, even where it is not Cf.
	if unicode.Is(unicode.Cf, r) || r == '\uFEFF' {
		return true
	}
	return r == '\u2028' || r == '\u2029'
}
