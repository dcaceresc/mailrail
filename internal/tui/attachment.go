package tui

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
)

// terminalText keeps provider data on one line and excludes terminal and bidi controls.
func terminalText(value string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, value)
}

func (m *model) fit(line string) string {
	if m.width == 0 {
		return line
	}
	return lipgloss.NewStyle().MaxWidth(m.width).Render(line)
}

func (m *model) View() string {
	if m.screen == connecting && m.authorizationURL != "" {
		return m.authorizationView()
	}
	var out strings.Builder
	line := func(value string) { fmt.Fprintln(&out, m.fit(value)) }
	line("Mailrail — Gmail read-only")
	switch m.screen {
	case setup:
		line("")
		if m.session == nil {
			line("Build not configured")
			line("Get a Gmail-enabled build.")
			line("Ask your admin or distributor.")
			line("")
			line("Ctrl+C quit")
			break
		}
		line("Read mail, never send or edit.")
		connect, saved := "> ", "  "
		if m.useSaved {
			connect, saved = saved, connect
		}
		line(connect + "Connect Gmail")
		line(saved + "Use saved session")
		// Keep two status rows so recovery doesn't move the action footer.
		status, hint := "Connect opens your browser.", ""
		if m.status != "" {
			status, hint, _ = strings.Cut(m.status, "\n")
		}
		line(status)
		line(hint)
		line("↑/↓ Tab · Enter · Ctrl+C quit")
	case connecting:
		line("")
		if m.signingIn {
			line("Waiting for Google sign-in…")
			line("Finish in your browser.")
		} else {
			line("Opening your saved session…")
			line("No browser needed.")
		}
		line("")
		line("Esc cancel · Ctrl+C quit")
	case inbox:
		line("Gmail Inbox — First page (up to 25 messages)")
		if len(m.items) == 0 {
			line("No messages.")
		} else {
			rows := len(m.items)
			if m.height > 0 {
				rows = min(rows, max(1, m.height-5))
			}
			start := max(0, m.cursor-rows+1)
			for i := start; i < start+rows; i++ {
				prefix := "  "
				if i == m.cursor {
					prefix = "> "
				}
				line(prefix + "Message ID: " + terminalText(m.items[i].ID))
			}
			line(fmt.Sprintf("Message %d of %d on this page", m.cursor+1, len(m.items)))
		}
		line("↑/↓ select · Enter details · r refresh · Esc setup · q quit")
	case detail:
		line("Gmail Inbox — Message headers")
		line("Message ID: " + terminalText(m.items[m.cursor].ID))
		switch {
		case m.cancel != nil:
			line("Loading message details…")
		case m.status != "":
			line(m.status)
		default:
			line("Subject: " + terminalText(m.metadata.Subject))
			line("From: " + terminalText(m.metadata.From))
			line("Date: " + terminalText(m.metadata.Date))
		}
		line("Esc back · q quit")
	}
	return out.String()
}
