package tui_test

import (
	"context"
	"errors"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

type retryDiskStream struct {
	fakeSession
	attempts  int
	bodyReads int
	different bool
	bodyOnly  bool
}

func (s *retryDiskStream) MessageBody(context.Context, string) (string, error) {
	s.bodyReads++
	return "synthetic body", nil
}

func (s *retryDiskStream) WalkInbox(ctx context.Context, yield func(google.InboxUpdate) bool) error {
	s.attempts++
	account, subject := "owner@example.invalid", "Already saved"
	if s.attempts > 1 && s.different {
		account, subject = "other@example.invalid", "Another account mail"
	}
	previous := &google.MessageMetadata{ID: "cached", Subject: subject}
	if !yield(google.InboxUpdate{Account: account, Headers: []*google.MessageMetadata{previous}, Replace: true, Restored: 1}) {
		return ctx.Err()
	}
	if s.attempts == 1 {
		if !yield(google.InboxUpdate{BodiesTotal: 2, BodiesSaved: 1, CacheIssue: true}) {
			return ctx.Err()
		}
		if s.bodyOnly {
			return nil
		}
		return errors.New("synthetic sync interruption")
	}
	fresh := &google.MessageMetadata{ID: "new", Subject: "Downloaded after retry"}
	if !yield(google.InboxUpdate{Headers: []*google.MessageMetadata{fresh}, BodiesTotal: 2, BodiesSaved: 2}) {
		return ctx.Err()
	}
	return nil
}

type anonymousDiskStream struct {
	fakeSession
	attempts, bodyReads int
}

func (s *anonymousDiskStream) MessageBody(context.Context, string) (string, error) {
	s.bodyReads++
	return "synthetic body", nil
}

func (s *anonymousDiskStream) WalkInbox(ctx context.Context, yield func(google.InboxUpdate) bool) error {
	s.attempts++
	mail := &google.MessageMetadata{ID: "anonymous", Subject: "Mail without verified account"}
	if !yield(google.InboxUpdate{Headers: []*google.MessageMetadata{mail}, CacheIssue: true}) {
		return ctx.Err()
	}
	if s.attempts == 1 {
		return errors.New("synthetic sync interruption")
	}
	return nil
}

// Reproduce el hallazgo de verificación: sin identidad ni antes ni después
// del reintento, la vista previa no puede leer un cuerpo.
func TestRetryPreviewRequiresNonemptyIdentity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := &anonymousDiskStream{}
	m := tui.New(ctx, s)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 26})
	cmd := m.Init()
	for cmd != nil {
		m, cmd = m.Update(runCmd(t, ctx, cmd))
	}
	checkView(t, m, []string{"Mail without verified account", "[r] Retry sync"}, nil)
	m, cmd = typeText(m, "r")
	if cmd == nil {
		t.Fatal("r did not retry")
	}
	for cmd != nil {
		m, cmd = m.Update(runCmd(t, ctx, cmd))
	}
	m, cmd = typeText(m, "3")
	if cmd != nil {
		t.Fatal("preview requested a body without a verified account")
	}
	if s.bodyReads != 0 {
		t.Fatalf("preview body reads = %d, want 0", s.bodyReads)
	}
	checkView(t, m, []string{"Account not verified", "[r] Retry sync"}, nil)
	if s.attempts != 2 {
		t.Fatalf("attempts = %d, want 2", s.attempts)
	}
}

func TestFailedSyncCanRetryFromThePreviewWithoutClosing(t *testing.T) {
	for _, bodyOnly := range []bool{false, true} {
		name := "load-stopped"
		if bodyOnly {
			name = "bodies-incomplete"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			s := &retryDiskStream{bodyOnly: bodyOnly}
			m := tui.New(ctx, s)
			m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 25})
			cmd := m.Init()
			for cmd != nil {
				m, cmd = m.Update(runCmd(t, ctx, cmd))
			}
			checkView(t, m, []string{"[r] Retry sync", "Already saved", "1/2 bodies on disk", "Disk sync incomplete"}, nil)
			m, _ = typeText(m, "3")
			m, cmd = typeText(m, "r")
			if cmd == nil {
				t.Fatal("r did not start another sync from preview")
			}
			checkView(t, m, []string{"Already saved", "Retrying sync"}, []string{"Connect to Mailrail", "[r] Retry sync"})
			m, duplicate := typeText(m, "r")
			if duplicate != nil {
				t.Fatal("r started overlapping sync")
			}
			m, preview := typeText(m, "3")
			if preview != nil {
				t.Fatal("preview used an unverified session")
			}
			for cmd != nil {
				m, cmd = m.Update(runCmd(t, ctx, cmd))
			}
			checkView(t, m, []string{"Already saved", "Downloaded after retry", "2/2 bodies on disk", "▸ Message headers"}, []string{"[r] Retry sync", "Disk sync incomplete"})
			if s.attempts != 2 {
				t.Fatalf("attempts=%d", s.attempts)
			}
		})
	}
}

func TestRetryDoesNotMixAChangedSavedAccount(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := &retryDiskStream{different: true}
	m := tui.New(ctx, s)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 25})
	cmd := m.Init()
	for cmd != nil {
		m, cmd = m.Update(runCmd(t, ctx, cmd))
	}
	m, cmd = typeText(m, "r")
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Mailrail │ owner@example.invalid", "Already saved", "Load stopped", "[r] Retry sync"}, []string{"Another account mail", "other@example.invalid"})
	m, cmd = typeText(m, "3")
	if cmd != nil || s.bodyReads != 0 {
		t.Fatal("could request a body from a different account")
	}
	checkView(t, m, []string{"Preview paused until the account is verified."}, []string{"Another account mail"})
}
