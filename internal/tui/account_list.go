package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// accountLister y accountSwitcher son opcionales: las sesiones de prueba no los usan.
type accountLister interface{ Accounts() []string }
type accountSwitcher interface{ UseAccount(string) error }

func (m *model) refreshAccounts() {
	lister, ok := m.session.(accountLister)
	if !ok {
		return
	}
	m.accounts = lister.Accounts()
	m.defaultExpansion()
	for _, address := range m.accounts {
		if _, seen := m.expanded[accountNodeKey(address)]; !seen {
			m.expanded[accountNodeKey(address)] = m.account == "" || strings.EqualFold(address, m.account)
		}
	}
	m.clampSideCursor()
}

// useAccount activa otra cuenta guardada y sincroniza su bandeja local.
func (m *model) useAccount(address string) tea.Cmd {
	switcher, ok := m.session.(accountSwitcher)
	if !ok || address == "" || strings.EqualFold(address, m.account) {
		return nil
	}
	if err := switcher.UseAccount(address); err != nil {
		m.status = "Could not switch Google account."
		return nil
	}
	m.clearBody()
	m.cachedBodies, m.bodyOrder = nil, nil
	m.items, m.page, m.cursor, m.filter = nil, nil, 0, ""
	m.account = ""
	m.diskIssue, m.identityUnverified = false, false
	rows := m.sideRows()
	for i, row := range rows {
		if row.kind == accountRow && strings.EqualFold(row.account, address) {
			m.sideCursor = i
		}
	}
	m.diskRestored, m.diskBodiesTotal, m.diskBodiesSaved = 0, 0, 0
	return m.retryInbox()
}
