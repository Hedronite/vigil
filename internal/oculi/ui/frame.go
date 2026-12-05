package ui

import (
	"strconv"
	"strings"

	"github.com/Hedronite/vigil/internal/oculi/feed"
)

// The smallest screen the panels are drawn on.
const (
	MinWidth  = 80
	MinHeight = 24
)

// Screen is what a frame is drawn for.
type Screen struct {
	// Width and Height are the terminal's cells. Zero for both draws every row
	// at full length, as the one-shot frame does.
	Width, Height int
	// Focus is the panel that gets room first.
	Focus int
	// Help shows the keys in place of the panels.
	Help bool
	// Color adds colour to words that already say the same.
	Color bool
}

func (s Screen) whole() bool { return s.Width == 0 && s.Height == 0 }

const footer = "q quit  r refresh  tab focus  ? help"

var help = []line{
	text("KEYS"),
	text("  q      quit"),
	text("  r      fetch now, at most once every 10s"),
	text("  tab    give the next panel the room"),
	text("  ?      close this help"),
}

// Frame draws one snapshot.
func Frame(snap feed.Snapshot, s Screen) string {
	if !s.whole() && (s.Width < MinWidth || s.Height < MinHeight) {
		return text("oculi: "+strconv.Itoa(s.Width)+"x"+strconv.Itoa(s.Height)+" is too small, needs "+
			strconv.Itoa(MinWidth)+"x"+strconv.Itoa(MinHeight)).draw(s.Width, false)
	}
	lines := header(snap)
	switch {
	case s.whole():
		lines = append(lines, every(panels(snap))...)
	case s.Help:
		lines = append(append(lines, text("")), help...)
		lines = append(lines, text(""), text(footer))
	default:
		lines = append(lines, fitted(panels(snap), s.Focus, s.Height-len(lines)-1)...)
		lines = append(lines, text(footer))
	}
	if snap.Summary.Stale {
		mute(lines)
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.draw(s.Width, s.Color)
	}
	return strings.Join(out, "\n")
}

// mute takes the colour from everything but the STALE banner, so no old
// colour reads as a current one.
func mute(lines []line) {
	for _, l := range lines {
		for i := range l {
			if l[i].tone != alarm {
				l[i].tone = plain
			}
		}
	}
}

// header is the overall label, the times, and what went wrong if anything did.
func header(snap feed.Snapshot) []line {
	out := []line{overallLine(snap), timesLine(snap)}
	if f := snap.Summary.Failure; f != nil {
		kept := ""
		if snap.Summary.Value != nil {
			kept = ", showing the last good answer"
		}
		out = append(out, line{{"fetch failed: " + f.String(), alarm}, {text: kept}})
	}
	return append(out, driftLines(snap.Summary.Value)...)
}

func overallLine(snap feed.Snapshot) line {
	head := text("OCULI  overall: ")
	doc := snap.Summary.Value
	if doc == nil {
		return join(head, text("NO DATA"))
	}
	switch {
	case snap.Summary.Stale:
		return join(head, line{{"STALE, no good answer for " + duration(snap.Summary.Age), alarm}})
	case doc.Overall == nil:
		head = join(head, text("NONE (no authority readable)"))
	default:
		head = join(head, line{{*doc.Overall, severityTone(*doc.Overall)}})
	}
	if v := doc.Vantage; v != nil {
		head = join(head, text("   vantage "+v.ID+": "+v.Status))
	}
	return head
}

func timesLine(snap feed.Snapshot) line {
	var parts []string
	if doc := snap.Summary.Value; doc != nil {
		parts = append(parts, "generated "+doc.GeneratedAt,
			"fetched "+clockTime(snap.Summary.At)+", "+duration(snap.Summary.Age)+" ago")
	} else {
		parts = append(parts, "fetched: never")
	}
	if snap.Fetching {
		parts = append(parts, "fetching")
	}
	return text(strings.Join(parts, "   "))
}

// driftLines says when a witness is on another declaration than Vigil's.
func driftLines(doc *feed.Document) []line {
	if doc == nil || doc.DeclarationDrift == nil || !doc.DeclarationDrift.Drifted {
		return nil
	}
	d := doc.DeclarationDrift
	var others []string
	for _, group := range d.ByDeclaration {
		if d.Reference == nil || group.Declaration != *d.Reference {
			others = append(others, group.Subjects...)
		}
	}
	said := "declaration drift: " + strings.Join(others, " ") + " on another declaration"
	if d.InGrace {
		said += " (in grace)"
	}
	return []line{{{said, yellow}}}
}
