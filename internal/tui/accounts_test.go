package tui_test

import (
	"context"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

type multiAccountStream struct {
	fakeSession
	accounts []string
	selected string
	synced   []string
}

func (s *multiAccountStream) Accounts() []string { return s.accounts }

func (s *multiAccountStream) UseAccount(address string) error {
	s.selected = address
	return nil
}

func (s *multiAccountStream) WalkInbox(ctx context.Context, yield func(google.InboxUpdate) bool) error {
	address := s.selected
	if address == "" {
		address = s.accounts[0]
	}
	s.synced = append(s.synced, address)
	mail := &google.MessageMetadata{ID: "id-" + address, Subject: "Mail for " + address}
	if !yield(google.InboxUpdate{Account: address, Headers: []*google.MessageMetadata{mail}, Replace: true, Restored: 1}) {
		return ctx.Err()
	}
	return nil
}

func TestAccountsAreListedByProviderAndSelectable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := &multiAccountStream{accounts: []string{"ana@example.invalid", "bruno@example.invalid"}}
	m := tui.New(ctx, s)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 130, Height: 30})
	for cmd := m.Init(); cmd != nil; {
		m, cmd = m.Update(runCmd(t, ctx, cmd))
	}
	checkView(t, m, []string{
		"GMAIL", "ana@example.invalid", "bruno@example.invalid", "Mail for ana@example.invalid",
		"Mail loaded successfully",
	}, nil)
	m, _ = typeText(m, "1")
	checkView(t, m, []string{"▾ GMAIL", "↑/↓ Account · Enter use"}, nil)
	for range 6 {
		m, _ = press(m, tea.KeyDown)
	}
	m, cmd := press(m, tea.KeyEnter)
	if cmd != nil {
		m, cmd = m.Update(runCmd(t, ctx, cmd))
	}
	if cmd == nil {
		t.Fatal("selecting an account did not start its sync")
	}
	for cmd != nil {
		m, cmd = m.Update(runCmd(t, ctx, cmd))
	}
	if s.selected != "bruno@example.invalid" {
		t.Fatalf("selected = %q", s.selected)
	}
	checkView(t, m, []string{"Mail for bruno@example.invalid", "Mailrail │ bruno@example.invalid"}, []string{"Mail for ana@example.invalid"})
	if len(s.synced) != 2 {
		t.Fatalf("syncs = %v", s.synced)
	}
}
