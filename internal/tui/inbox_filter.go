package tui

import (
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *model) applyFilter() {
	id := ""
	if m.cursor < len(m.items) {
		id = m.items[m.cursor].id
	}
	query := strings.ToLower(strings.TrimSpace(m.filter))
	if query == "" {
		m.items = m.page
	} else {
		m.items = make([]inboxEntry, 0, len(m.page))
		for _, item := range m.page {
			if item.matchesInboxFilter(query) {
				m.items = append(m.items, item)
			}
		}
	}
	m.cursor = 0
	if id != "" {
		for i, item := range m.items {
			if item.id == id {
				m.cursor = i
				break
			}
		}
	}
}

func (item inboxEntry) matchesInboxFilter(query string) bool {
	return !item.unavailable && strings.Contains(strings.ToLower(item.from+" "+item.subject), query)
}

func (m *model) startFilter() {
	m.filterBefore = m.filter
	m.filter, m.filterEditing = "", true
	m.applyFilter()
}
func (m *model) filterKey(key tea.KeyMsg) {
	switch key.Type {
	case tea.KeyEsc:
		m.filter, m.filterEditing = m.filterBefore, false
	case tea.KeyEnter:
		m.filterEditing = false
	case tea.KeyBackspace, tea.KeyDelete:
		_, size := utf8.DecodeLastRuneInString(m.filter)
		m.filter = m.filter[:len(m.filter)-size]
	case tea.KeyRunes, tea.KeySpace:
		text := terminalText(string(key.Runes))
		if text == "" && key.Type == tea.KeySpace {
			text = " "
		}
		for _, r := range text {
			if len(m.filter)+utf8.RuneLen(r) > 256 {
				break
			}
			m.filter += string(r)
		}
	default:
		return
	}
	m.applyFilter()
}
