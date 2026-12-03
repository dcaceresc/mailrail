package tui

import tea "github.com/charmbracelet/bubbletea"

const maxCachedBodies = 16

type cachedBody struct {
	text   string
	styled styledMail
	// html es el cuerpo HTML del mensaje, para el visor a pantalla completa.
	html string
}

func (m *model) keepBody(msg bodyLoaded) {
	if msg.status != "" || m.bodyID == "" || len(msg.text) > maxMailText {
		return
	}
	if m.cachedBodies == nil {
		m.cachedBodies = make(map[string]cachedBody)
	}
	if _, exists := m.cachedBodies[m.bodyID]; !exists {
		if len(m.bodyOrder) == maxCachedBodies {
			delete(m.cachedBodies, m.bodyOrder[0])
			m.bodyOrder = m.bodyOrder[1:]
		}
		m.bodyOrder = append(m.bodyOrder, m.bodyID)
	}
	m.cachedBodies[m.bodyID] = cachedBody{text: msg.text, styled: msg.styled, html: msg.html}
}

func (m *model) showConnectModal() {
	m.screen = setup
	m.useSaved = m.cacheReady
	m.status = ""
	m.accountCollapsed = false
}

func (m *model) resumeInbox() tea.Cmd {
	if !m.cacheReady {
		return m.loadInbox(false)
	}
	m.screen, m.status, m.pane = inbox, "", messagesPane
	m.switchAccount = false
	return m.autoPreview()
}
