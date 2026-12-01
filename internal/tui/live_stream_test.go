package tui_test

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

type liveStreamingSession struct {
	streamingSession
	read func(string)
}

func (s liveStreamingSession) ReadFormattedMessage(_ context.Context, id string) (google.FormattedMessage, error) {
	s.read(id)
	return google.FormattedMessage{Text: "Preview " + id}, nil
}

func TestPreviewDoesNotInterruptBackgroundPagesAndCancelsOldSelection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var reads []string
	m := selectSaved(t, tui.New(ctx, liveStreamingSession{read: func(id string) { reads = append(reads, id) }}))
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 27})
	m, cmd := press(m, tea.KeyEnter)
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	batch, ok := runCmd(t, ctx, cmd).(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatal("page and preview were not independently scheduled")
	}
	m = deliver(t, m, batch[1])
	checkView(t, m, []string{"Preview one", "1 loaded"}, nil)
	m, cmd = m.Update(runCmd(t, ctx, batch[0]))
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Preview one", "Page two", "2 messages loaded"}, nil)
	m, early := press(m, tea.KeyDown)
	m, latest := press(m, tea.KeyUp)
	if event := runCmd(t, ctx, early); event != nil {
		t.Fatal("superseded preview still delivered a result")
	}
	if latest != nil {
		t.Fatal("returning to cached preview issued a command")
	}
	if got := strings.Join(reads, ","); got != "one" {
		t.Fatalf("superseded selection fetched unexpectedly: %s", got)
	}
	m, _ = typeText(m, "l")
	checkView(t, m, []string{"Preview one", "Page one"}, nil)
}
