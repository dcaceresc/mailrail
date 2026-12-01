package tui_test

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

func TestSelectionAutomaticallyLoadsBodyAndHighlightsBothRows(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })
	var reads []string
	session := formattedSession{fakeSession: fakeSession{inbox: func(context.Context) ([]google.InboxMessage, error) {
		return []google.InboxMessage{{ID: "alpha"}, {ID: "beta"}}, nil
	}, metadata: func(_ context.Context, id string) (google.MessageMetadata, error) {
		return google.MessageMetadata{Subject: "Subject for " + id, From: "Team <team@example.invalid>"}, nil
	}}, read: func(id string) (google.FormattedMessage, error) {
		reads = append(reads, id)
		return google.FormattedMessage{HTML: "<p>Body for " + id + "</p>"}, nil
	}}
	m := selectSaved(t, tui.New(context.Background(), session))
	m, _ = m.Update(tea.WindowSizeMsg{Width: 135, Height: 34})
	m, cmd := press(m, tea.KeyEnter)
	m, cmd = m.Update(cmd())
	if cmd == nil {
		t.Fatal("opening inbox did not start initial preview")
	}
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Body for alpha"}, []string{"Body for beta"})
	m, cmd = press(m, tea.KeyDown)
	if cmd == nil {
		t.Fatal("selecting second mail did not start preview")
	}
	checkView(t, m, []string{"Loading message body"}, []string{"Body for alpha"})
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Body for beta"}, []string{"Body for alpha"})
	selected := 0
	for _, line := range strings.Split(m.View(), "\n") {
		if (strings.Contains(line, "> Team") || strings.Contains(line, "  Subject for beta")) && strings.Contains(line, "48;2;35;") {
			selected++
		}
	}
	if selected != 2 {
		t.Fatalf("expected highlighted sender and subject rows, got %d", selected)
	}
	m, cmd = press(m, tea.KeyEnter)
	if cmd != nil || strings.Join(reads, ",") != "alpha,beta" {
		t.Fatalf("focus refetched mail: %v", reads)
	}
	checkView(t, m, []string{"Body for beta"}, nil)
}
