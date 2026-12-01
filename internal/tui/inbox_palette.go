package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Paleta oscura de la maqueta de Thunderbird adaptada a la cuadrícula de terminal.
var (
	inboxCanvas = lipgloss.NewStyle().Foreground(lipgloss.Color("#f5f6f7")).Background(lipgloss.Color("#18191d"))
	inboxRail   = inboxCanvas.Background(lipgloss.Color("#24252a"))
	inboxBar    = inboxCanvas.Background(lipgloss.Color("#2a2b30")).Bold(true)
	inboxStatus = inboxBar.Foreground(lipgloss.Color("#b9bdc7")).Bold(false)
	inboxActive = inboxCanvas.Foreground(lipgloss.Color("#a1d8ff")).Background(lipgloss.Color("#233b50")).Bold(true)
	inboxRule   = inboxCanvas.Foreground(lipgloss.Color("#626672"))
)

func inboxBand(style lipgloss.Style, text string, width int) string {
	text = clipInboxText(text, width)
	if style.Render("x") == "x" {
		return text
	}
	if strings.ContainsRune(text, '\x1b') {
		return text + style.Render(strings.Repeat(" ", max(0, width-lipgloss.Width(text))))
	}
	return style.Render(padInboxText(text, width))
}

func inboxSurface(rows []string, width, height int, style lipgloss.Style) []string {
	out := make([]string, height)
	for i := range out {
		var text string
		if i < len(rows) {
			text = rows[i]
		}
		row := style
		switch {
		case strings.HasPrefix(text, "> "):
			row = inboxActive
		case text == "Gmail" || text == "Message headers" || text == "Message body":
			row = inboxBar
		}
		out[i] = inboxBand(row, text, width)
	}
	return out
}
