package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// composeConnectOverlay conserva el espacio de trabajo y dibuja el diálogo sobre sus paneles.
func composeConnectOverlay(base []string, width, height int, title string, lines []string) string {
	width = max(0, width-1)
	if width == 0 || height == 0 {
		return ""
	}
	rows := make([]string, height)
	copy(rows, base)
	cardWidth := min(width, 56)
	if width >= 40 {
		cardWidth = min(width-4, 56)
	}
	contents := []string{}
	if cardWidth >= 38 {
		contents = append(contents, "┌"+padInboxText(" "+title+" ", cardWidth-2)+"┐")
		for _, line := range lines {
			contents = append(contents, "│ "+padInboxText(line, cardWidth-4)+" │")
		}
		contents = append(contents, "└"+strings.Repeat("─", cardWidth-2)+"┘")
	} else {
		contents = append(contents, title)
		contents = append(contents, lines...)
		contents = append(contents, strings.Repeat("─", cardWidth))
	}
	// En terminales bajas se mantiene al menos una fila de contexto cuando hay espacio.
	budget := max(0, height-2)
	if len(contents) > budget {
		contents = contents[:budget]
	}
	top := max(1, (height-len(contents))/2)
	left := (width - cardWidth) / 2
	for i, line := range contents {
		y := top + i
		if y >= height-1 {
			break
		}
		row := padInboxText(rows[y], width)
		skin := inboxBar
		if i > 0 && i <= len(lines) && strings.HasPrefix(lines[i-1], "> ") {
			skin = inboxActive
		}
		rows[y] = ansi.Cut(row, 0, left) + inboxBand(skin, line, cardWidth) + ansi.Cut(row, left+cardWidth, width)
	}
	return strings.Join(rows, "\n") + "\n"
}
