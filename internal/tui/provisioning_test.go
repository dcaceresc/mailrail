package tui

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	tea "github.com/charmbracelet/bubbletea"
)

func TestPackagedProvisioning(t *testing.T) {
	const marker = "private-provisioning-value"
	for _, tc := range []struct {
		name, input string
		configured  bool
	}{
		{name: "absent"},
		{name: "empty"},
		{name: "malformed", input: marker},
		{name: "web client", input: `{"web":{"client_id":"fake","client_secret":"` + marker + `"}}`},
		{name: "desktop client", input: `{"installed":{"client_id":"fake.apps.googleusercontent.com","client_secret":"` + marker + `"}}`, configured: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fstest.MapFS{"oauth/desktop-client.placeholder": {Data: []byte("placeholder")}}
			if tc.name != "absent" {
				files[clientJSON] = &fstest.MapFile{Data: []byte(tc.input)}
			}
			m := New(context.Background(), packagedSession(files))
			view := m.View()
			if m.Init() != nil || strings.Contains(view, marker) ||
				strings.Contains(view, clientJSON) || strings.Contains(view, "fake.apps.googleusercontent.com") {
				t.Fatal("setup started an operation or exposed provisioning details")
			}
			_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			if (cmd != nil) != tc.configured ||
				strings.Contains(view, "> Connect Gmail") != tc.configured ||
				strings.Contains(view, "Build not configured") == tc.configured {
				t.Fatalf("unexpected setup availability: %q", view)
			}
			// Do not run the command: production binds the actual OS keyring and browser.
		})
	}
}
