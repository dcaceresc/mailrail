package tui

import (
	"context"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
)

// bodyRefresher vuelve a verificar un único mensaje al abrirlo.
type bodyRefresher interface {
	RefreshBody(context.Context, string) (google.FormattedMessage, error)
}

type bodyVerified struct {
	generation       uint64
	id, text, status string
	styled           styledMail
	html             string
}

// verifyOpenMessage revalida solo el correo abierto, no la bandeja completa.
func (m *model) verifyOpenMessage() tea.Cmd {
	refresher, ok := m.session.(bodyRefresher)
	if !ok || m.bodyID == "" || strings.TrimSpace(m.body) == "" || m.bodyCancel != nil {
		return nil
	}
	if !m.hasLivePreview() {
		return nil
	}
	id, gen := m.bodyID, m.bodyGeneration
	ctx := m.ctx
	return func() tea.Msg {
		body, err := refresher.RefreshBody(ctx, id)
		if err != nil {
			return nil
		}
		result := bodyVerified{generation: gen, id: id}
		result.styled = parseStyledMail(body.HTML)
		result.text = result.styled.text()
		if result.text != "" {
			result.html = body.HTML
		} else {
			result.styled = styledMail{}
			text := strings.ReplaceAll(strings.ReplaceAll(body.Text, "\r\n", "\n"), "\r", "\n")
			lines := strings.Split(text, "\n")
			for i, line := range lines {
				lines[i] = terminalText(line)
			}
			result.text = strings.Join(lines, "\n")
		}
		return result
	}
}
