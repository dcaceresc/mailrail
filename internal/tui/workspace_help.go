package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

const helpBadge = "[?] Help"

func (m *model) helpLines() []string {
	layout := m.layout.label()
	return []string{
		"Tab / Shift+Tab   Switch panels",
		"1 / 2 / 3       Accounts / Messages / Preview",
		"↑ / ↓           Select message or scroll preview",
		"PgUp / PgDn     Scroll the preview",
		"Enter           Activate selection or focus preview",
		"Space / ← / →   Fold or unfold a provider or account",
		"1 + ↑/↓ + Enter Choose a saved account",
		"/               Filter loaded messages",
		"o               Open the HTML viewer full screen (Esc returns)",
		"l         Cycle: " + layout,
		"c               Connect another account",
		"r               Retry sync or reload Inbox",
		"Esc             Close dialog or cancel filter edit",
		"Ctrl+C          Quit Mailrail",
	}
}

func (m *model) helpWindow() (int, int) {
	height := m.height
	if height == 0 {
		height = 24
	}
	length := len(m.helpLines())
	visible := min(length, max(1, height-4))
	return visible, max(0, length-visible)
}

func (m *model) helpKey(key tea.KeyMsg) bool {
	if key.Type == tea.KeyCtrlC {
		return false
	}
	if !m.filterEditing && !key.Paste && key.String() == "?" {
		m.helpOpen = !m.helpOpen
		m.helpOffset = 0
		return true
	}
	if !m.helpOpen {
		return false
	}
	visible, last := m.helpWindow()
	switch key.Type {
	case tea.KeyEsc:
		m.helpOpen = false
	case tea.KeyUp:
		m.helpOffset--
	case tea.KeyDown:
		m.helpOffset++
	case tea.KeyPgUp:
		m.helpOffset -= visible
	case tea.KeyPgDown:
		m.helpOffset += visible
	}
	m.helpOffset = min(last, max(0, m.helpOffset))
	return true
}

func (m *model) helpView() string {
	width, height := m.width, m.height
	if width == 0 {
		width = 100
	}
	if height == 0 {
		height = 24
	}
	rows := strings.Split(strings.TrimSuffix(m.workspaceView(), "\n"), "\n")
	frame := make([]string, height)
	copy(frame, rows)
	frame[height-1] = inboxBand(inboxStatus, "↑/↓ Scroll · Esc Close", width-1)
	visible, last := m.helpWindow()
	start := min(m.helpOffset, last)
	lines := m.helpLines()
	return composeConnectOverlay(frame, width, height, "Mailrail Help", lines[start:start+visible])
}
