package tui_test

import (
	"context"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

func TestConnectionShowsWorkspaceBeforeInboxReadAndReusesSavedHeaders(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reads := 0
	gate := make(chan struct{})
	s := fakeSession{login: func(context.Context, func(string) error) error { return nil }, inbox: func(ctx context.Context) ([]google.InboxMessage, error) {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		reads++
		return []google.InboxMessage{{ID: "Synthetic subject"}}, nil
	}}
	m := tui.New(ctx, s)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 26})
	checkView(t, m, []string{"Mailrail", "Connect to Mailrail", "│", "Connect Gmail", "Inbox"}, []string{"Read mail, never send or edit."})
	m, cmd := press(m, tea.KeyEnter)
	checkView(t, m, []string{"Mailrail", "Waiting for Google sign-in"}, nil)
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	if cmd == nil {
		t.Fatal("authorization did not schedule the inbox separately")
	}
	checkView(t, m, []string{"Mailrail", "Loading Inbox…"}, []string{"Waiting for Google sign-in", "Synthetic subject"})
	close(gate)
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Synthetic subject"}, []string{"Connect to Mailrail"})
	m, _ = typeText(m, "c")
	m, _ = press(m, tea.KeyTab)
	checkView(t, m, []string{"Connect another account", "> Use saved session"}, []string{"Synthetic subject"})
	m, cmd = press(m, tea.KeyEnter)
	if cmd != nil || reads != 1 {
		t.Fatalf("saved session started another inbox read, reads=%d", reads)
	}
	checkView(t, m, []string{"Synthetic subject"}, []string{"Connect to Mailrail"})
}

func TestConnectModalDoesNotRestartInFlightInbox(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m := selectSaved(t, tui.New(ctx, streamingSession{}))
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 26})
	m, cmd := press(m, tea.KeyEnter)
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	m, next := m.Update(runCmd(t, ctx, cmd))
	m, cmd = typeText(m, "c")
	if cmd != nil {
		t.Fatal("opening connection dialog scheduled a request")
	}
	m, _ = press(m, tea.KeyTab)
	m, next = m.Update(runCmd(t, ctx, next))
	checkView(t, m, []string{"Connect another account", "> Use saved session"}, []string{"Page one", "Page two", "ana@example.invalid"})
	m, cmd = press(m, tea.KeyEnter)
	if cmd != nil {
		t.Fatal("resuming restarted the stream")
	}
	checkView(t, m, []string{"Page one", "Page two", "Loading Inbox… 2 loaded"}, nil)
	m = deliver(t, m, next)
	checkView(t, m, []string{"2 messages loaded"}, []string{"Loading Inbox"})
}

func TestNewConnectionReplacesOldAccountCache(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reads, signIns := 0, 0
	s := fakeSession{login: func(context.Context, func(string) error) error { signIns++; return nil }, inbox: func(context.Context) ([]google.InboxMessage, error) {
		reads++
		if reads == 1 {
			return []google.InboxMessage{{ID: "Previous account mail"}}, nil
		}
		return []google.InboxMessage{{ID: "New account mail"}}, nil
	}}
	m := selectSaved(t, tui.New(ctx, s))
	m, cmd := press(m, tea.KeyEnter)
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Previous account mail"}, nil)
	m, _ = typeText(m, "c")
	m, cmd = press(m, tea.KeyEnter)
	checkView(t, m, []string{"Waiting for Google sign-in"}, []string{"Previous account mail"})
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	checkView(t, m, []string{"Loading Inbox"}, []string{"Previous account mail"})
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"New account mail"}, []string{"Previous account mail"})
	if reads != 2 || signIns != 1 {
		t.Fatalf("unexpected provider traffic: reads=%d signIns=%d", reads, signIns)
	}
}
