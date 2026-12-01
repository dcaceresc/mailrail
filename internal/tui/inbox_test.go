package tui_test

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

func TestInboxLayoutsKeepSelectionWithoutReadingAgain(t *testing.T) {
	reads := 0
	s := fakeSession{inbox: func(context.Context) ([]google.InboxMessage, error) {
		reads++
		return []google.InboxMessage{{ID: "first-id"}, {ID: "second-id"}}, nil
	}, metadata: func(_ context.Context, id string) (google.MessageMetadata, error) {
		return google.MessageMetadata{Subject: "Header for " + strings.TrimSuffix(id, "-id"), From: "Ana <ana@example.invalid>", Date: "Tue, 14 Apr 2026 09:42:00 -0300"}, nil
	}}
	m := selectSaved(t, tui.New(context.Background(), s))
	m, _ = m.Update(tea.WindowSizeMsg{Width: 140, Height: 24})
	m, cmd := press(m, tea.KeyEnter)
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Mailrail", "Subject: Header for first", "─"}, []string{"first-id", "second-id"})
	if strings.Index(m.View(), "─") >= strings.Index(m.View(), "Message headers") {
		t.Fatalf("stacked preview is not below the list:\n%s", m.View())
	}
	m, _ = press(m, tea.KeyDown)
	for _, layout := range []string{"Layout 3: Compact", "Layout 1: Three panes", "Layout 2: Stacked"} {
		m, cmd = typeText(m, "l")
		if cmd != nil {
			t.Fatal("switching layout issued a command")
		}
		m, _ = typeText(m, "?")
		checkView(t, m, []string{layout}, nil)
		m, _ = press(m, tea.KeyEsc)
		checkView(t, m, []string{"> Ana <ana@example.invalid>"}, nil)
		if strings.Contains(layout, "Compact") {
			checkView(t, m, nil, []string{"Subject:"})
			m, cmd = press(m, tea.KeyEnter)
			if cmd != nil {
				t.Fatal("opening cached headers issued a command")
			}
			checkView(t, m, []string{"Subject: Header for second"}, []string{"Header for first"})
			m, _ = typeText(m, "2")
			checkView(t, m, []string{"> Ana <ana@example.invalid>"}, []string{"Subject:"})
		} else {
			checkView(t, m, []string{"Subject: Header for second"}, []string{"Subject: Header for first"})
			if strings.Contains(layout, "Three panes") {
				checkView(t, m, []string{"│ Message headers", "> Inbox", "─"}, nil)
				m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
				checkView(t, m, []string{"> Ana <ana@example.in...> 09:42 │"}, nil)
				m, _ = m.Update(tea.WindowSizeMsg{Width: 140, Height: 24})
			}
		}
	}
	m, _ = m.Update(tea.WindowSizeMsg{Width: 50, Height: 12})
	checkView(t, m, []string{"Mailrail", "> Ana"}, []string{"Message headers"})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 140, Height: 24})
	checkView(t, m, []string{"Mailrail", "Subject: Header for second"}, nil)
	if reads != 1 {
		t.Fatalf("inbox reads = %d, want 1", reads)
	}
}

func TestInboxListShowsSenderTimeAndEllipsizedSubject(t *testing.T) {
	s := fakeSession{inbox: func(context.Context) ([]google.InboxMessage, error) {
		return []google.InboxMessage{{ID: "hidden-api-id"}}, nil
	}, metadata: func(context.Context, string) (google.MessageMetadata, error) {
		return google.MessageMetadata{From: `"Ana Silva" <ana@example.invalid>`, Date: "Tue, 14 Apr 2026 09:42:00 -0300", Subject: strings.Repeat("界", 70)}, nil
	}}
	m := selectSaved(t, tui.New(context.Background(), s))
	m, _ = m.Update(tea.WindowSizeMsg{Width: 52, Height: 16})
	m, cmd := press(m, tea.KeyEnter)
	m = deliver(t, m, cmd)
	m, _ = typeText(m, "l")
	lines := strings.Split(strings.TrimSuffix(m.View(), "\n"), "\n")
	found := false
	for i, line := range lines {
		if lipgloss.Width(line) >= 52 {
			t.Errorf("line reaches terminal edge: %q", line)
		}
		if strings.Contains(line, "Ana Silva") {
			found = true
			if !strings.HasPrefix(line, "> Ana Silva <ana@example.invalid>") || !strings.HasSuffix(line, "09:42") || lipgloss.Width(line) != 51 {
				t.Errorf("sender or time misaligned: %q", line)
			}
			if i+1 >= len(lines) || !strings.HasPrefix(lines[i+1], "  界") || !strings.HasSuffix(lines[i+1], "...") {
				t.Errorf("missing truncated subject immediately below sender: %q", lines)
			}
		}
	}
	if !found || len(lines) > 16 {
		t.Fatalf("unexpected inbox frame: %q", lines)
	}
	checkView(t, m, nil, []string{"hidden-api-id", "Message ID"})
}
