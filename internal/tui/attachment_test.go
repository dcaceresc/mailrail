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
		if id == unsafeID {
			return google.MessageMetadata{Subject: "Other subject"}, nil
		}
		if id != "valid-id" {
			t.Errorf("unexpected detail selection: %q", id)
		}
		return google.MessageMetadata{Subject: "Review\x1b[2J\nnotes", From: "Sender\u202e <test@example.invalid>", Date: "Tue\r 13 Jul"}, nil
	}}
	m := selectSaved(t, tui.New(context.Background(), s))
	m, cmd := press(m, tea.KeyEnter)
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Other subject", "Review [2J notes"}, []string{"Message ID", "valid-id", "\x1b[2J", "\u202e"})
	m, _ = typeText(m, "l")
	m, _ = press(m, tea.KeyDown)
	m, cmd = press(m, tea.KeyEnter)
	if cmd != nil {
		t.Fatal("opening cached headers issued a command")
	}
	checkView(t, m, []string{"Subject: Review [2J notes", "From: Sender", "Date: Tue  13 Jul"}, []string{"\x1b[2J", "\u202e", "Review\nnotes", "valid-id", "download attachment"})
	if details != 2 {
		t.Fatalf("detail reads = %d", details)
	}
	m, cmd = typeText(m, "2")
	if cmd != nil {
		t.Fatal("back refetched inbox")
	}
	checkView(t, m, []string{"> Sender"}, []string{"Subject:", "valid-id"})
}
