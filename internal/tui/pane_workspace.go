package tui

import tea "github.com/charmbracelet/bubbletea"

type workspacePane uint8

const (
	messagesPane workspacePane = iota
	previewPane
	accountsPane
	paneCount
)

func (p workspacePane) label() string {
	switch p {
	case accountsPane:
		return "Accounts"
	case previewPane:
		return "Preview"
	default:
		return "Messages"
	}
}

func (m *model) focusPane(p workspacePane) tea.Cmd {
	if m.screen == detail && p != previewPane {
		m.closeMessage()
	}
	m.pane = p
	if p == previewPane && len(m.items) > 0 && !m.items[m.cursor].unavailable {
		return m.openMessage()
	}
	return nil
}

func (m *model) paneKey(key tea.KeyMsg) (tea.Cmd, bool) {
	if key.Paste || m.screen != inbox && m.screen != detail {
		return nil, false
	}
	switch key.Type {
	case tea.KeyTab:
		return m.focusPane((m.pane + 1) % paneCount), true
	case tea.KeyShiftTab:
		return m.focusPane((m.pane + paneCount - 1) % paneCount), true
	}
	switch key.String() {
	case "1", "a":
		return m.focusPane(accountsPane), true
	case "2":
		return m.focusPane(messagesPane), true
	case "3":
		return m.focusPane(previewPane), true
	}
	if m.pane != accountsPane {
		return nil, false
	}
	switch key.Type {
	case tea.KeyEnter:
		return m.focusPane(messagesPane), true
	case tea.KeySpace, tea.KeyLeft, tea.KeyRight:
		if key.Type == tea.KeyLeft {
			m.accountCollapsed = true
		} else if key.Type == tea.KeyRight {
			m.accountCollapsed = false
		} else {
			m.accountCollapsed = !m.accountCollapsed
		}
		return nil, true
	case tea.KeyUp, tea.KeyDown, tea.KeyPgUp, tea.KeyPgDown:
		return nil, true
	}
	return nil, false
}

// sidebarWidth reserva espacio para la cuenta más larga del panel.
func (m *model) sidebarWidth(width int) int {
	base := 11
	if width >= 100 {
		base = min(32, max(23, width/5))
	}
	for _, address := range m.accounts {
		base = max(base, len(address)+10)
	}
	if m.account != "" {
		base = max(base, len(m.account)+10)
	}
	return min(base, max(11, width/3))
}

func (m *model) remainingWorkspaceRows() int {
	height := m.height
	if height == 0 {
		height = 24
	}
	return max(0, height-len(m.inboxHeading())-len(m.inboxFooter()))
}
