package tui

import (
	"context"
	"io"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/tui/renderviewer"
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
)

type model struct {
	ctx context.Context

	// viewer es el visor HTML a pantalla completa. Mientras no es nil, es el
	// único receptor de las teclas y su vista reemplaza a la de la bandeja;
	// viewerEngine y viewerDir son la sesión del renderizador y el documento
	// temporal que el cierre debe apagar y borrar.
	viewer       *renderviewer.Model
	viewerEngine renderviewer.Engine
	viewerDir    string
	// viewerNotice es la línea de estado del visor: explica en la banda de
	// estado de la bandeja por qué la tecla no abrió el visor o por qué la
	// sesión del renderizador terminó mal. Se borra con la siguiente acción.
	viewerNotice string
	// stdout es el escritor del terminal con el que el visor escribe sus frames
	// y su copia al portapapeles; Run lo fija con el stdout del programa. Un
	// modelo de pruebas sin escritor deja el visor sin frames.
	stdout io.Writer
	// program es el programa de Bubble Tea en marcha: el modelo lo usa para
	// pedir el modo de ratón del visor sin devolver órdenes desde Update.
	program       programHandle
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
	startupAttempted  bool
	startupRestore    bool
	switchAccount     bool
	helpOpen          bool
	helpOffset        int
	cacheReady        bool
	cachedBodies      map[string]cachedBody
	bodyOrder         []string

	items, page                                              []inboxEntry
	cursor                                                   int
	filter, filterBefore                                     string
	filterEditing                                            bool
	accounts                                                 []string
	expanded                                                 map[string]bool
	sideCursor                                               int
	account                                                  string
	accountCollapsed                                         bool
	pane                                                     workspacePane
	loadingInbox, loadIncomplete, streamsInbox, retryPending bool
	diskRestored, diskBodiesTotal, diskBodiesSaved           int
	retryPreviewBlocked                                      bool
	identityUnverified                                       bool
	diskIssue                                                bool
	layout                                                   inboxLayout
	body                                                     string
	bodyCancel                                               context.CancelFunc
	bodyGeneration                                           uint64
	bodyID, bodyStatus                                       string
	styledBody                                               styledMail
	bodyHTML                                                 string
	bodyOffset, bodyWidth                                    int
	bodyLines                                                []string
}

type inboxLoaded struct {
	generation uint64
	items      []inboxEntry
	status     string
}

type bodyLoaded struct {
	generation   uint64
	text, status string
	styled       styledMail
	// html es el cuerpo HTML del que salió styled; la cadena vacía indica que
	// el mensaje no tiene HTML utilizable. Es lo que el visor a pantalla
	// completa escribe en su documento temporal.
	html string
}

type inboxAuthorized struct {
	generation uint64
	next       tea.Cmd
}

type authorizationPrompt struct {
	generation uint64
	url        string
	next       tea.Cmd
}

// programHandle es lo que el modelo necesita del programa de Bubble Tea:
// pedir el modo de ratón sin devolver órdenes desde Update. *tea.Program lo
// cumple; las pruebas internas lo sustituyen por un doble que registra.
type programHandle interface {
	Send(tea.Msg)
}

// New constructs the Google Workspace setup and Gmail Inbox model.
func New(ctx context.Context, session Session) tea.Model {
	return NewWithOutput(ctx, session, nil)
}

// NewWithOutput construye el modelo igual que New y además fija el escritor
// del terminal con el que el visor a pantalla completa escribe sus frames y
// su copia al portapapeles. Run lo llama con el stdout del programa.
func NewWithOutput(ctx context.Context, session Session, out io.Writer) tea.Model {
	return &model{ctx: ctx, session: session, stdout: out}
}

// requestMouse pide al programa el modo de ratón sin devolver una orden desde
// Update: Send bloquea hasta que el bucle recibe, así que la petición viaja en
// su propia goroutine y el bucle la atiende en su siguiente turno. Fuera del
// visor la TUI no usa el ratón, y al salir la biblioteca apaga el modo.
func (m *model) requestMouse(enable bool) {
	if m.program == nil {
		return
	}
	program := m.program
	go func() {
		if enable {
			program.Send(tea.EnableMouseCellMotion())
			return
		}
		program.Send(tea.DisableMouse())
	}()
}

func (m *model) Init() tea.Cmd {
	if m.startupAttempted || m.session == nil || m.screen != setup {
		return nil
	}
	m.startupAttempted = true
	m.refreshAccounts()
	cmd := m.loadInbox(false)
	m.startupRestore, m.loadingInbox = true, true
	return cmd
}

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
	m.pane = messagesPane
	m.startupRestore, m.switchAccount, m.retryPending, m.retryPreviewBlocked = false, false, false, false
	m.identityUnverified = false
	m.clearBody()
	m.cacheReady = false
	m.cachedBodies, m.bodyOrder = nil, nil
	if authorize {
		m.account, m.filter, m.filterBefore = "", "", ""
	}
	ctx, gen := m.begin(connecting)
	m.items, m.page, m.cursor = nil, nil, 0
	m.signingIn = authorize
	m.loadingInbox, m.loadIncomplete = false, false
	m.diskRestored, m.diskBodiesTotal, m.diskBodiesSaved, m.diskIssue = 0, 0, 0, false
	m.accountCollapsed = false
	if walker, ok := m.session.(inboxWalker); ok {
		m.loadingInbox, m.streamsInbox = true, true
		return m.loadInboxStream(ctx, gen, walker, authorize)
	}
	session := m.session
	read := func() inboxLoaded {
		items, err := session.InboxHeaders(ctx)
		result := inboxLoaded{generation: gen}
		if err != nil {
			result.status = sessionError
		} else {
			result.items = make([]inboxEntry, len(items))
			for i, metadata := range items {
				result.items[i] = formatEntry(metadata)
			}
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
				events <- inboxAuthorized{generation: gen, next: next}
				if ctx.Err() == nil {
					events <- read()
				}
			}
		}()
		return next()
	}
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if m.width != msg.Width || m.height != msg.Height {
			m.width, m.height = msg.Width, msg.Height
			m.authorizationPage = 0
		}
		if m.viewer != nil {
			_, cmd := m.viewer.Update(msg)
			return m, cmd
		}
	case authorizationPrompt:
		if msg.generation == m.generation {
			m.authorizationURL = terminalText(msg.url)
			return m, msg.next
		}
	case inboxAuthorized:
		if msg.generation == m.generation && m.screen == connecting {
			m.screen, m.useSaved, m.loadingInbox = inbox, false, true
			m.cacheReady = true
			m.authorizationURL = ""
			return m, msg.next
		}
	case inboxLoaded:
		if msg.generation == m.generation {
			m.invalidate()
			silent := m.startupRestore
			m.startupRestore, m.loadingInbox = false, false
			m.status = msg.status
			if m.status == "" {
				m.cacheReady = true
				m.page = msg.items
				m.applyFilter()
				if m.screen != setup {
					m.screen, m.useSaved = inbox, false
					return m, m.autoPreview()
				}
				if !m.switchAccount {
					m.useSaved = true
				}
			} else {
				m.screen = setup
				if silent {
					m.status = ""
				}
			}
		}
	case inboxStreamEvent:
		return m, m.applyInboxStream(msg)
	case bodyLoaded:
		if msg.generation == m.bodyGeneration && (m.screen == detail || m.screen == inbox || m.screen == setup && m.cacheReady) {
			if m.bodyCancel != nil {
				m.bodyCancel()
				m.bodyCancel = nil
			}
			m.setBody(msg.text, msg.status, msg.styled, msg.html)
			m.keepBody(msg)
		}
	case viewerClosedMsg:
		if msg.err != nil {
			m.viewerNotice = "The renderer session did not shut down cleanly: " + msg.err.Error()
		}
	case tea.MouseMsg:
		// Mientras el visor está abierto el ratón es suyo: la rueda desplaza y
		// el arrastre selecciona. Fuera de él la TUI no usa el ratón y los
		// eventos no cambian nada, como hasta ahora.
		if m.viewer != nil {
			_, cmd := m.viewer.Update(msg)
			return m, cmd
		}
		return m, nil
	case bodyVerified:
		if msg.generation == m.bodyGeneration && msg.id == m.bodyID {
			m.setBody(msg.text, msg.status, msg.styled, msg.html)
			m.keepBody(bodyLoaded{text: msg.text, status: msg.status, styled: msg.styled, html: msg.html})
		}
	case tea.KeyMsg:
		return m, m.key(msg)
	}
	// Las respuestas asíncronas del visor integrado no son de la bandeja: se
	// reenvían al visor para que pinte su siguiente frame.
	if m.viewer != nil && m.viewer.Owns(msg) {
		_, cmd := m.viewer.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *model) key(key tea.KeyMsg) tea.Cmd {
	// El visor a pantalla completa es el único receptor de las teclas mientras
	// está abierto: ni la ayuda ni los paneles laterales compiten con él.
	if m.viewer != nil {
		return m.viewerKey(key)
	}
	if m.helpKey(key) {
		return nil
	}
	if cmd, handled := m.sideKey(key); handled {
		return cmd
	}
	if m.screen == inbox && m.filterEditing && key.Type != tea.KeyCtrlC {
		m.filterKey(key)
		return m.autoPreview()
	}
	if key.Type == tea.KeyCtrlC || (m.screen != setup && !key.Paste && key.String() == "q") {
		m.invalidate()
		m.clearBody()
		return tea.Quit
	}
	if !key.Paste && key.String() == "l" && (m.screen == inbox || m.screen == detail) {
		switch m.layout {
		case stacked:
			m.layout = compact
		case compact:
			m.layout = threePane
		case threePane:
			m.layout = stacked
		}
		if m.screen == detail {
			m.closeMessage()
		}
		return nil
	}
	if !key.Paste && key.String() == "c" && (m.screen == inbox || m.screen == detail) {
		m.showConnectModal()
		m.switchAccount, m.useSaved = true, false
		return nil
	}
	if !key.Paste && key.String() == "r" && (m.screen == inbox || m.screen == detail) {
		if m.loadingInbox {
			return nil
		}
		if m.streamsInbox {
			return m.retryInbox()
		}
	}
	if cmd, handled := m.paneKey(key); handled {
		return cmd
	}
	if key.Type == tea.KeyEsc && m.screen == connecting {
		m.invalidate()
		m.clearBody()
		m.status = ""
		m.screen, m.items, m.page, m.cursor = setup, nil, nil, 0
		m.filter, m.filterBefore = "", ""
		m.account, m.accountCollapsed, m.loadingInbox, m.loadIncomplete = "", false, false, false
		m.startupRestore = false
		return nil
	}
	switch m.screen {
	case setup:
		if m.session == nil || key.Paste {
			return nil
		}
		switch key.Type {
		case tea.KeyEsc:
			if m.switchAccount && m.cacheReady {
				m.screen, m.status, m.switchAccount = inbox, "", false
				return m.focusPane(m.pane)
			}
		case tea.KeyEnter:
			if m.useSaved {
				return m.resumeInbox()
			}
			return m.loadInbox(true)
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
				return m.autoPreview()
			}
		case tea.KeyDown:
			if m.cursor+1 < len(m.items) {
				m.cursor++
				return m.autoPreview()
			}
		case tea.KeyPgUp:
			if m.hasLivePreview() {
				m.scrollBody(-m.bodyPageSize())
			}
		case tea.KeyPgDown:
			if m.hasLivePreview() {
				m.scrollBody(m.bodyPageSize())
			}
		case tea.KeyEnter:
			if len(m.items) > 0 && !m.items[m.cursor].unavailable {
				return m.openMessage()
			}
		case tea.KeyRunes:
			if !key.Paste {
				switch key.String() {
				case "/":
					m.startFilter()
					return m.autoPreview()
				case "o":
					return m.openViewer()
				case "r":
					return m.loadInbox(false)
				}
			}
		}
	case detail:
		switch key.Type {
		case tea.KeyUp:
			m.scrollBody(-1)
		case tea.KeyDown:
			m.scrollBody(1)
		case tea.KeyPgUp:
			m.scrollBody(-m.bodyPageSize())
		case tea.KeyPgDown:
			m.scrollBody(m.bodyPageSize())
		case tea.KeyRunes:
			if !key.Paste && key.String() == "o" {
				return m.openViewer()
			}
		}
	}
	return nil
}
