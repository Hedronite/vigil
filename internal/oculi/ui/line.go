package ui

import (
	"fmt"
	"image/color"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
)

// tone is the colour a word may take. The word says the same without it.
type tone int

const (
	plain tone = iota
	green
	yellow
	red
	alarm
)

// colours are the terminal's own sixteen, so its theme decides the shade.
var colours = map[tone]color.Color{
	green:  lipgloss.Color("2"),
	yellow: lipgloss.Color("3"),
	red:    lipgloss.Color("1"),
	alarm:  lipgloss.Color("5"),
}

// span is a piece of a line in one tone.
type span struct {
	text string
	tone tone
}

// line is one line of the screen.
type line []span

func text(s string) line { return line{{text: s}} }

// pad is a column: the word in its tone, then spaces up to width, at least one.
// The width counted is of the word as it will be written.
func pad(s string, width int, t tone) line {
	s = written(s)
	return line{{s, t}, {text: strings.Repeat(" ", max(1, width-lipgloss.Width(s)))}}
}

// written is a string as the screen shows it. A format character draws nothing
// itself and changes how the rest reads, so each is spelled out as <U+XXXX>:
// the reader sees that it is there and the terminal does not act on it.
func written(s string) string {
	if strings.IndexFunc(s, isFormat) < 0 {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if isFormat(r) {
			fmt.Fprintf(&b, "<U+%04X>", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isFormat(r rune) bool { return unicode.Is(unicode.Cf, r) }

func join(parts ...line) line {
	var out line
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func (l line) plain() string {
	var b strings.Builder
	for _, s := range l {
		b.WriteString(s.text)
	}
	return b.String()
}

const ellipsis = "…"

// draw is the line at most width cells wide, zero for no limit. A line that
// does not fit loses whole words from its end and says so.
func (l line) draw(width int, colour bool) string {
	// Every line on the screen and in the one-shot frame passes here, so this
	// is where each span is written out, before anything is measured.
	spans := make(line, len(l))
	for i, s := range l {
		spans[i] = span{written(s.text), s.tone}
	}
	l = spans
	full := strings.TrimRight(l.plain(), " ")
	keep, tail := len(full), ""
	if width > 0 && lipgloss.Width(full) > width {
		keep, tail = wordsWithin(full, width-2), " "+ellipsis
	}
	var b strings.Builder
	for _, s := range l {
		part := s.text[:min(len(s.text), keep)]
		keep -= len(part)
		if colour && s.tone != plain && part != "" {
			part = lipgloss.NewStyle().Foreground(colours[s.tone]).Render(part)
		}
		b.WriteString(part)
	}
	return b.String() + tail
}

// wordsWithin is how many bytes of s, ending where a word ends, fit in width
// cells. Each stretch up to the next word's end is measured once, so a long
// line costs what its length does.
func wordsWithin(s string, width int) int {
	best, used := 0, 0
	for i := 1; i < len(s); i++ {
		if s[i] != ' ' || s[i-1] == ' ' {
			continue
		}
		used += lipgloss.Width(s[best:i])
		if used > width {
			break
		}
		best = i
	}
	return best
}
