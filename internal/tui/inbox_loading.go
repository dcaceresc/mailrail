package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
)

type inboxWalker interface {
	WalkInbox(context.Context, func(google.InboxUpdate) bool) error
}

type inboxStreamEvent struct {
	generation               uint64
	account                  string
	items                    []inboxEntry
	finished                 bool
	status                   string
	replace, cacheIssue      bool
	bodiesTotal, bodiesSaved int
	restored                 int
	next                     tea.Cmd
}

func (m *model) loadInboxStream(ctx context.Context, gen uint64, walker inboxWalker, authorize bool) tea.Cmd {
	events := make(chan tea.Msg)
	send := func(msg tea.Msg) bool {
		select {
		case events <- msg:
			return true
		case <-ctx.Done():
			return false
		}
	}
	var next tea.Cmd
	next = func() tea.Msg {
		select {
		case event := <-events:
			return event
		case <-ctx.Done():
			return nil
		}
	}
	session := m.session
	return func() tea.Msg {
		go func() {
			if authorize {
				prompted := false
				err := session.Login(ctx, func(url string) error {
					if !prompted {
						prompted = true
						if !send(authorizationPrompt{generation: gen, url: url, next: next}) {
							return ctx.Err()
						}
					}
					return ctx.Err()
				})
				if err != nil {
					send(inboxStreamEvent{generation: gen, finished: true, status: loginError})
					return
				}
				if !send(inboxAuthorized{generation: gen, next: next}) {
					return
				}
			}
			err := walker.WalkInbox(ctx, func(update google.InboxUpdate) bool {
				items := make([]inboxEntry, len(update.Headers))
				for i, meta := range update.Headers {
					items[i] = formatEntry(meta)
				}
				return send(inboxStreamEvent{generation: gen, account: terminalText(update.Account), items: items, replace: update.Replace, cacheIssue: update.CacheIssue, bodiesTotal: update.BodiesTotal, bodiesSaved: update.BodiesSaved, restored: update.Restored, next: next})
			})
			status := ""
			if err != nil {
				status = sessionError
			}
			send(inboxStreamEvent{generation: gen, finished: true, status: status})
		}()
		return next()
	}
}

func (m *model) canRetryInbox() bool {
	return m.streamsInbox && !m.loadingInbox && !m.filterEditing && (m.loadIncomplete || m.diskIssue || m.identityUnverified)
}

func (m *model) retryInbox() tea.Cmd {
	walker, ok := m.session.(inboxWalker)
	if !ok || m.loadingInbox || m.filterEditing {
		return nil
	}
	if m.bodyCancel != nil {
		m.clearBody()
	}
	ctx, gen := m.begin(m.screen)
	m.loadingInbox, m.retryPending, m.retryPreviewBlocked = true, true, true
	return m.loadInboxStream(ctx, gen, walker, false)
}

func (m *model) applyInboxStream(msg inboxStreamEvent) tea.Cmd {
	if msg.generation != m.generation {
		return nil
	}
	if msg.finished {
		m.invalidate()
		silent := m.startupRestore
		unverified := m.retryPending
		m.startupRestore, m.retryPending = false, false
		m.loadingInbox, m.loadIncomplete = false, msg.status != "" || unverified
		m.cacheReady = !m.loadIncomplete || len(m.page) > 0
		if m.screen == connecting {
			if msg.status != "" {
				m.screen, m.status = setup, msg.status
				if silent {
					m.status = ""
				}
			} else {
				m.screen, m.useSaved = inbox, false
			}
		} else if m.loadIncomplete && len(m.page) == 0 {
			m.screen, m.status = setup, msg.status
		}
		if m.screen == setup && m.cacheReady && !m.switchAccount {
			m.useSaved = true
		}
		m.refreshAccounts()
		return nil
	}
	if m.retryPending {
		m.retryPending = false
		// Solo una dirección no vacía confirma la identidad del buzón.
		verified := msg.account != ""
		// No mezclar una sesión cambiada en el llavero con el buzón visible.
		if verified && m.account != "" && !strings.EqualFold(m.account, msg.account) {
			m.invalidate()
			m.loadingInbox, m.loadIncomplete = false, true
			return nil
		}
		if !verified {
			// Sin identidad verificada no se leen cuerpos; lo visible se conserva.
			m.identityUnverified = true
			m.clearBody()
			return msg.next
		}
		m.retryPreviewBlocked, m.identityUnverified = false, false
		if m.account == "" {
			m.clearBody()
			m.cachedBodies, m.bodyOrder = nil, nil
		}
		if !msg.replace {
			m.page, m.items, m.cursor = nil, nil, 0
		}
		m.loadIncomplete, m.diskIssue = false, false
		m.diskRestored, m.diskBodiesTotal, m.diskBodiesSaved = 0, 0, 0
	}
	if msg.account != "" {
		m.identityUnverified = false
		m.account = msg.account
	}
	m.authorizationURL = ""
	m.cacheReady = true
	m.startupRestore = false
	if m.screen == connecting {
		m.screen, m.useSaved = inbox, false
	}
	m.diskIssue = m.diskIssue || msg.cacheIssue
	if msg.restored > 0 {
		m.diskRestored = msg.restored
	}
	if msg.bodiesTotal > 0 {
		m.diskBodiesTotal, m.diskBodiesSaved = msg.bodiesTotal, msg.bodiesSaved
	}
	if msg.replace {
		m.page = msg.items
		m.applyFilter()
	} else {
		m.page = append(m.page, msg.items...)
		if query := strings.ToLower(strings.TrimSpace(m.filter)); query != "" {
			for _, item := range msg.items {
				if item.matchesInboxFilter(query) {
					m.items = append(m.items, item)
				}
			}
		} else {
			m.items = m.page
		}
	}
	m.refreshAccounts()
	if m.screen == setup {
		if !m.switchAccount {
			m.useSaved = true
		}
		return msg.next
	}
	return tea.Batch(msg.next, m.autoPreview())
}

// msgClean indica que la sincronización terminó sin pendientes.
func msgClean(m *model) bool {
	return !m.loadingInbox && !m.loadIncomplete && !m.diskIssue && !m.identityUnverified && len(m.page) > 0
}

func (m *model) inboxProgress() string {
	var progress string
	switch {
	case m.retryPending:
		progress = "Retrying sync…"
	case m.loadingInbox:
		if m.diskRestored > 0 {
			progress = fmt.Sprintf("Restored %d from disk · Checking Inbox…", m.diskRestored)
		} else {
			progress = fmt.Sprintf("Loading Inbox… %d loaded", len(m.page))
		}
	case m.loadIncomplete:
		progress = fmt.Sprintf("Load stopped · %d loaded", len(m.page))
	case len(m.page) == 1:
		progress = "1 message loaded"
	default:
		progress = fmt.Sprintf("%d messages loaded", len(m.page))
	}
	if m.diskBodiesTotal > 0 {
		progress += fmt.Sprintf(" · %d/%d bodies on disk", m.diskBodiesSaved, m.diskBodiesTotal)
	}
	if m.identityUnverified {
		progress += " · Account not verified"
	}
	if msgClean(m) {
		progress += " · Mail loaded successfully"
	}
	if m.diskIssue && !m.retryPending {
		progress += " · Disk sync incomplete"
	}
	return progress
}
