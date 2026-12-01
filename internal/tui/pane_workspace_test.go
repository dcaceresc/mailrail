package tui_test

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/tui"
)

func TestWorkspacePaneFocusAndAccountHierarchy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m := selectSaved(t, tui.New(ctx, streamingSession{}))
	m, _ = m.Update(tea.WindowSizeMsg{Width: 135, Height: 30})
	m, cmd := press(m, tea.KeyEnter)
	for cmd != nil {
		m, cmd = m.Update(runCmd(t, ctx, cmd))
	}
	checkView(t, m, []string{"Mailrail │ ana@example.invalid", "▸ Inbox", "[?] Help"}, []string{"GMAIL ↓ ana@example.invalid"})
	lines := strings.Split(m.View(), "\n")
	provider, account, folder := -1, -1, -1
	for i, line := range lines {
		if strings.Contains(line, "GMAIL") {
			provider = i
		}
		if strings.Contains(line, "ana@example.invalid") && strings.Contains(line, "↓") {
			account = i
		}
		if strings.Contains(line, "> Inbox") {
			folder = i
		}
	}
	if !(provider >= 0 && provider < account && account < folder) {
		t.Fatalf("expected Gmail, account and child Inbox in the sidebar:\n%s", m.View())
	}
	m, cmd = press(m, tea.KeyTab)
	if cmd != nil {
		t.Fatal("moving focus requested data")
	}
	checkView(t, m, []string{"▸ Message headers"}, nil)
	m, _ = press(m, tea.KeyTab)
	checkView(t, m, []string{"▾ GMAIL"}, nil)
	m, _ = press(m, tea.KeyShiftTab)
	checkView(t, m, []string{"▸ Message headers"}, nil)
	m, _ = typeText(m, "1")
	checkView(t, m, []string{"▾ GMAIL"}, nil)
	m, _ = typeText(m, "2")
	checkView(t, m, []string{"▸ Inbox"}, nil)
	m, _ = typeText(m, "3")
	checkView(t, m, []string{"▸ Message headers"}, nil)
	m, _ = typeText(m, "2")
	checkView(t, m, []string{"▸ Inbox"}, []string{"Connect to Mailrail"})
}
