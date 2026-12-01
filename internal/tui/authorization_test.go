package tui_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/tui"
)

func TestAuthorizationURLRecoverableInSmallTerminal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	query := url.Values{
		"access_type": {"offline"}, "response_type": {"code"}, "prompt": {"consent"},
		"client_id":    {strings.Repeat("a", 100) + ".apps.googleusercontent.com"},
		"redirect_uri": {"http://127.0.0.1:52001/oauth2/callback"},
		"scope":        {"https://www.googleapis.com/auth/gmail.readonly"}, "state": {strings.Repeat("b", 43)},
		"code_challenge": {strings.Repeat("c", 43)}, "code_challenge_method": {"S256"},
	}
	want := "https://accounts.google.com/o/oauth2/v2/auth?" + query.Encode()
	stopped := make(chan struct{})
	s := fakeSession{login: func(ctx context.Context, prompt func(string) error) error {
		if err := prompt(want); err != nil {
			return err
		}
		<-ctx.Done()
		close(stopped)
		return errors.New("private-callback-error private-token")
	}}
	m := tui.New(ctx, s)
	const width, height = 40, 12
	m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	m, start := press(m, tea.KeyEnter)
	m, pending := m.Update(runCmd(t, ctx, start))
	first := m.View()
	var recovered strings.Builder
	pages := 0
	for {
		view := m.View()
		lines := strings.Split(strings.TrimSuffix(view, "\n"), "\n")
		if len(lines) > height {
			t.Fatalf("fallback drew %d rows in a %dx%d terminal:\n%s", len(lines), width, height, view)
		}
		checkView(t, m, []string{"Open this Google authorization URL", "Esc cancel"}, []string{"private-callback-error", "private-token"})
		if len(lines) < 4 {
			t.Fatalf("fallback has no URL rows:\n%s", view)
		}
		for _, line := range lines[2 : len(lines)-1] {
			if len(line) == 0 || len(line) >= width {
				t.Fatalf("chunk risks wrapping at width %d: %q", width, line)
			}
			recovered.WriteString(line)
		}
		pages++
		var cmd tea.Cmd
		m, cmd = press(m, tea.KeyRight)
		if cmd != nil {
			t.Fatal("paging started another operation")
		}
		if m.View() == view {
			break
		}
		if pages > len(want) {
			t.Fatal("paging did not stop")
		}
	}
	u, err := url.Parse(recovered.String())
	if pages < 2 || err != nil || recovered.String() != want || u.Host != "accounts.google.com" || u.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("reconstructed %d pages: %q, parse error: %v", pages, recovered.String(), err)
	}
	for i := 1; i < pages; i++ {
		m, _ = press(m, tea.KeyLeft)
	}
	if m.View() != first {
		t.Fatal("paging back did not restore the first page")
	}
	m, _ = press(m, tea.KeyRight)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 32, Height: 6})
	checkView(t, m, []string{"https://accounts.google.com/o/o"}, nil)
	if lines := strings.Split(strings.TrimSuffix(m.View(), "\n"), "\n"); len(lines) > 6 {
		t.Fatalf("resize overflowed the new height: %d lines", len(lines))
	}
	m, cmd := press(m, tea.KeyEsc)
	if cmd != nil {
		t.Fatal("cancel issued a command")
	}
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("Esc did not cancel authorization")
	}
	before := m.View()
	m, cmd = m.Update(runCmd(t, ctx, pending))
	if cmd != nil || m.View() != before {
		t.Fatal("canceled authorization changed the setup view")
	}
	checkView(t, m, []string{"> Connect Gmail"}, []string{"accounts.google.com", "private-callback-error", "private-token"})
}
