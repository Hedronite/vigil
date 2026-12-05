package ui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Hedronite/vigil/internal/oculi/feed"
)

// Source is what the screen reads. *feed.Feed is the one that is used.
type Source interface {
	// Poll fetches if a fetch is due.
	Poll(context.Context) bool
	// Refresh fetches if the floor has passed.
	Refresh(context.Context) bool
	// Snapshot is what is held now.
	Snapshot() feed.Snapshot
}

// beat is how often ages are redrawn and a due fetch is looked for.
const beat = time.Second

type (
	tickMsg    struct{}
	fetchedMsg struct{}
)

// Model is the Bubble Tea program: it fetches when the source says it is time,
// and draws what the source holds.
type Model struct {
	source        Source
	poll, refresh tea.Cmd
	screen        Screen
	snap          feed.Snapshot
}

// New is the program for a source. Fetches end when ctx does.
func New(ctx context.Context, source Source, color bool) Model {
	return Model{
		source:  source,
		poll:    func() tea.Msg { source.Poll(ctx); return fetchedMsg{} },
		refresh: func() tea.Msg { source.Refresh(ctx); return fetchedMsg{} },
		screen:  Screen{Color: color},
		snap:    source.Snapshot(),
	}
}

func tick() tea.Cmd { return tea.Tick(beat, func(time.Time) tea.Msg { return tickMsg{} }) }

// Init implements tea.Model.
func (m Model) Init() tea.Cmd { return tea.Batch(m.poll, tick()) }

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.screen.Width, m.screen.Height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		return m.key(msg.String())
	case tickMsg:
		m.snap = m.source.Snapshot()
		return m, tea.Batch(m.poll, tick())
	case fetchedMsg:
		m.snap = m.source.Snapshot()
	}
	return m, nil
}

func (m Model) key(name string) (tea.Model, tea.Cmd) {
	switch name {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "r":
		return m, m.refresh
	case "tab":
		m.screen.Focus = (m.screen.Focus + 1) % len(panels(m.snap))
	case "?":
		m.screen.Help = !m.screen.Help
	}
	return m, nil
}

// View implements tea.Model.
func (m Model) View() tea.View {
	content := "oculi: starting"
	if !m.screen.whole() {
		content = Frame(m.snap, m.screen)
	}
	view := tea.NewView(content)
	view.AltScreen = true
	return view
}
