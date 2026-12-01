package tui_test

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

func TestGmailMetadataAndTerminalSafety(t *testing.T) {
	const unsafeID = "id\x1b[2J\u202e123"
	details := 0
	s := fakeSession{inbox: func(context.Context) ([]google.InboxMessage, error) {
		return []google.InboxMessage{{ID: unsafeID}, {ID: "valid-id"}}, nil
	}, metadata: func(_ context.Context, id string) (google.MessageMetadata, error) {
		details++
		if id != "valid-id" {
			t.Errorf("unexpected detail selection: %q", id)
		}
		return google.MessageMetadata{Subject: "Review\x1b[2J\nnotes", From: "Sender\u202e <test@example.invalid>", Date: "Tue\r 13 Jul"}, nil
	}}
	m := selectSaved(t, tui.New(context.Background(), s))
	m, cmd := press(m, tea.KeyEnter)
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Message ID: id [2J 123"}, []string{"\x1b[2J", "\u202e"})
	if details != 0 {
		t.Fatal("inbox eagerly fetched metadata")
	}
	m, _ = press(m, tea.KeyDown)
	m, cmd = press(m, tea.KeyEnter)
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Subject: Review [2J notes", "From: Sender", "Date: Tue  13 Jul", "Message ID: valid-id"}, []string{"\x1b[2J", "\u202e", "Review\nnotes", "download attachment"})
	if details != 1 {
		t.Fatalf("detail reads = %d", details)
	}
	m, cmd = press(m, tea.KeyEsc)
	if cmd != nil {
		t.Fatal("back refetched inbox")
	}
	checkView(t, m, []string{"> Message ID: valid-id"}, []string{"Subject:"})
}
