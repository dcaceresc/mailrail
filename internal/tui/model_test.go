package tui_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

const path = `C:\Workspace files\desktop-client.json`
const authURL = "https://accounts.google.com/o/oauth2/v2/auth?state=visible-state"

type fakeSession struct {
	login    func(context.Context, func(string) error) error
	inbox    func(context.Context) ([]google.InboxMessage, error)
	metadata func(context.Context, string) (google.MessageMetadata, error)
}

func (f fakeSession) Login(ctx context.Context, prompt func(string) error) error {
	return f.login(ctx, prompt)
}
func (f fakeSession) InboxHeaders(ctx context.Context) ([]*google.MessageMetadata, error) {
	items, err := f.inbox(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]*google.MessageMetadata, len(items))
	for i, item := range items {
		metadata := google.MessageMetadata{Subject: item.ID}
		if f.metadata != nil {
			metadata, err = f.metadata(ctx, item.ID)
			if err != nil {
				continue
			}
		}
		metadata.ID = item.ID
		result[i] = &metadata
	}
	return result, nil
}

func TestFirstRunWithoutProvisioning(t *testing.T) {
	m := tui.New(context.Background(), nil)
	if cmd := m.Init(); cmd != nil {
		t.Fatal("startup issued a command")
	}
	m = narrowOnboarding(m)
	checkOnboardingFrame(t, m, setupFooter)
	checkView(t, m, []string{"Mailrail", "Build not configured", "Get a Gmail-enabled build.", "Ask your admin or distributor."}, []string{"desktop-client.json", "Work Gmail", "offline fixtures"})
	before := m.View()
	for _, key := range []tea.KeyType{tea.KeyEnter, tea.KeyTab, tea.KeyShiftTab, tea.KeyUp, tea.KeyDown} {
		var cmd tea.Cmd
		m, cmd = press(m, key)
		if cmd != nil || m.View() != before {
			t.Fatalf("key %v changed the unconfigured setup", key)
		}
	}
	assertNoPathInput(t, m)
}

func TestConnectIsDefaultAndKeyboardSelectionIsVisible(t *testing.T) {
	m := narrowOnboarding(tui.New(context.Background(), fakeSession{}))
	checkOnboardingFrame(t, m, setupFooter)
	checkView(t, m, []string{"> Connect Gmail", "Use saved session", "Connect to Mailrail"}, []string{"> Use saved session", "OAuth client JSON"})
	assertNoPathInput(t, m)
	for _, key := range []tea.KeyType{tea.KeyTab, tea.KeyShiftTab, tea.KeyDown, tea.KeyUp} {
		var cmd tea.Cmd
		m, cmd = press(m, key)
		if cmd != nil {
			t.Fatalf("navigation key %v issued a command", key)
		}
		if key == tea.KeyTab || key == tea.KeyDown {
			checkView(t, m, []string{"> Use saved session"}, []string{"> Connect Gmail"})
		} else {
			checkView(t, m, []string{"> Connect Gmail"}, []string{"> Use saved session"})
		}
	}
	m, cmd := press(m, tea.KeyEnter)
	if cmd == nil {
		t.Fatal("Enter on Connect Gmail did not start sign-in")
	}
	checkOnboardingFrame(t, m, waitFooter)
	checkView(t, m, []string{"Waiting for Google sign-in", "Finish in your browser."}, []string{"OAuth client JSON"})
}

const (
	onboardingCols = 32
	onboardingRows = 8
	setupFooter    = "[?] Help"
	waitFooter     = setupFooter
)

func narrowOnboarding(m tea.Model) tea.Model {
	m, _ = m.Update(tea.WindowSizeMsg{Width: onboardingCols, Height: onboardingRows})
	return m
}

func checkOnboardingFrame(t *testing.T, m tea.Model, footer string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(m.View(), "\n"), "\n")
	if len(lines) > onboardingRows {
		t.Errorf("view draws %d rows in %d:\n%s", len(lines), onboardingRows, m.View())
	}
	for _, line := range lines {
		if lipgloss.Width(line) >= onboardingCols {
			t.Errorf("row lacks a spare column at width %d: %q", onboardingCols, line)
		}
	}
	if got := lines[len(lines)-1]; got != footer {
		t.Errorf("footer = %q, want %q", got, footer)
	}
}

func assertNoPathInput(t *testing.T, m tea.Model) {
	t.Helper()
	before := m.View()
	for _, paste := range []bool{false, true} {
		var cmd tea.Cmd
		m, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(path), Paste: paste})
		if cmd != nil || m.View() != before {
			t.Fatalf("typing or pasting a path changed setup (paste=%t):\n%s", paste, m.View())
		}
	}
}

func TestUseExistingSessionIsReadOnly(t *testing.T) {
	calls := 0
	s := fakeSession{inbox: func(context.Context) ([]google.InboxMessage, error) {
		calls++
		return []google.InboxMessage{{ID: "api-first"}, {ID: "api-second"}}, nil
	}}
	m := selectSaved(t, tui.New(context.Background(), s))
	if calls != 0 {
		t.Fatalf("choosing the saved session made %d calls before Enter", calls)
	}
	m, cmd := press(m, tea.KeyEnter)
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Mailrail", "GMAIL", "Subject: api-first", "api-second"}, []string{"Message ID:", "offline fixtures"})
	m, cmd = press(m, tea.KeyDown)
	if cmd != nil || calls != 1 {
		t.Fatal("navigation did not stay local")
	}
	checkView(t, m, []string{"Subject: api-second"}, []string{"Subject: api-first"})
	m, cmd = typeText(m, "r")
	m = deliver(t, m, cmd)
	if calls != 2 {
		t.Fatalf("refresh made %d total calls", calls)
	}
	_, cmd = typeText(m, "q")
	if cmd == nil {
		t.Fatal("q did not issue a quit command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("q did not quit")
	}
}

func TestSavedSessionFailureOffersRecoveryWithoutOpeningBrowser(t *testing.T) {
	s := fakeSession{inbox: func(context.Context) ([]google.InboxMessage, error) {
		return nil, errors.New("private-keyring-error private-token")
	}}
	m := selectSaved(t, narrowOnboarding(tui.New(context.Background(), s)))
	setupRows := strings.Count(m.View(), "\n")
	m, cmd := press(m, tea.KeyEnter)
	checkOnboardingFrame(t, m, waitFooter)
	checkView(t, m, []string{"Opening your saved session", "No browser needed."}, []string{"Waiting for Google sign-in"})
	m = deliver(t, m, cmd)
	checkOnboardingFrame(t, m, setupFooter)
	if got := strings.Count(m.View(), "\n"); got != setupRows {
		t.Errorf("recovery moved the setup footer from row %d to %d", setupRows, got)
	}
	checkView(t, m, []string{"Could not open Gmail Inbox.", "Choose Connect Gmail to retry."}, []string{"private-keyring-error", "private-token"})
	m, cmd = press(m, tea.KeyUp)
	if cmd != nil {
		t.Fatal("selecting Connect Gmail issued a command")
	}
	checkView(t, m, []string{"> Connect Gmail"}, nil)
}

func TestAuthorizeShowsFallbackBeforeCompletion(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "success"
		if fail {
			name = "provider failure"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			finish := make(chan struct{})
			calls := make(chan string, 2)
			s := fakeSession{login: func(ctx context.Context, prompt func(string) error) error {
				calls <- "login"
				if err := prompt(authURL); err != nil {
					return err
				}
				select {
				case <-finish:
				case <-ctx.Done():
					return ctx.Err()
				}
				if fail {
					return errors.New("private-callback-error private-token")
				}
				return nil
			}, inbox: func(context.Context) ([]google.InboxMessage, error) {
				calls <- "inbox"
				return nil, nil
			}}
			m := tui.New(ctx, s)
			checkView(t, m, []string{"Connect opens your browser."}, []string{authURL})
			if len(calls) != 0 {
				t.Fatal("authorization started before Enter")
			}
			m, cmd := press(m, tea.KeyEnter)
			m, cmd = m.Update(runCmd(t, ctx, cmd))
			checkView(t, m, []string{"Open this Google authorization URL", authURL}, []string{"Gmail Inbox"})
			if len(calls) != 1 || <-calls != "login" {
				t.Fatal("not waiting only on login")
			}
			close(finish)
			m, cmd = m.Update(runCmd(t, ctx, cmd))
			if fail {
				if cmd != nil {
					t.Fatal("failed sign-in scheduled a follow-up command")
				}
				m = narrowOnboarding(m)
				checkOnboardingFrame(t, m, setupFooter)
				checkView(t, m, []string{"Google sign-in didn't finish.", "Check browser and keyring."}, []string{authURL, "private-callback-error", "private-token", "Gmail Inbox"})
				if len(calls) != 0 {
					t.Fatal("failed login read inbox")
				}
			} else {
				checkView(t, m, []string{"Mailrail", "Loading Inbox"}, []string{authURL})
				m = deliver(t, m, cmd)
				checkView(t, m, []string{"Mailrail", "No messages"}, []string{authURL})
				if len(calls) != 1 || <-calls != "inbox" {
					t.Fatal("successful login did not read the inbox")
				}
			}
		})
	}
}

func TestCancelIgnoresLateCompletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	lateFinished := make(chan struct{})
	calls := 0
	s := fakeSession{inbox: func(ctx context.Context) ([]google.InboxMessage, error) {
		calls++
		if calls == 1 {
			close(started)
			<-ctx.Done()
			close(lateFinished)
			return []google.InboxMessage{{ID: "late-message"}}, nil
		}
		return []google.InboxMessage{{ID: "current-message"}}, nil
	}}
	m := selectSaved(t, tui.New(ctx, s))
	m, old := press(m, tea.KeyEnter)
	oldDone := startCmd(t, old)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("first read did not start")
	}
	m, _ = press(m, tea.KeyEsc)
	select {
	case <-lateFinished:
	case <-ctx.Done():
		t.Fatal("first read was not canceled")
	}
	checkView(t, m, []string{"> Use saved session"}, []string{"late-message"})
	m, next := press(m, tea.KeyEnter)
	m = deliver(t, m, next)
	before := m.View()
	select {
	case msg := <-oldDone:
		m, next = m.Update(msg)
	case <-ctx.Done():
		t.Fatal("canceled command did not finish")
	}
	if next != nil || m.View() != before {
		t.Fatalf("late result changed current view:\n%s", m.View())
	}
	checkView(t, m, []string{"current-message"}, []string{"late-message"})
}

func selectSaved(t *testing.T, m tea.Model) tea.Model {
	t.Helper()
	m, cmd := press(m, tea.KeyTab)
	if cmd != nil {
		t.Fatal("changing action issued a command")
	}
	return m
}
func press(m tea.Model, key tea.KeyType) (tea.Model, tea.Cmd) { return m.Update(tea.KeyMsg{Type: key}) }
func typeText(m tea.Model, value string) (tea.Model, tea.Cmd) {
	return m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value)})
}
func startCmd(t *testing.T, cmd tea.Cmd) <-chan tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	return done
}
func runCmd(t *testing.T, ctx context.Context, cmd tea.Cmd) tea.Msg {
	t.Helper()
	select {
	case msg := <-startCmd(t, cmd):
		return msg
	case <-ctx.Done():
		t.Fatal("command timed out")
		return nil
	}
}
func deliver(t *testing.T, m tea.Model, cmd tea.Cmd) tea.Model {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m, next := m.Update(runCmd(t, ctx, cmd))
	if next != nil {
		t.Fatal("unexpected follow-up command")
	}
	return m
}
func checkView(t *testing.T, m tea.Model, includes, excludes []string) {
	t.Helper()
	view := m.View()
	for _, want := range includes {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q in:\n%s", want, view)
		}
	}
	for _, banned := range excludes {
		if strings.Contains(view, banned) {
			t.Errorf("unexpected %q in:\n%s", banned, view)
		}
	}
}
