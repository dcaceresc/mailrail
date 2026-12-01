package tui_test

import (
	"context"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

type refreshSession struct {
	fakeSession
	body      string
	refreshed int
}

func (s *refreshSession) ReadFormattedMessage(context.Context, string) (google.FormattedMessage, error) {
	return google.FormattedMessage{Text: s.body}, nil
}

func (s *refreshSession) RefreshBody(context.Context, string) (google.FormattedMessage, error) {
	s.refreshed++
	s.body = "Updated copy"
	return google.FormattedMessage{Text: s.body}, nil
}

// Abrir un correo reverifica solo ese mensaje, no la bandeja completa.
func TestOpeningMessageRechecksOnlyThatMessage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := &refreshSession{body: "First copy", fakeSession: fakeSession{
		inbox: func(context.Context) ([]google.InboxMessage, error) {
			return []google.InboxMessage{{ID: "kept"}}, nil
		},
		metadata: func(context.Context, string) (google.MessageMetadata, error) {
			return google.MessageMetadata{Subject: "Kept mail", From: "Ana <ana@example.invalid>"}, nil
		},
	}}
	m := tui.New(ctx, s)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 110, Height: 28})
	cmd := m.Init()
	for cmd != nil {
		m, cmd = m.Update(runCmd(t, ctx, cmd))
	}
	checkView(t, m, []string{"First copy"}, []string{"Updated copy"})
	if s.refreshed != 0 {
		t.Fatalf("selection alone refreshed the body %d times", s.refreshed)
	}
	m, cmd = press(m, tea.KeyEnter)
	if cmd == nil {
		t.Fatal("opening the message did not schedule a verification")
	}
	msg := cmd()
	parts := []tea.Msg{msg}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, b := range batch {
			parts = append(parts, b)
		}
	}
	for _, part := range parts {
		if part == nil {
			continue
		}
		m, _ = m.Update(part)
	}
	checkView(t, m, []string{"Updated copy"}, []string{"First copy"})
	if s.refreshed != 1 {
		t.Fatalf("refreshes = %d, want exactly one message", s.refreshed)
	}
}
