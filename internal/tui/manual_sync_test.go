package tui_test

import (
	"context"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

type quietSyncStream struct {
	fakeSession
	attempts int
}

func (s *quietSyncStream) WalkInbox(ctx context.Context, yield func(google.InboxUpdate) bool) error {
	s.attempts++
	mail := &google.MessageMetadata{ID: "kept", Subject: "Kept mail"}
	if s.attempts > 1 {
		mail = &google.MessageMetadata{ID: "kept2", Subject: "Synced again"}
	}
	if !yield(google.InboxUpdate{Account: "owner@example.invalid", Headers: []*google.MessageMetadata{mail}, Replace: true, Restored: 1}) {
		return ctx.Err()
	}
	return nil
}

// r sincroniza sin abandonar la bandeja ni pedir la conexión otra vez.
func TestManualSyncKeepsWorkspaceWithoutConnectionModal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := &quietSyncStream{}
	m := tui.New(ctx, s)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 26})
	for cmd := m.Init(); cmd != nil; {
		m, cmd = m.Update(runCmd(t, ctx, cmd))
	}
	checkView(t, m, []string{"Mailrail │ owner@example.invalid", "Kept mail"}, []string{"Connect to Mailrail", "[r] Retry sync"})
	m, cmd := typeText(m, "r")
	if cmd == nil {
		t.Fatal("r did not start a sync")
	}
	checkView(t, m, []string{"Kept mail"}, []string{"Connect to Mailrail", "Connect Gmail"})
	for cmd != nil {
		m, cmd = m.Update(runCmd(t, ctx, cmd))
	}
	checkView(t, m, []string{"Mailrail │ owner@example.invalid", "Synced again"}, []string{"Connect to Mailrail"})
	if s.attempts != 2 {
		t.Fatalf("attempts = %d", s.attempts)
	}
}
