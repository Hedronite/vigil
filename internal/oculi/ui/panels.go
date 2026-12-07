package ui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/oculi/feed"
	"github.com/Hedronite/vigil/internal/reasons"
	"github.com/Hedronite/vigil/internal/signals"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

// panel is one titled list. A list with nothing in it says why in empty.
type panel struct {
	title string
	note  string
	rows  []line
	empty string
}

// severityTone colours a severity word.
func severityTone(severity string) tone {
	switch severity {
	case exitcode.SeverityGreen:
		return green
	case exitcode.SeverityYellow:
		return yellow
	case exitcode.SeverityRed:
		return red
	}
	return plain
}

func stateTone(state string) tone {
	if state == reasons.StateOK {
		return plain
	}
	return yellow
}

// panels are the lists a snapshot has, in the order they are drawn. The alerts
// and the disk lists are there only when the summary carries their block.
func panels(snap feed.Snapshot) []panel {
	doc := snap.Summary.Value
	if doc == nil {
		doc = &feed.Document{}
	}
	held := snap.Summary.Age
	out := []panel{verdictPanel(doc, held)}
	if a := doc.Augur; a != nil && len(a.Alerts)+a.Omitted > 0 {
		out = append(out, alertPanel(a))
	}
	out = append(out, hostPanel(doc), sourcePanel(doc, held))
	if doc.Cubit != nil {
		out = append(out, cubitPanel(doc, held))
	}
	out = append(out, signalPanel(snap.Signals))
	if snap.Summary.Value == nil {
		for i := range out[:len(out)-1] {
			out[i].empty = "no data"
		}
	}
	return out
}

// ageColumn is a row's age, in the colour of a warning when it has none to
// give because the clocks disagree.
func ageColumn(said string) line {
	t := plain
	if said == skewed {
		t = yellow
	}
	return pad(said, 12, t)
}

func verdictPanel(doc *feed.Document, held time.Duration) panel {
	p := panel{title: "VERDICTS", empty: "none"}
	for _, v := range doc.Verdicts {
		severity := "-"
		if v.Severity != nil {
			severity = *v.Severity
		}
		p.rows = append(p.rows, join(
			pad(v.Source, 9, plain), pad(v.State, 12, stateTone(v.State)), pad(severity, 7, severityTone(severity)),
			ageColumn(age(doc.GeneratedAt, v.ObservedAt, held)), text(strings.Join(v.Reasons, " "))))
	}
	return p
}

// alertPanel lists the raising alerts in the block's order, which is RED first.
func alertPanel(a *augurdoc.Block) panel {
	p := panel{title: "ALERTS", empty: "none carried"}
	if a.Omitted > 0 {
		p.note = strconv.Itoa(a.Omitted) + " more not carried"
	}
	for _, alert := range a.Alerts {
		name := alert.Name
		if alert.Target != "" {
			name += " (" + alert.Target + ")"
		}
		p.rows = append(p.rows, join(
			pad(alert.Severity, 7, severityTone(alert.Severity)), pad(alert.Host, 10, plain),
			pad(name, 24, plain), text("since "+since(alert.StartsAt))))
	}
	return p
}

// since is a published time as the time of day, or as published.
func since(published string) string {
	t, err := time.Parse(time.RFC3339Nano, published)
	if err != nil {
		return published
	}
	return clockTime(t)
}

// worst orders RED before YELLOW before GREEN, so what a short list leaves out
// is the least of it.
func worst(severity string) int { return -slices.Index(exitcode.Severities, severity) }

func hostPanel(doc *feed.Document) panel {
	p := panel{title: "HOSTS", empty: "none reported"}
	hosts := slices.Clone(doc.Hosts)
	slices.SortStableFunc(hosts, func(a, b simplexdoc.Host) int { return cmp.Compare(worst(a.Severity), worst(b.Severity)) })
	for _, h := range hosts {
		p.rows = append(p.rows, join(
			pad(h.ID, 14, plain), pad(h.Severity, 7, severityTone(h.Severity)), text(strings.Join(h.Reasons, " "))))
	}
	return p
}

// attention orders unavailable before stale before ok.
func attention(state string) int {
	return slices.Index([]string{reasons.StateUnavailable, reasons.StateStale, reasons.StateOK}, state)
}

func sourcePanel(doc *feed.Document, held time.Duration) panel {
	p := panel{title: "SOURCES", empty: "none reported"}
	rows := slices.Clone(doc.Sources)
	slices.SortStableFunc(rows, func(a, b summary.Source) int { return cmp.Compare(attention(a.State), attention(b.State)) })
	for _, s := range rows {
		name := s.ID
		if s.Host != "" {
			name += "/" + s.Host
		}
		detail := ""
		if s.DetailCode != nil {
			detail = *s.DetailCode
		}
		p.rows = append(p.rows, join(
			pad(name, 20, plain), pad(s.Kind, 9, plain), pad(s.State, 12, stateTone(s.State)),
			ageColumn(age(doc.GeneratedAt, s.ObservedAt, held)), text(detail)))
	}
	return p
}

// staleHosts are the Cubit hosts sources[] calls stale. The disk block carries
// no mark of its own, and a stale host keeps its last figures there.
func staleHosts(doc *feed.Document) []string {
	var out []string
	for _, s := range doc.Sources {
		if s.Kind == cubitdoc.Source && s.State == reasons.StateStale {
			out = append(out, s.Host)
		}
	}
	return out
}

// disk is one line of the disk list; rank puts what is not a current figure
// first.
type disk struct {
	rank int
	line line
}

func cubitPanel(doc *feed.Document, held time.Duration) panel {
	p := panel{title: "CUBIT DISK", note: "never colours overall", empty: "no hosts"}
	stale := staleHosts(doc)
	var rows []disk
	for _, h := range doc.Cubit.Hosts {
		rows = append(rows, diskRows(h, slices.Contains(stale, h.Host), age(doc.GeneratedAt, published(h.GeneratedAt), held))...)
	}
	slices.SortStableFunc(rows, func(a, b disk) int { return cmp.Compare(a.rank, b.rank) })
	for _, r := range rows {
		p.rows = append(p.rows, r.line)
	}
	return p
}

func published(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// diskRows is one line for each root of a host, or one saying it was not
// observed.
func diskRows(h cubitdoc.Host, stale bool, aged string) []disk {
	row := func(rank int, root, bytes, status string) disk {
		t := plain
		if rank == 0 {
			t = yellow
		}
		return disk{rank, join(pad(h.Host, 14, plain), pad(root, 16, plain), pad(bytes, 11, plain), ageColumn(aged), line{{status, t}})}
	}
	if !h.Observed {
		return []disk{row(0, "-", "-", "not observed")}
	}
	out := make([]disk, 0, len(h.Disk.Roots))
	for _, r := range h.Disk.Roots {
		status, rank := rootStatus(r, stale)
		out = append(out, row(rank, r.Alias, size(r.Bytes), status))
	}
	return out
}

// rootStatus says what a root's figure is worth. A stale host's figures are
// old whatever the scan said, and a failed or partial scan stays named.
func rootStatus(r cubitdoc.BlockRoot, stale bool) (string, int) {
	scan := "ok"
	switch {
	case !r.Success:
		scan = "failed"
	case r.Partial:
		scan = "partial"
	}
	switch {
	case !stale && scan == "ok":
		return scan, 1
	case !stale:
		return scan, 0
	case scan == "ok":
		return "stale", 0
	}
	return "stale, " + scan, 0
}

// signalPanel lists the signals newest first. The list has its own age and
// its own failure: signals never colour anything.
func signalPanel(part feed.Part[[]signals.Document]) panel {
	p := panel{title: "SIGNALS", empty: "no signals", note: signalNote(part)}
	if part.At.IsZero() {
		p.empty = "no data"
	}
	for _, s := range part.Value {
		p.rows = append(p.rows, join(
			pad(since(s.CreatedAt), 10, plain), pad(s.Severity, 7, plain), pad(s.Source, 12, plain),
			pad(s.Kind, 18, plain), text(s.Note)))
	}
	return p
}

func signalNote(part feed.Part[[]signals.Document]) string {
	// STALE comes first: a long note loses words from its end.
	var notes []string
	if part.Stale {
		notes = append(notes, "STALE")
	}
	if part.Failure != nil {
		notes = append(notes, "failed: "+part.Failure.String())
		if !part.At.IsZero() {
			notes = append(notes, "list from "+duration(part.Age)+" ago")
		}
	}
	return strings.Join(notes, ", ")
}
