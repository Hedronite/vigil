package ui_test

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Hedronite/vigil/internal/oculi/feed"
	"github.com/Hedronite/vigil/internal/oculi/ui"
)

var update = flag.Bool("update", false, "rewrite the golden frames")

// listener serves a summary and a signal list, or refuses both.
type listener struct {
	mu               sync.Mutex
	summary, signals []byte
	down             bool
}

func (l *listener) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	body := l.summary
	if r.URL.Path == "/v0/signals" {
		body = l.signals
	}
	if l.down {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if _, err := w.Write(body); err != nil {
		return
	}
}

func (l *listener) fail() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.down = true
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// rig is a real feed over a listener, with the clock in the test's hands.
type rig struct {
	listener *listener
	clock    *clock
	feed     *feed.Feed
}

func file(t *testing.T, path ...string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// The two rings the frames are drawn with. The list's labels hold no dot, so a
// frame reads as no host name to the scrub.
func ringOf(t *testing.T, name string) []byte {
	t.Helper()
	if name == "empty" {
		return file(t, "..", "feed", "testdata", "signals-empty.json")
	}
	return file(t, "testdata", "ring", name+".json")
}

// newRig is a feed that has not fetched yet.
func newRig(t *testing.T, summary, signals []byte) rig {
	t.Helper()
	l := &listener{summary: summary, signals: signals}
	srv := httptest.NewServer(l)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	urlFile, tokenFile := filepath.Join(dir, "url"), filepath.Join(dir, "read.token")
	for path, content := range map[string]string{urlFile: srv.URL, tokenFile: strings.Repeat("w8v", 16)} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c := &clock{t: time.Date(2026, 1, 15, 12, 0, 1, 0, time.UTC)}
	f, err := feed.Open(feed.Options{URLFile: urlFile, TokenFile: tokenFile, Interval: feed.DefaultInterval, Now: c.now})
	if err != nil {
		t.Fatal(err)
	}
	return rig{l, c, f}
}

// fetched is a rig that has one good answer, five seconds old.
func fetched(t *testing.T, document string, signals []byte) rig {
	t.Helper()
	return answered(t, document, file(t, "testdata", document+".json"), signals)
}

// answered is fetched for a summary given as bytes.
func answered(t *testing.T, document string, summary, signals []byte) rig {
	t.Helper()
	r := newRig(t, summary, signals)
	r.feed.Poll(t.Context())
	snap := r.feed.Snapshot()
	if snap.Summary.Value == nil || snap.Signals.Failure != nil {
		t.Fatalf("%s does not decode: %v %v", document, snap.Summary.Failure, snap.Signals.Failure)
	}
	r.clock.advance(5 * time.Second)
	return r
}

// states are the screens the golden frames are of.
func states(t *testing.T) map[string]func(t *testing.T) rig {
	t.Helper()
	of := func(document, signals string) func(*testing.T) rig {
		return func(t *testing.T) rig {
			t.Helper()
			return fetched(t, document, ringOf(t, signals))
		}
	}
	// lost is a good answer followed by a fetch that fails after wait.
	lost := func(wait time.Duration) func(*testing.T) rig {
		return func(t *testing.T) rig {
			t.Helper()
			r := fetched(t, "red", ringOf(t, "four"))
			r.listener.fail()
			r.clock.advance(wait)
			r.feed.Poll(t.Context())
			return r
		}
	}
	return map[string]func(*testing.T) rig{
		"green-with-roots":  of("green", "four"),
		"yellow":            of("yellow", "four"),
		"cubit-unavailable": of("yellow", "empty"),
		"red-alerts":        of("red", "four"),
		"target-alerts":     of("target", "four"),
		"cubit-stale":       of("cubit-stale", "four"),
		"augur-stale":       of("augur-stale", "four"),
		"declaration-drift": of("drift", "four"),
		"empty-ring":        of("green", "empty"),
		"scry-punctuation":  of("scry-punctuation", "four"),
		"format-characters": withFormats,
		"fetch-error":       lost(25 * time.Second),
		"stale":             lost(56 * time.Second),
		"never-fetched": func(t *testing.T) rig {
			t.Helper()
			r := newRig(t, nil, nil)
			r.listener.fail()
			r.feed.Poll(t.Context())
			return r
		},
	}
}

var sizes = []tea.WindowSizeMsg{{Width: 80, Height: 24}, {Width: 120, Height: 40}}

func sized(t *testing.T, m tea.Model, width, height int) tea.Model {
	t.Helper()
	next, cmd := m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	if cmd != nil {
		t.Fatal("a resize started work")
	}
	return next
}

// view is the program's frame for a rig at a size.
func view(t *testing.T, r rig, color bool, width, height int) string {
	t.Helper()
	return sized(t, ui.New(t.Context(), r.feed, color), width, height).View().Content
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "frames", name+".txt")
	if *update {
		if err := os.WriteFile(path, []byte(got+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if want := string(file(t, path)); got+"\n" != want {
		t.Errorf("%s differs:\n--- got\n%s\n--- want\n%s", name, got, want)
	}
}

// TestGoldenFrames holds the program's own View for every state at both
// sizes. The frames are drawn without colour, which is what NO_COLOR gives.
func TestGoldenFrames(t *testing.T) {
	for name, build := range states(t) {
		for _, size := range sizes {
			label := fmt.Sprintf("%s-%dx%d", name, size.Width, size.Height)
			t.Run(label, func(t *testing.T) {
				got := view(t, build(t), false, size.Width, size.Height)
				if strings.ContainsRune(got, '\x1b') {
					t.Error("a frame without colour holds an escape")
				}
				if n := strings.Count(got, "\n") + 1; n > size.Height {
					t.Errorf("%d lines on a screen of %d", n, size.Height)
				}
				golden(t, label, got)
			})
		}
	}
}

// TestColourOnlyAddsColour: with colour on, every state reads the same once the
// escapes are taken out, so no meaning rests on colour.
func TestColourOnlyAddsColour(t *testing.T) {
	for name, build := range states(t) {
		for _, size := range sizes {
			r := build(t)
			colored, bare := view(t, r, true, size.Width, size.Height), view(t, r, false, size.Width, size.Height)
			if got := ansi.Strip(colored); got != bare {
				t.Errorf("%s: colour changed the words:\n%s\n--- without\n%s", name, got, bare)
			}
			if name != "never-fetched" && colored == bare {
				t.Errorf("%s: colour is on and nothing is coloured", name)
			}
		}
	}
}

func TestColouredFrames(t *testing.T) {
	for _, name := range []string{"red-alerts", "stale"} {
		golden(t, name+"-colour-80x24", view(t, states(t)[name](t), true, 80, 24))
	}
}

// TestAStaleAnswerHasNoCurrentColour: the banner takes the place of the
// overall colour, and no severity anywhere is still painted.
func TestAStaleAnswerHasNoCurrentColour(t *testing.T) {
	colored := view(t, states(t)["stale"](t), true, 120, 40)
	painted := regexpColoured(colored)
	for _, word := range painted {
		if !strings.HasPrefix(word, "STALE") && !strings.HasPrefix(word, "fetch failed") {
			t.Errorf("%q is coloured on a stale screen", word)
		}
	}
	if len(painted) != 2 {
		t.Errorf("painted = %q", painted)
	}
	first := strings.Split(ansi.Strip(colored), "\n")[0]
	if !strings.Contains(first, "STALE") || strings.Contains(first, "RED") {
		t.Errorf("header = %q", first)
	}
}

// TestRowAgesGrowWhileTheyAreShown: a row's age is of now, not of the moment
// the summary was fetched.
func TestRowAgesGrowWhileTheyAreShown(t *testing.T) {
	r := fetched(t, "cubit-stale", ringOf(t, "empty"))
	shown := func() string { return ui.Frame(r.feed.Snapshot(), ui.Screen{}) }
	// Fetched five seconds ago: fifteen seconds old when built, twenty now.
	first := shown()
	r.clock.advance(40 * time.Second)
	later := shown()
	for _, want := range [][2]string{{"age 20s", "age 1m0s"}, {"age 20m5s", "age 20m45s"}} {
		if !strings.Contains(first, want[0]) || !strings.Contains(later, want[1]) || strings.Contains(later, want[0]) {
			t.Errorf("%v: the ages did not move:\n%s\n--- later\n%s", want, first, later)
		}
	}
}

// regexpColoured is the text of each coloured run.
func regexpColoured(s string) []string {
	var out []string
	for _, piece := range strings.Split(s, "\x1b[3")[1:] {
		_, rest, found := strings.Cut(piece, "m")
		word, _, closed := strings.Cut(rest, "\x1b[")
		if found && closed {
			out = append(out, word)
		}
	}
	return out
}

func words(frame string) []string {
	return strings.Fields(frame)
}

// TestNoWordIsEverCut: at every width from the smallest, each line fits and
// each word on it is a whole word of the unlimited frame.
func TestNoWordIsEverCut(t *testing.T) {
	for name, build := range states(t) {
		r := build(t)
		whole := words(ui.Frame(r.feed.Snapshot(), ui.Screen{}))
		for width := ui.MinWidth; width <= 130; width++ {
			frame := view(t, r, false, width, 60)
			for _, line := range strings.Split(frame, "\n") {
				if got := lipgloss.Width(line); got > width {
					t.Fatalf("%s at %d: a line of %d cells: %q", name, width, got, line)
				}
				for _, word := range words(line) {
					if !slices.Contains(whole, word) && !slices.Contains(chrome, word) {
						t.Fatalf("%s at %d: %q is not a whole word: %q", name, width, word, line)
					}
				}
			}
		}
	}
}

// chrome are the words of the full-screen frame that the unlimited one has no
// use for.
var chrome = []string{"…", ">", "q", "quit", "r", "refresh", "tab", "focus", "?", "help"}

func TestBelowTheSmallestScreen(t *testing.T) {
	r := states(t)["red-alerts"](t)
	for name, size := range map[string][2]int{"narrow": {79, 24}, "short": {80, 23}, "tiny": {20, 5}} {
		got := view(t, r, true, size[0], size[1])
		if strings.Contains(got, "\n") || lipgloss.Width(got) > size[0] {
			t.Errorf("%s: not one line that fits: %q", name, got)
		}
		golden(t, fmt.Sprintf("too-small-%dx%d", size[0], size[1]), got)
	}
	if got := view(t, r, false, 80, 24); strings.Contains(got, "too small") {
		t.Error("80x24 is called too small")
	}
}

// TestTheFixturesAreValidSummaries holds every document drawn here to the
// published schema, so no frame is of something Vigil would not send.
func TestTheFixturesAreValidSummaries(t *testing.T) {
	c := jsonschema.NewCompiler()
	var want string
	for _, name := range []string{"vigil.summary.v0.schema.json", "augur.vigil-block.v0.schema.json"} {
		var doc map[string]any
		if err := json.Unmarshal(file(t, "..", "..", "..", "schema", name), &doc); err != nil {
			t.Fatal(err)
		}
		id := fmt.Sprint(doc["$id"])
		if err := c.AddResource(id, doc); err != nil {
			t.Fatal(err)
		}
		if want == "" {
			want = id
		}
	}
	schema, err := c.Compile(want)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join("testdata", "*.json"))
	if err != nil || len(paths) < 6 {
		t.Fatalf("fixtures: %v %v", paths, err)
	}
	for _, path := range paths {
		var doc map[string]any
		if err := json.Unmarshal(file(t, path), &doc); err != nil {
			t.Fatal(err)
		}
		// One fixture's Scry reason is wider than today's reason pattern, on
		// purpose. With a plain code in its place it is a valid summary.
		if filepath.Base(path) == "scry-punctuation.json" {
			scry, ok := doc["scry"].(map[string]any)
			if !ok || schema.Validate(doc) == nil {
				t.Fatalf("%s: no free-text reason to stand in for", path)
			}
			scry["reasons"] = []any{"readyz_failed"}
		}
		if err := schema.Validate(doc); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
}

// withFormats is a rig whose host id, reasons and newest signal note hold
// format characters. They are put in here and not kept in files, so no
// invisible character sits in the tree.
func withFormats(t *testing.T) rig {
	t.Helper()
	rlo, zwsp, zwj := string(rune(0x202E)), string(rune(0x200B)), string(rune(0x200D))
	var doc map[string]any
	if err := json.Unmarshal(file(t, "testdata", "green.json"), &doc); err != nil {
		t.Fatal(err)
	}
	object(t, array(t, doc["hosts"])[0])["id"] = rlo + "core" + zwsp
	object(t, array(t, doc["hosts"])[1])["reasons"] = []any{"tcp" + zwsp + "ok", "tcp" + zwj + "up" + rlo}
	var ring []any
	if err := json.Unmarshal(ringOf(t, "four"), &ring); err != nil {
		t.Fatal(err)
	}
	object(t, ring[3])["note"] = "shipped by " + string(rune(0x1F468)) + zwj + string(rune(0x1F4BB)) + " " + rlo + "txt_exe" + zwsp
	summary, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	signals, err := json.Marshal(ring)
	if err != nil {
		t.Fatal(err)
	}
	return answered(t, "format characters", summary, signals)
}

func object(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%v is not an object", v)
	}
	return m
}

func array(t *testing.T, v any) []any {
	t.Helper()
	a, ok := v.([]any)
	if !ok {
		t.Fatalf("%v is not an array", v)
	}
	return a
}

// TestFormatCharactersAreWrittenOut: in a host id, a reason and a signal note,
// on the screen at both sizes and in the one-shot frame, each shows as its
// code and none reaches the output itself. Nothing is refused for holding one.
func TestFormatCharactersAreWrittenOut(t *testing.T) {
	r := states(t)["format-characters"](t)
	snap := r.feed.Snapshot()
	if snap.Summary.Failure != nil || snap.Signals.Failure != nil {
		t.Fatalf("refused: %v %v", snap.Summary.Failure, snap.Signals.Failure)
	}
	frames := map[string]string{"one-shot": ui.Frame(snap, ui.Screen{}), "coloured": ui.Frame(snap, ui.Screen{Color: true})}
	for _, size := range sizes {
		frames[fmt.Sprintf("%dx%d", size.Width, size.Height)] = view(t, r, false, size.Width, size.Height)
	}
	for name, frame := range frames {
		if i := strings.IndexFunc(frame, func(c rune) bool { return unicode.Is(unicode.Cf, c) }); i >= 0 {
			t.Errorf("%s: a format character reaches the output at byte %d", name, i)
		}
		for _, want := range []string{"<U+202E>core<U+200B>", "tcp<U+200B>ok tcp<U+200D>up<U+202E>"} {
			if !strings.Contains(frame, want) {
				t.Errorf("%s: no %q in:\n%s", name, want, frame)
			}
		}
	}
	note := "shipped by " + string(rune(0x1F468)) + "<U+200D>" + string(rune(0x1F4BB)) + " <U+202E>txt_exe<U+200B>"
	if !strings.Contains(frames["one-shot"], note) {
		t.Errorf("the note is not written out:\n%s", frames["one-shot"])
	}
}

// TestOrdinaryPunctuationIsNotRefused: only control characters and line
// separators refuse a document, so a reason written as a sentence is read.
func TestOrdinaryPunctuationIsNotRefused(t *testing.T) {
	snap := fetched(t, "scry-punctuation", ringOf(t, "empty")).feed.Snapshot()
	const want = "readyz: etcd not ready (1/3 members); see the node's log - retrying, 50% done?"
	if got := snap.Summary.Value.Scry.Reasons; len(got) != 1 || got[0] != want {
		t.Errorf("reasons = %q", got)
	}
}
