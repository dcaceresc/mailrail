package tui_test

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

type formattedSession struct {
	fakeSession
	read func(string) (google.FormattedMessage, error)
}

func (s formattedSession) ReadFormattedMessage(_ context.Context, id string) (google.FormattedMessage, error) {
	return s.read(id)
}

func TestRichPreviewRendersSelectedMailAndUsesPlainFallback(t *testing.T) {
	reads := 0
	s := formattedSession{fakeSession: fakeSession{inbox: func(context.Context) ([]google.InboxMessage, error) {
		return []google.InboxMessage{{ID: "rich"}, {ID: "plain"}}, nil
	}, metadata: func(_ context.Context, id string) (google.MessageMetadata, error) {
		return google.MessageMetadata{Subject: "Hand-off", From: "Ana <ana@example.invalid>"}, nil
	}}, read: func(id string) (google.FormattedMessage, error) {
		reads++
		if id == "rich" {
			return google.FormattedMessage{HTML: `<h2>Release briefing</h2><p><strong>Deployment</strong> starts at nine.</p><script>do not display</script>`, Text: "alternate copy"}, nil
		}
		return google.FormattedMessage{HTML: `<img src="https://example.invalid/pixel">`, Text: "Plain alternative"}, nil
	}}
	m := selectSaved(t, tui.New(context.Background(), s))
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m, cmd := press(m, tea.KeyEnter)
	m, cmd = m.Update(cmd())
	if reads != 0 {
		t.Fatal("listing synchronously loaded a body")
	}
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Release briefing", "Deployment starts at nine."}, []string{"<strong>", "alternate copy", "do not display"})
	m, cmd = press(m, tea.KeyDown)
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Plain alternative"}, []string{"example.invalid/pixel", "Release briefing"})
	if reads != 2 {
		t.Fatalf("got %d body reads", reads)
	}
}
