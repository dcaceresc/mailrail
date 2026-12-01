package tui_test

import (
	"context"
	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
	"strings"
	"testing"
)

type bodySession struct {
	fakeSession
	read func(string) (string, error)
}

func (s bodySession) MessageBody(_ context.Context, id string) (string, error) { return s.read(id) }

func TestOpenBodyInStackedPreview(t *testing.T) {
	calls := 0
	s := bodySession{fakeSession: fakeSession{inbox: func(context.Context) ([]google.InboxMessage, error) {
		return []google.InboxMessage{{ID: "private-id"}}, nil
	}}, read: func(id string) (string, error) {
		calls++
		if id != "private-id" {
			t.Fatal("wrong message")
		}
		return "First line\nSecond\x1b[2J\u202eline\nThe rollout checklist is ready for review.\n" + strings.Repeat("Middle line\n", 12) + "Last line", nil
	}}
	m := selectSaved(t, tui.New(context.Background(), s))
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m, cmd := press(m, tea.KeyEnter)
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"▸ Inbox"}, []string{"First line"})
	m, cmd = press(m, tea.KeyEnter)
	checkView(t, m, []string{"Loading message body"}, []string{"First line"})
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"▸ Message headers", "First line", "Second [2J line"}, []string{"\x1b[2J", "\u202e"})
	for range 4 {
		m, cmd = press(m, tea.KeyPgDown)
		if cmd != nil {
			t.Fatal("scrolling fetched the message again")
		}
	}
	checkView(t, m, []string{"Last line"}, []string{"First line"})
	m, cmd = typeText(m, "2")
	if cmd != nil || calls != 1 {
		t.Fatalf("back issued a command or changed the count: %d", calls)
	}
	checkView(t, m, []string{"▸ Inbox"}, []string{"First line"})
	m, _ = typeText(m, "l")
	m, _ = typeText(m, "l")
	m, cmd = press(m, tea.KeyEnter)
	if cmd != nil || calls != 1 {
		t.Fatal("returning to cached body issued a command")
	}
	checkView(t, m, []string{"│ ▸ Message headers", "review."}, nil)
}
