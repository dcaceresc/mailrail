package tui_test

import (
	"context"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

type diskStream struct{ fakeSession }

func (diskStream) WalkInbox(_ context.Context, yield func(google.InboxUpdate) bool) error {
	a := &google.MessageMetadata{ID: "old", Subject: "Stored mail"}
	b := &google.MessageMetadata{ID: "new", Subject: "New mail"}
	for _, u := range []google.InboxUpdate{
		{Account: "user@example.invalid", Headers: []*google.MessageMetadata{a}, Replace: true, Restored: 1},
		{Headers: []*google.MessageMetadata{b}},
		{Headers: []*google.MessageMetadata{b, a}, Replace: true},
		{BodiesTotal: 2, BodiesSaved: 1},
		{BodiesTotal: 2, BodiesSaved: 2},
	} {
		if !yield(u) {
			break
		}
	}
	return nil
}
func TestDiskRestorationAndBodySyncAreVisibleWithoutDuplicatingRows(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m := tui.New(ctx, diskStream{})
	m, _ = m.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
	cmd := m.Init()
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	checkView(t, m, []string{"Mailrail │ user@example.invalid", "Stored mail", "Restored 1 from disk · Checking Inbox"}, []string{"New mail"})
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	checkView(t, m, []string{"New mail", "Subject: Stored mail", "Restored 1 from disk"}, []string{"3 loaded"})
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	checkView(t, m, []string{"1/2 bodies on disk"}, nil)
	m, cmd = m.Update(runCmd(t, ctx, cmd))
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"2 messages loaded · 2/2 bodies on disk"}, []string{"Checking Inbox"})
}
