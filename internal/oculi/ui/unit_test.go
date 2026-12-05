package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/Hedronite/vigil/internal/cubitdoc"
	"github.com/Hedronite/vigil/internal/oculi/feed"
	"github.com/Hedronite/vigil/internal/signals"
	"github.com/Hedronite/vigil/internal/summary"
)

func TestALineLosesWholeWords(t *testing.T) {
	l := line{{text: "    "}, {"YELLOW", yellow}, {text: "  alpha beta"}}
	full := "    YELLOW  alpha beta"
	for width, want := range map[int]string{
		0:  full,
		22: full,
		21: "    YELLOW  alpha …",
		19: "    YELLOW  alpha …",
		18: "    YELLOW …",
		12: "    YELLOW …",
		11: " …",
		3:  " …",
	} {
		if got := l.draw(width, false); got != want {
			t.Errorf("width %d: %q, want %q", width, got, want)
		}
		if got := ansi.Strip(l.draw(width, true)); got != want {
			t.Errorf("width %d in colour: %q, want %q", width, got, want)
		}
	}
	if got := (line{{text: "trailing   "}}).draw(0, false); got != "trailing" {
		t.Errorf("spaces at the end are kept: %q", got)
	}
	if got := (line{{text: "漢字漢字 漢字"}}).draw(11, false); got != "漢字漢字 …" {
		t.Errorf("wide cells: %q", got)
	}
}

func TestColourIsOnlyOnTheWord(t *testing.T) {
	l := line{{text: "a "}, {"RED", red}, {"", green}, {text: " b"}}
	got := l.draw(0, true)
	if !strings.HasPrefix(got, "a \x1b[31mRED\x1b[") || !strings.HasSuffix(got, " b") || strings.Count(got, "\x1b") != 2 {
		t.Errorf("drawn = %q", got)
	}
}

func TestDurationsAndSizes(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0s", 59*time.Second + 999*time.Millisecond: "59s", time.Minute: "1m0s",
		time.Hour - time.Second: "59m59s", time.Hour: "1h0m", 47*time.Hour + 59*time.Minute: "47h59m",
		48 * time.Hour: "2d", 240 * time.Hour: "10d",
	} {
		if got := duration(d); got != want {
			t.Errorf("duration(%v) = %q, want %q", d, got, want)
		}
	}
	for n, want := range map[int64]string{
		0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 1536: "1.5 KiB", 1 << 20: "1.0 MiB",
		1 << 30: "1.0 GiB", 1 << 40: "1.0 TiB", 1 << 50: "1024.0 TiB",
	} {
		if got := size(n); got != want {
			t.Errorf("size(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestAgeIsByTheServersClock(t *testing.T) {
	at := func(s string) *string { return &s }
	generated := "2026-01-15T12:00:00Z"
	for name, tc := range map[string]struct {
		observed *string
		want     string
	}{
		"none":       {nil, "-"},
		"earlier":    {at("2026-01-15T11:59:00Z"), "1m0s"},
		"ahead":      {at("2026-01-15T12:00:05Z"), "0s"},
		"unreadable": {at("then"), "-"},
	} {
		if got := age(generated, tc.observed); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	if got := age("now", at(generated)); got != "-" {
		t.Errorf("no generated time: %q", got)
	}
	if got := since("as published"); got != "as published" {
		t.Errorf("since = %q", got)
	}
}

func TestRootStatus(t *testing.T) {
	ok, partial, failed := cubitdoc.BlockRoot{Success: true}, cubitdoc.BlockRoot{Success: true, Partial: true}, cubitdoc.BlockRoot{}
	for _, tc := range []struct {
		root  cubitdoc.BlockRoot
		stale bool
		want  string
		rank  int
	}{
		{ok, false, "ok", 1}, {partial, false, "partial", 0}, {failed, false, "failed", 0},
		{ok, true, "stale", 0}, {partial, true, "stale, partial", 0}, {failed, true, "stale, failed", 0},
	} {
		if got, rank := rootStatus(tc.root, tc.stale); got != tc.want || rank != tc.rank {
			t.Errorf("%+v stale=%v: %q %d, want %q %d", tc.root, tc.stale, got, rank, tc.want, tc.rank)
		}
	}
}

// TestOnlyCubitRowsMarkADiskStale: a stale source of another kind with the
// same host name does not.
func TestOnlyCubitRowsMarkADiskStale(t *testing.T) {
	doc := &feed.Document{Sources: []summary.Source{
		{Kind: "cubit", Host: "lab", State: "stale"},
		{Kind: "cubit", Host: "edge", State: "unavailable"},
		{Kind: "scry", Host: "core", State: "stale"},
	}}
	if got := staleHosts(doc); !slices.Equal(got, []string{"lab"}) {
		t.Errorf("stale = %v", got)
	}
}

func TestSignalNotes(t *testing.T) {
	held := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	failure := &feed.Failure{Reason: feed.SignalsDecode}
	for name, tc := range map[string]struct {
		part feed.Part[[]signals.Document]
		note string
	}{
		"current":        {feed.Part[[]signals.Document]{At: held}, ""},
		"stale":          {feed.Part[[]signals.Document]{At: held, Stale: true}, "STALE"},
		"failed once":    {feed.Part[[]signals.Document]{Failure: failure}, "failed: signals_decode"},
		"failed on held": {feed.Part[[]signals.Document]{At: held, Age: 90 * time.Second, Stale: true, Failure: failure}, "STALE, failed: signals_decode, list from 1m30s ago"},
	} {
		if got := signalNote(tc.part); got != tc.note {
			t.Errorf("%s: %q, want %q", name, got, tc.note)
		}
	}
}

func TestRoomIsShared(t *testing.T) {
	for name, tc := range map[string]struct {
		need        []int
		focus, room int
		want        []int
	}{
		"all fit":                 {[]int{2, 3}, 0, 20, []int{2, 3}},
		"only titles and one row": {[]int{5, 5}, 0, 4, []int{1, 1}},
		"focus first":             {[]int{5, 5}, 1, 8, []int{1, 5}},
		"then in turn":            {[]int{9, 2, 9}, 1, 13, []int{4, 2, 4}},
		"focus takes all spare":   {[]int{9, 9, 9}, 2, 11, []int{1, 1, 6}},
		"the rest evenly":         {[]int{1, 9, 9}, 0, 12, []int{1, 4, 4}},
		"an odd row to the first": {[]int{1, 9, 9}, 0, 11, []int{1, 4, 3}},
		"less than titles":        {[]int{5, 5, 5}, 0, 2, []int{1, 1, 1}},
	} {
		got := allot(tc.need, tc.focus, tc.room)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// TestPanelsAreSpacedOnlyWhenEverythingFits: with one line less than the
// spaced layout needs, the blank lines go before any row does.
func TestPanelsAreSpacedOnlyWhenEverythingFits(t *testing.T) {
	list := []panel{{title: "A", rows: []line{text("1"), text("2")}}, {title: "B", empty: "none"}}
	drawn := func(room int) []string {
		var out []string
		for _, l := range fitted(list, 0, room) {
			out = append(out, l.draw(0, false))
		}
		return out
	}
	if got, want := drawn(7), []string{"", "> A (2)", "    1", "    2", "", "  B", "    none"}; !slices.Equal(got, want) {
		t.Errorf("room 7: %q", got)
	}
	if got, want := drawn(6), []string{"> A (2)", "    1", "    2", "  B", "    none", ""}; !slices.Equal(got, want) {
		t.Errorf("room 6: %q", got)
	}
}
