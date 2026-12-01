package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type sideKind uint8

const (
	providerRow sideKind = iota
	accountRow
	folderRow
	unavailableRow
)

type sideRow struct {
	kind     sideKind
	provider string
	account  string
	folder   string
	depth    int
}

// proveedores ordena los servicios; solo Gmail está integrado por ahora.
var providers = []string{"GMAIL", "OUTLOOK", "PROTON"}

func providerKey(name string) string { return "provider:" + name }
func accountNodeKey(address string) string {
	return "account:" + strings.ToLower(address)
}

func (m *model) expandedFlag(key string) bool {
	if m.expanded == nil {
		return false
	}
	open, ok := m.expanded[key]
	return ok && open
}

func (m *model) toggleExpanded(key string) {
	if m.expanded == nil {
		m.expanded = map[string]bool{}
	}
	m.expanded[key] = !m.expanded[key]
}

func (m *model) defaultExpansion() {
	if m.expanded == nil {
		m.expanded = map[string]bool{}
	}
	if _, ok := m.expanded[providerKey("GMAIL")]; !ok {
		m.expanded[providerKey("GMAIL")] = true
	}
	if m.account != "" {
		if _, ok := m.expanded[accountNodeKey(m.account)]; !ok {
			m.expanded[accountNodeKey(m.account)] = true
		}
	}
}

// sideRows aplana el árbol visible: proveedor, cuentas y carpetas.
func (m *model) sideRows() []sideRow {
	rows := make([]sideRow, 0, 4*len(m.accounts)+3)
	for index, provider := range providers {
		if index > 0 {
			rows = append(rows, sideRow{kind: unavailableRow})
		}
		rows = append(rows, sideRow{kind: providerRow, provider: provider})
		if !m.expandedFlag(providerKey(provider)) {
			continue
		}
		if provider != "GMAIL" {
			rows = append(rows, sideRow{kind: unavailableRow, provider: provider, depth: 1})
			continue
		}
		if len(m.accounts) == 0 {
			address := m.account
			if address == "" {
				address = "No account"
			}
			rows = append(rows, sideRow{kind: accountRow, provider: provider, account: address, depth: 1})
			// Una cuenta todavía sin identificar muestra su Inbox mientras carga.
			expanded := m.expandedFlag(accountNodeKey(address))
			if m.account == "" && (m.loadingInbox || m.cacheReady) {
				expanded = true
			}
			if expanded {
				rows = append(rows, sideRow{kind: folderRow, provider: provider, account: address, folder: "Inbox", depth: 2})
			}
			continue
		}
		for _, address := range m.accounts {
			rows = append(rows, sideRow{kind: accountRow, provider: provider, account: address, depth: 1})
			if !m.expandedFlag(accountNodeKey(address)) {
				continue
			}
			for _, folder := range []string{"Inbox", "Sent", "Spam", "Trash"} {
				rows = append(rows, sideRow{kind: folderRow, provider: provider, account: address, folder: folder, depth: 2})
			}
		}
	}
	return rows
}

func (m *model) clampSideCursor() {
	rows := m.sideRows()
	if len(rows) == 0 {
		m.sideCursor = 0
		return
	}
	m.sideCursor = min(max(0, m.sideCursor), len(rows)-1)
}

func (m *model) sideKey(key tea.KeyMsg) (tea.Cmd, bool) {
	if m.pane != accountsPane || m.screen == detail {
		return nil, false
	}
	m.defaultExpansion()
	rows := m.sideRows()
	m.clampSideCursor()
	if len(rows) == 0 {
		return nil, true
	}
	current := rows[m.sideCursor]
	collapseKey := ""
	switch current.kind {
	case providerRow:
		collapseKey = providerKey(current.provider)
	case accountRow:
		collapseKey = accountNodeKey(current.account)
	}
	switch key.Type {
	case tea.KeyUp:
		if m.sideCursor > 0 {
			m.sideCursor--
		}
		return nil, true
	case tea.KeyDown:
		if m.sideCursor+1 < len(rows) {
			m.sideCursor++
		}
		return nil, true
	case tea.KeySpace, tea.KeyLeft, tea.KeyRight:
		if collapseKey != "" {
			m.toggleExpanded(collapseKey)
		}
		return nil, true
	case tea.KeyEnter:
		switch current.kind {
		case providerRow, accountRow:
			if current.kind == accountRow && current.provider == "GMAIL" && len(m.accounts) > 0 {
				if !strings.EqualFold(current.account, m.account) {
					m.toggleExpanded(accountNodeKey(current.account))
					return m.useAccount(current.account), true
				}
			}
			if collapseKey != "" {
				m.toggleExpanded(collapseKey)
			}
			return nil, true
		case folderRow:
			if current.folder != "Inbox" {
				m.status = current.folder + " is not available yet."
				return nil, true
			}
			return m.focusPane(messagesPane), true
		}
		return nil, true
	}
	return nil, false
}

// accountRows dibuja el acordeón de proveedores y cuentas.
func (m *model) accountRows(width int) []string {
	m.defaultExpansion()
	rows := m.sideRows()
	m.clampSideCursor()
	out := make([]string, 0, len(rows))
	for index, row := range rows {
		focused := index == m.sideCursor && m.pane == accountsPane
		prefix := "  "
		if focused {
			prefix = "> "
			out = append(out, inboxBand(inboxActive, strings.Repeat("─", width), width))
			out = out[:len(out)-1]
		}
		indent := strings.Repeat("  ", row.depth)
		line := func(text string) string {
			if focused {
				return inboxActive.Render(padInboxText(prefix+text, width))
			}
			return prefix + text
		}
		switch row.kind {
		case unavailableRow:
			if row.provider != "" {
				out = append(out, indent+"  Not available yet")
			} else {
				out = append(out, indent)
			}
		case providerRow:
			arrow := "▸"
			if m.expandedFlag(providerKey(row.provider)) {
				arrow = "▾"
			}
			out = append(out, line(indent+arrow+" "+row.provider))
		case accountRow:
			arrow := "→"
			if m.expandedFlag(accountNodeKey(row.account)) {
				arrow = "↓"
			}
			out = append(out, line(indent+arrow+" "+row.account))
		case folderRow:
			marker := "  "
			if row.folder == "Inbox" {
				marker = "> "
			}
			out = append(out, line(indent+marker+row.folder))
		}
	}
	return out
}
