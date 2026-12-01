package tui_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

func TestWorkspaceShortcutsOnlyAppearInHelp(t *testing.T) {
	s := fakeSession{inbox: func(context.Context) ([]google.InboxMessage, error) {
		return []google.InboxMessage{{ID: "Example mail"}}, nil
	}}
	m := selectSaved(t, tui.New(context.Background(), s))
	m, _ = m.Update(tea.WindowSizeMsg{Width: 105, Height: 27})
	m, cmd := press(m, tea.KeyEnter)
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Mailrail", "[?] Help", "▸ Inbox"}, []string{"Focus:", "Layout 2", "Tab focus", "l layout", "r refresh"})
	before := m.View()
	m, cmd = typeText(m, "?")
	if cmd != nil {
		t.Fatal("help started a command")
	}
	checkView(t, m, []string{"Mailrail Help", "Tab / Shift+Tab", "1 / 2 / 3", "Connect another account"}, nil)
	m, cmd = press(m, tea.KeyEsc)
	if cmd != nil || m.View() != before {
		t.Fatal("closing help changed the workspace")
	}
}

func TestStartupRestoresSavedSessionWithoutConnectionDialog(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m := tui.New(ctx, streamingSession{})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 25})
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("initialized workspace did not try the saved session")
	}
	checkView(t, m, []string{"Mailrail", "Loading Inbox"}, []string{"Connect to Mailrail", "Opening your saved session"})
	for cmd != nil {
		m, cmd = m.Update(runCmd(t, ctx, cmd))
	}
	before := m.View()
	checkView(t, m, []string{"Mailrail │ ana@example.invalid", "Page one"}, []string{"Connect to Mailrail"})
	m, cmd = typeText(m, "c")
	if cmd != nil {
		t.Fatal("opening account change started sign-in without Enter")
	}
	checkView(t, m, []string{"Connect another account", "> Connect Gmail"}, []string{"Page one"})
	m, cmd = press(m, tea.KeyEsc)
	if cmd != nil || m.View() != before {
		t.Fatal("cancel changed or reloaded the saved account")
	}
}

func TestStartupWithoutSavedSessionOffersConnect(t *testing.T) {
	s := fakeSession{inbox: func(context.Context) ([]google.InboxMessage, error) { return nil, errors.New("no session") }}
	m := tui.New(context.Background(), s)
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("startup skipped saved session check")
	}
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Connect to Mailrail", "> Connect Gmail"}, []string{"Could not open Gmail Inbox"})
}

func TestWorkspaceFrameKeepsHeaderAndEscapeDoesNotNavigate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m := tui.New(ctx, streamingSession{})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 101, Height: 24})
	cmd := m.Init()
	for cmd != nil {
		m, cmd = m.Update(runCmd(t, ctx, cmd))
	}
	rows := strings.Split(m.View(), "\n")
	if len(rows) != 24 || rows[0] != "Mailrail │ ana@example.invalid" {
		t.Errorf("frame would clip its title: %d lines; first=%q", len(rows), rows[0])
	}
	for _, key := range []string{"1", "3", "2"} {
		m, cmd = typeText(m, key)
		if cmd != nil {
			t.Fatal("synthetic pane focus performed a provider request")
		}
		before := m.View()
		m, cmd = press(m, tea.KeyEsc)
		if cmd != nil || m.View() != before {
			t.Errorf("Esc changed the workspace in pane %s", key)
		}
	}
}
