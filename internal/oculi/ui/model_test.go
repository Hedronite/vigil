package ui_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/oculi/feed"
	"github.com/Hedronite/vigil/internal/oculi/ui"
)

// counted is a source that records what the program asks of it.
type counted struct {
	mu    sync.Mutex
	calls []string
	ctxs  []context.Context
	snap  feed.Snapshot
}

func (c *counted) record(ctx context.Context, name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, name)
	c.ctxs = append(c.ctxs, ctx)
	return true
}

func (c *counted) Poll(ctx context.Context) bool    { return c.record(ctx, "poll") }
func (c *counted) Refresh(ctx context.Context) bool { return c.record(ctx, "refresh") }

func (c *counted) Snapshot() feed.Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snap
}

func (c *counted) set(snap feed.Snapshot) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap = snap
}

func press(code rune, mod tea.KeyMod) tea.KeyPressMsg {
	k := tea.KeyPressMsg{Code: code, Mod: mod}
	if mod == 0 && code != tea.KeyTab {
		k.Text = string(code)
	}
	return k
}

func send(t *testing.T, m tea.Model, msg tea.Msg) (tea.Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	if next == nil {
		t.Fatal("no model")
	}
	return next, cmd
}

func content(m tea.Model) string { return m.View().Content }

func TestQuitKeys(t *testing.T) {
	for name, key := range map[string]tea.KeyPressMsg{"q": press('q', 0), "ctrl+c": press('c', tea.ModCtrl)} {
		_, cmd := send(t, ui.New(t.Context(), &counted{}, false), key)
		if cmd == nil {
			t.Fatalf("%s: nothing to do", name)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Errorf("%s does not quit", name)
		}
	}
}

func TestOtherKeysAndMessagesDoNothing(t *testing.T) {
	src := &counted{}
	for _, msg := range []tea.Msg{press('x', 0), press('Q', 0), tea.FocusMsg{}} {
		if _, cmd := send(t, ui.New(t.Context(), src, false), msg); cmd != nil {
			t.Errorf("%v started work", msg)
		}
	}
	if len(src.calls) != 0 {
		t.Errorf("calls = %v", src.calls)
	}
}

// TestRefreshAsksTheSourceWithTheProgramsContext: r asks for a refresh, and
// the answer redraws what the source then holds.
func TestRefreshAsksTheSourceWithTheProgramsContext(t *testing.T) {
	type key struct{}
	ctx := context.WithValue(t.Context(), key{}, "mine")
	src := &counted{}
	m := sized(t, ui.New(ctx, src, false), 80, 24)
	m, cmd := send(t, m, press('r', 0))
	if cmd == nil {
		t.Fatal("r does nothing")
	}
	if len(src.calls) != 0 {
		t.Fatal("r fetched inside Update, which blocks the screen")
	}
	answer := cmd()
	if !slices.Equal(src.calls, []string{"refresh"}) || src.ctxs[0].Value(key{}) != "mine" {
		t.Errorf("calls = %v", src.calls)
	}
	r := states(t)["red-alerts"](t)
	src.set(r.feed.Snapshot())
	if strings.Contains(content(m), "RED") {
		t.Fatal("redrawn before the answer")
	}
	m, _ = send(t, m, answer)
	if !strings.Contains(content(m), "overall: RED") {
		t.Errorf("not redrawn:\n%s", content(m))
	}
}

// TestTheBeatRedrawsAndPolls: each tick redraws, looks for a due fetch and
// asks for the next tick.
func TestTheBeatRedrawsAndPolls(t *testing.T) {
	src := &counted{}
	m := sized(t, ui.New(t.Context(), src, false), 80, 24)
	batch, ok := m.Init()().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("Init = %T", batch)
	}
	if got := batch[0](); got == nil || !slices.Equal(src.calls, []string{"poll"}) {
		t.Fatalf("the first command did not poll: %v", src.calls)
	}
	// The second command is the timer; what it sends is the beat.
	beat := batch[1]()
	r := states(t)["red-alerts"](t)
	src.set(r.feed.Snapshot())
	m, cmd := send(t, m, beat)
	if !strings.Contains(content(m), "overall: RED") {
		t.Errorf("the beat did not redraw:\n%s", content(m))
	}
	next, ok := cmd().(tea.BatchMsg)
	if !ok || len(next) != 2 {
		t.Fatalf("the beat asks for %T", next)
	}
	next[0]()
	if !slices.Equal(src.calls, []string{"poll", "poll"}) {
		t.Errorf("calls = %v", src.calls)
	}
}

func TestTheViewTakesTheAlternateScreen(t *testing.T) {
	m := ui.New(t.Context(), &counted{}, false)
	if view := m.View(); view.Content != "oculi: starting" || !view.AltScreen {
		t.Errorf("before a size: %+v", view.Content)
	}
	if view := sized(t, m, 80, 24).View(); !view.AltScreen || !strings.Contains(view.Content, "NO DATA") {
		t.Errorf("sized: %q", view.Content)
	}
}

func TestHelpTakesThePlaceOfThePanelsAndGoesAway(t *testing.T) {
	r := states(t)["red-alerts"](t)
	for _, size := range sizes {
		m := sized(t, ui.New(t.Context(), r.feed, false), size.Width, size.Height)
		panels := content(m)
		m, cmd := send(t, m, press('?', 0))
		if cmd != nil {
			t.Fatal("? started work")
		}
		golden(t, fmt.Sprintf("help-%dx%d", size.Width, size.Height), content(m))
		m, _ = send(t, m, press('?', 0))
		if content(m) != panels {
			t.Error("closing help does not bring the panels back")
		}
	}
}

// ring is a signal list of n entries, numbered from the newest.
func ring(n int) []byte {
	elements := make([]string, 0, n)
	for i := range n {
		elements = append(elements, fmt.Sprintf(
			`{"apiVersion":"vigil.signal/v0","source":"deploy","kind":"step","severity":"info","created_at":"2026-01-15T11:%02d:%02dZ","note":"entry %d"}`,
			(n-i)/60, (n-i)%60, i))
	}
	return []byte("[" + strings.Join(elements, ",") + "]")
}

// focused is the title that has the mark.
func focused(frame string) string {
	for _, line := range strings.Split(frame, "\n") {
		if title, ok := strings.CutPrefix(line, "> "); ok {
			name, _, _ := strings.Cut(title, " (")
			return name
		}
	}
	return ""
}

func TestTabMovesTheFocusRoundThePanels(t *testing.T) {
	r := states(t)["red-alerts"](t)
	m := sized(t, ui.New(t.Context(), r.feed, false), 80, 24)
	got := []string{focused(content(m))}
	for range 6 {
		m, _ = send(t, m, press(tea.KeyTab, 0))
		got = append(got, focused(content(m)))
	}
	want := []string{"VERDICTS", "ALERTS", "HOSTS", "SOURCES", "CUBIT DISK", "SIGNALS", "VERDICTS"}
	if !slices.Equal(got, want) {
		t.Errorf("focus = %q, want %q", got, want)
	}
}

// TestTheFocusedPanelGetsTheRoom: a long list shows as many rows as the screen
// can give while every other panel keeps one.
func TestTheFocusedPanelGetsTheRoom(t *testing.T) {
	r := fetched(t, "red", ring(256))
	m := sized(t, ui.New(t.Context(), r.feed, false), 80, 24)
	before := content(m)
	for range 5 {
		m, _ = send(t, m, press(tea.KeyTab, 0))
	}
	after := content(m)
	golden(t, "focus-signals-80x24", after)
	count := func(frame string) int { return strings.Count(frame, " info   deploy ") }
	if count(after) <= count(before) || !strings.Contains(after, "> SIGNALS (256)  showing ") {
		t.Errorf("focus gave signals no room: %d then %d", count(before), count(after))
	}
	if !strings.Contains(after, "entry 0") || strings.Contains(after, "entry 255") {
		t.Error("the newest are not the ones shown")
	}
}

// TestOnlyNoSizeAtAllIsTheWholeFrame: a screen with one side unknown is not
// the one-shot frame.
func TestOnlyNoSizeAtAllIsTheWholeFrame(t *testing.T) {
	r := states(t)["red-alerts"](t)
	for _, screen := range []ui.Screen{{Width: 100}, {Height: 40}} {
		if frame := ui.Frame(r.feed.Snapshot(), screen); !strings.Contains(frame, "too small") {
			t.Errorf("%+v:\n%s", screen, frame)
		}
	}
}

// TestAlertsThatWereNotCarriedStillShow: the block can leave raising alerts
// out, and the screen says how many either way.
func TestAlertsThatWereNotCarriedStillShow(t *testing.T) {
	for name, tc := range map[string]struct {
		alerts, omitted int
		want            string
	}{
		"none":            {0, 0, ""},
		"carried":         {1, 0, "\nALERTS (1)\n"},
		"left out":        {0, 2, "\nALERTS  [2 more not carried]\n    none carried\n"},
		"as many of each": {1, 1, "\nALERTS (1)  [1 more not carried]\n"},
	} {
		block := &augurdoc.Block{Omitted: tc.omitted}
		for range tc.alerts {
			block.Alerts = append(block.Alerts, augurdoc.BlockAlert{Name: "InstanceDown", Host: "lab", Severity: "RED"})
		}
		snap := feed.Snapshot{Summary: feed.Part[*feed.Document]{Value: &feed.Document{Augur: block}}}
		frame := ui.Frame(snap, ui.Screen{})
		if got := strings.Contains(frame, "ALERTS"); got != (tc.want != "") || !strings.Contains(frame, tc.want) {
			t.Errorf("%s:\n%s", name, frame)
		}
	}
}

// TestAFocusPastTheLastPanelIsWrapped: the panels can become fewer under the
// focus, and the frame still has one.
func TestAFocusPastTheLastPanelIsWrapped(t *testing.T) {
	r := states(t)["never-fetched"](t)
	frame := ui.Frame(r.feed.Snapshot(), ui.Screen{Width: 80, Height: 24, Focus: 5})
	if got := focused(frame); got != "HOSTS" {
		t.Errorf("focus = %q\n%s", got, frame)
	}
}
