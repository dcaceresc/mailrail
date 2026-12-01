package tui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
)

type screen uint8

const (
	setup screen = iota
	connecting
	inbox
	detail
)

const (
	loginError   = "Google sign-in didn't finish.\nCheck browser and keyring."
	sessionError = "Could not open Gmail Inbox.\nChoose Connect Gmail to retry."
	detailError  = "Could not load Gmail message details."
)

type model struct {
	ctx           context.Context
	session       Session
	cancel        context.CancelFunc
	generation    uint64
	screen        screen
	width, height int

	useSaved          bool
	signingIn         bool
	authorizationURL  string
	authorizationPage int
	status            string

	items    []google.InboxMessage
	cursor   int
	metadata google.MessageMetadata
}

type inboxLoaded struct {
	generation uint64
	items      []google.InboxMessage
	status     string
}

type detailLoaded struct {
	generation uint64
	metadata   google.MessageMetadata
	status     string
}

type authorizationPrompt struct {
	generation uint64
	url        string
	next       tea.Cmd
}

// New constructs the Google Workspace setup and Gmail Inbox model.
func New(ctx context.Context, session Session) tea.Model {
	return &model{ctx: ctx, session: session}
}

func (m *model) Init() tea.Cmd { return nil }

func (m *model) invalidate() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	// An operation may still finish after cancellation. Retire every prior result.
	m.generation++
	m.authorizationURL, m.authorizationPage = "", 0
}

func (m *model) begin(screen screen) (context.Context, uint64) {
	m.invalidate()
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel, m.screen, m.status = cancel, screen, ""
	return ctx, m.generation
}

func (m *model) loadInbox(authorize bool) tea.Cmd {
	ctx, gen := m.begin(connecting)
	m.items, m.cursor = nil, 0
	m.signingIn = authorize
	session := m.session
	read := func() inboxLoaded {
		items, err := session.InboxPage(ctx)
		result := inboxLoaded{generation: gen, items: items}
		if err != nil {
			result.status = sessionError
		}
		return result
	}
	if !authorize {
		return func() tea.Msg { return read() }
	}

	// Login can publish its fallback URL while it waits for the loopback callback.
	// Neither the worker nor the receiving commands touch model state directly.
	events := make(chan tea.Msg, 2)
	next := func() tea.Msg {
		select {
		case event := <-events:
			return event
		case <-ctx.Done():
			return nil
		}
	}
	return func() tea.Msg {
		go func() {
			prompted := false
			err := session.Login(ctx, func(url string) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				if !prompted {
					prompted = true
					events <- authorizationPrompt{generation: gen, url: url, next: next}
				}
				return nil
			})
			if err != nil {
				events <- inboxLoaded{generation: gen, status: loginError}
			} else if ctx.Err() == nil {
				events <- read()
			}
		}()
		return next()
	}
}

func (m *model) loadDetail() tea.Cmd {
	ctx, gen := m.begin(detail)
	session, id := m.session, m.items[m.cursor].ID
	m.metadata = google.MessageMetadata{}
	return func() tea.Msg {
		metadata, err := session.MessageMetadata(ctx, id)
		result := detailLoaded{generation: gen, metadata: metadata}
		if err != nil {
			result.status = detailError
		}
		return result
	}
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if m.width != msg.Width || m.height != msg.Height {
			m.width, m.height = msg.Width, msg.Height
			m.authorizationPage = 0
		}
	case authorizationPrompt:
		if msg.generation == m.generation {
			m.authorizationURL = terminalText(msg.url)
			return m, msg.next
		}
	case inboxLoaded:
		if msg.generation == m.generation {
			m.invalidate()
			m.status = msg.status
			if m.status == "" {
				m.screen, m.items, m.useSaved = inbox, msg.items, false
			} else {
				m.screen = setup
			}
		}
	case detailLoaded:
		if msg.generation == m.generation {
			m.invalidate()
			m.metadata, m.status = msg.metadata, msg.status
		}
	case tea.KeyMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *model) key(key tea.KeyMsg) tea.Cmd {
	if key.Type == tea.KeyCtrlC || (m.screen != setup && !key.Paste && key.String() == "q") {
		m.invalidate()
		return tea.Quit
	}
	if key.Type == tea.KeyEsc && m.screen != setup {
		m.invalidate()
		m.status = ""
		if m.screen == detail {
			m.screen, m.metadata = inbox, google.MessageMetadata{}
		} else {
			m.screen, m.items, m.cursor = setup, nil, 0
		}
		return nil
	}
	switch m.screen {
	case setup:
		if m.session == nil || key.Paste {
			return nil
		}
		switch key.Type {
		case tea.KeyEnter:
			return m.loadInbox(!m.useSaved)
		case tea.KeyTab, tea.KeyShiftTab, tea.KeyUp, tea.KeyDown:
			m.useSaved = !m.useSaved
		}
	case connecting:
		if m.authorizationURL != "" {
			switch key.Type {
			case tea.KeyLeft, tea.KeyPgUp:
				m.authorizationPage = max(0, m.authorizationPage-1)
			case tea.KeyRight, tea.KeyPgDown:
				_, pageSize := m.authorizationPageSize()
				m.authorizationPage = min((len(m.authorizationURL)-1)/pageSize, m.authorizationPage+1)
			}
		}
	case inbox:
		switch key.Type {
		case tea.KeyUp:
			if m.cursor > 0 {
				m.cursor--
			}
		case tea.KeyDown:
			if m.cursor+1 < len(m.items) {
				m.cursor++
			}
		case tea.KeyEnter:
			if len(m.items) > 0 {
				return m.loadDetail()
			}
		case tea.KeyRunes:
			if !key.Paste && key.String() == "r" {
				return m.loadInbox(false)
			}
		}
	}
	return nil
}
