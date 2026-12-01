package tui_test

import (
	"context"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

type streamingSession struct{ fakeSession }

func (streamingSession) WalkInbox(_ context.Context, yield func(google.InboxUpdate) bool) error {
	if !yield(google.InboxUpdate{Account: "ana@example.invalid"}) {
		return nil
	}
	if !yield(google.InboxUpdate{Headers: []*google.MessageMetadata{{ID: "one", Subject: "Page one"}}}) {
		return nil
	}
	yield(google.InboxUpdate{Headers: []*google.MessageMetadata{{ID: "two", Subject: "Page two"}}})
	return nil
}
func TestInboxReportsBackgroundProgressAndAccount(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m := selectSaved(t, tui.New(ctx, streamingSession{}))
	m, _ = m.Update(tea.WindowSizeMsg{Width: 135, Height: 34})
	m, cmd := press(m, tea.KeyEnter)
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	checkView(t, m, []string{"Mailrail │ ana@example.invalid", "Loading Inbox… 0 loaded"}, []string{"Gmail Inbox —", "Page one"})
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	checkView(t, m, []string{"Page one", "Loading Inbox… 1 loaded"}, []string{"Page two"})
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	checkView(t, m, []string{"Page one", "Page two", "Loading Inbox… 2 loaded"}, nil)
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	if cmd != nil {
		t.Fatal("completed walk returned another read")
	}
	checkView(t, m, []string{"2 messages loaded", "Mailrail │ ana@example.invalid"}, []string{"Loading Inbox", "First page"})
	m, _ = typeText(m, "a")
	checkView(t, m, []string{"▾ GMAIL", "↓ ana@example.invalid", "> Inbox"}, nil)
	m, _ = press(m, tea.KeyDown)
	m, _ = press(m, tea.KeyLeft)
	checkView(t, m, []string{"→ ana@example.invalid"}, []string{"> Inbox"})
	m, _ = press(m, tea.KeyRight)
	m, _ = typeText(m, "2")
	checkView(t, m, []string{"▸ Inbox", "↓ ana@example.invalid"}, []string{"Space expand/collapse"})
}
