package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

func (m *model) messagePreview(width, height int) []string {
	rows := m.previewHeaders()
	if m.screen != detail && !m.hasLivePreview() || len(m.items) == 0 || m.items[m.cursor].unavailable {
		return rows
	}
	if m.bodyCancel != nil {
		return append(rows, "Loading message body…")
	}
	if m.bodyStatus != "" {
		return append(rows, m.bodyStatus)
	}
	if m.retryPreviewBlocked && m.bodyID == "" {
		return append(rows, "Preview paused until the account is verified.")
	}
	if strings.TrimSpace(m.body) == "" {
		return append(rows, "No readable message body.")
	}
	rows = append(rows, "Message body")
	if height <= len(rows) {
		return rows
	}
	lines := m.wrappedBody(width)
	visible := height - len(rows)
	start := min(m.bodyOffset, max(0, len(lines)-visible))
	return append(rows, lines[start:min(len(lines), start+visible)]...)
}

// setBody invalida el ajuste de línea cacheado al cambiar el contenido. El
// cuerpo HTML viaja con el texto: es el documento que el visor a pantalla
// completa puede abrir del mensaje que se está leyendo.
func (m *model) setBody(text, status string, styled styledMail, html string) {
	m.body, m.bodyStatus, m.styledBody, m.bodyHTML = text, status, styled, html
	m.bodyWidth, m.bodyLines = 0, nil
	m.viewerNotice = ""
}

func (m *model) previewHeaders() []string {
	if m.screen == inbox && m.visibleLayout() == compact && m.hasLivePreview() && len(m.items) > 0 && !m.items[m.cursor].unavailable {
		return nil
	}
	return m.messageHeaders()
}

func (m *model) wrappedBody(width int) []string {
	if width < 2 || m.body == "" {
		return nil
	}
	if m.bodyWidth != width {
		m.bodyWidth = width
		if len(m.styledBody.blocks) != 0 {
			m.bodyLines = m.styledBody.lines(width)
		} else {
			m.bodyLines = strings.Split(ansi.Wrap(m.body, width, ""), "\n")
		}
	}
	return m.bodyLines
}

func (m *model) bodyPageSize() int {
	_, _, _, height, _ := m.inboxDimensions()
	return max(1, height-len(m.previewHeaders())-1)
}

func (m *model) scrollBody(delta int) {
	_, width, _, _, _ := m.inboxDimensions()
	maxOffset := max(0, len(m.wrappedBody(width))-m.bodyPageSize())
	start := min(m.bodyOffset, maxOffset)
	m.bodyOffset = min(max(0, start+delta), maxOffset)
}
