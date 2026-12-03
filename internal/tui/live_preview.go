package tui

import (
	"context"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
)

type formattedBodyReader interface {
	ReadFormattedMessage(context.Context, string) (google.FormattedMessage, error)
}
type plainBodyReader interface {
	MessageBody(context.Context, string) (string, error)
}

func (m *model) hasLivePreview() bool { _, ok := m.session.(formattedBodyReader); return ok }

func (m *model) clearBody() {
	if m.bodyCancel != nil {
		m.bodyCancel()
		m.bodyCancel = nil
	}
	m.bodyGeneration++
	m.bodyID, m.body, m.bodyStatus = "", "", ""
	m.bodyOffset, m.bodyWidth, m.bodyLines, m.styledBody, m.bodyHTML = 0, 0, nil, styledMail{}, ""
}

func (m *model) openMessage() tea.Cmd {
	m.screen, m.pane = detail, previewPane
	cmd := m.loadSelectedBody(false)
	if verify := m.verifyOpenMessage(); verify != nil {
		return tea.Batch(cmd, verify)
	}
	return cmd
}
func (m *model) closeMessage() {
	m.screen, m.pane = inbox, messagesPane
	if !m.hasLivePreview() {
		m.clearBody()
	}
}
func (m *model) autoPreview() tea.Cmd {
	if !m.hasLivePreview() {
		return nil
	}
	return m.loadSelectedBody(true)
}

func (m *model) loadSelectedBody(automatic bool) tea.Cmd {
	m.viewerNotice = ""
	if m.cursor >= len(m.items) || m.items[m.cursor].unavailable {
		m.clearBody()
		return nil
	}
	id := m.items[m.cursor].id
	if m.retryPreviewBlocked {
		if id != m.bodyID {
			m.clearBody()
		}
		return nil
	}
	if id == m.bodyID && (automatic || m.bodyStatus == "") {
		return nil
	}
	rich, hasRich := m.session.(formattedBodyReader)
	plain, hasPlain := m.session.(plainBodyReader)
	if !hasRich && !hasPlain {
		return nil
	}
	m.clearBody()
	m.bodyID = id
	if cached, ok := m.cachedBodies[id]; ok {
		m.body, m.styledBody, m.bodyHTML = cached.text, cached.styled, cached.html
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.bodyCancel = cancel
	gen := m.bodyGeneration
	return func() tea.Msg {
		if automatic {
			delay := time.NewTimer(90 * time.Millisecond)
			defer delay.Stop()
			select {
			case <-ctx.Done():
				return nil
			case <-delay.C:
			}
		}
		if ctx.Err() != nil {
			return nil
		}
		result := bodyLoaded{generation: gen}
		var body string
		var err error
		if hasRich {
			var message google.FormattedMessage
			message, err = rich.ReadFormattedMessage(ctx, id)
			if err == nil {
				result.styled = parseStyledMail(message.HTML)
				if result.text = result.styled.text(); result.text != "" {
					result.html = message.HTML
					return result
				}
				body, result.styled = message.Text, styledMail{}
			}
		} else {
			body, err = plain.MessageBody(ctx, id)
		}
		if err != nil {
			result.status = "Could not load message body. Enter to retry."
			return result
		}
		body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
		lines := strings.Split(body, "\n")
		for i, line := range lines {
			lines[i] = terminalText(line)
		}
		result.text = strings.Join(lines, "\n")
		return result
	}
}
