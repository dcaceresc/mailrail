package tui_test

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

func TestInboxFiltersCurrentPageWithoutNetwork(t *testing.T) {
	reads := 0
	s := fakeSession{inbox: func(context.Context) ([]google.InboxMessage, error) {
		reads++
		return []google.InboxMessage{{ID: "first-id"}, {ID: "second-id"}}, nil
	}, metadata: func(_ context.Context, id string) (google.MessageMetadata, error) {
		if id == "first-id" {
			return google.MessageMetadata{From: "Ana <ana@example.invalid>", Subject: "Scheduling"}, nil
		}
		return google.MessageMetadata{From: "Sam <sam@example.invalid>", Subject: "Release notes"}, nil
	}}
	m := selectSaved(t, tui.New(context.Background(), s))
	m, cmd := press(m, tea.KeyEnter)
	m = deliver(t, m, cmd)
	m, _ = typeText(m, "/")
	m, cmd = typeText(m, "SAM@EXAMPLE")
	if cmd != nil || reads != 1 {
		t.Fatal("filter triggered Gmail request")
	}
	checkView(t, m, []string{"Filter: SAM@EXAMPLE", "Release notes", "1 match"}, []string{"Scheduling"})
	m, _ = press(m, tea.KeyEnter)
	checkView(t, m, []string{"Release notes"}, []string{"Scheduling"})
	m, _ = typeText(m, "/")
	m, _ = typeText(m, "missing")
	checkView(t, m, []string{"No messages match this filter"}, []string{"Scheduling", "Release notes"})
	m, _ = press(m, tea.KeyEsc)
	checkView(t, m, []string{"Release notes"}, []string{"Scheduling", "missing"})
	m, _ = typeText(m, "/")
	m, _ = press(m, tea.KeyEnter)
	checkView(t, m, []string{"Scheduling", "Release notes"}, []string{"Filter: SAM@EXAMPLE"})
	m, _ = typeText(m, "/")
	m, _ = typeText(m, "scheduling")
	m, _ = press(m, tea.KeyEnter)
	checkView(t, m, []string{"Scheduling"}, []string{"Release notes"})
	if reads != 1 {
		t.Fatalf("got %d Gmail reads", reads)
	}
}
