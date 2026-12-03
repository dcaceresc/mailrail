package tui

import (
	"os"
	"path/filepath"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/renderclient"
	"mailrail/internal/tui/renderviewer"
)

const (
	// viewerIdleTimeout mantiene el proceso del renderizador durante una pausa de
	// lectura, igual que la orden render-viewer, sin dejarlo toda la sesión.
	viewerIdleTimeout = 10 * time.Minute
	// viewerRequestTimeout es el tope de cada solicitud al renderizador.
	viewerRequestTimeout = 30 * time.Second
)

const (
	// statusViewerNoBody explica por qué la tecla no abre el visor: no hay
	// mensaje seleccionado con cuerpo HTML cargado.
	statusViewerNoBody = "The full-screen viewer needs a message with an HTML body."
	// statusViewerNoRenderer explica la ausencia del binario del renderizador,
	// la única pieza externa que el visor necesita.
	statusViewerNoRenderer = "The full-screen viewer needs the renderer binary in $MAILRAIL_RENDERER."
)

// viewerClosedMsg avisa el resultado de apagar la sesión del renderizador al
// cerrar el visor. El estado de la TUI ya se recuperó al pulsar la tecla: el
// mensaje solo alimenta la línea de estado.
type viewerClosedMsg struct{ err error }

// viewerStatus explica por qué la tecla no abriría el visor. Una cadena vacía
// significa que hay mensaje, su cuerpo HTML ya está cargado y hay binario.
func (m *model) viewerStatus() string {
	if len(m.items) == 0 || m.cursor >= len(m.items) || m.items[m.cursor].unavailable ||
		m.bodyID != m.items[m.cursor].id || m.bodyHTML == "" {
		return statusViewerNoBody
	}
	if os.Getenv("MAILRAIL_RENDERER") == "" {
		return statusViewerNoRenderer
	}
	return ""
}

// openViewer prepara el documento del mensaje en un directorio temporal que el
// renderizador puede leer (RootFor del archivo), construye la sesión del
// renderizador con el binario de $MAILRAIL_RENDERER y cambia la vista al visor
// a pantalla completa. Sin las condiciones reunidas la tecla no hace nada y la
// línea de estado dice por qué: la TUI no se rompe.
func (m *model) openViewer() tea.Cmd {
	if status := m.viewerStatus(); status != "" {
		m.viewerNotice = status
		return nil
	}
	m.viewerNotice = ""
	dir, err := os.MkdirTemp("", "mailrail-viewer-")
	if err != nil {
		m.viewerNotice = "Could not prepare the full-screen viewer document: " + err.Error()
		return nil
	}
	path := filepath.Join(dir, "message.html")
	if err := os.WriteFile(path, []byte(m.bodyHTML), 0o600); err != nil {
		os.RemoveAll(dir)
		m.viewerNotice = "Could not prepare the full-screen viewer document: " + err.Error()
		return nil
	}
	root, err := renderclient.RootFor(path)
	if err != nil {
		os.RemoveAll(dir)
		m.viewerNotice = "Could not prepare the full-screen viewer document: " + err.Error()
		return nil
	}
	client := &renderclient.Client{
		Binary:         os.Getenv("MAILRAIL_RENDERER"),
		Root:           root,
		ClientName:     "mailrail-render-viewer",
		IdleTimeout:    viewerIdleTimeout,
		RequestTimeout: viewerRequestTimeout,
	}
	engine := renderviewer.NewSerialEngine(client)
	viewer := renderviewer.New(engine, path, renderviewer.Opener())
	if m.width > 0 && m.height > 0 {
		viewer.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
	}
	m.viewer, m.viewerEngine, m.viewerDir = viewer, engine, dir
	return viewer.Load()
}

// viewerKey atiende las teclas mientras el visor está a pantalla completa: el
// visor es el único receptor. Esc y q cierran y vuelven a la TUI; ctrl+c sigue
// siendo la salida de la aplicación. Los estados internos del visor (la
// confirmación de un enlace y la selección de texto) consumen sus propias
// teclas, incluida la suya de Esc.
func (m *model) viewerKey(key tea.KeyMsg) tea.Cmd {
	if key.Type == tea.KeyCtrlC {
		m.shutdownViewerNow()
		return tea.Quit
	}
	if !m.viewer.Modal() {
		if key.Type == tea.KeyEsc || key.String() == "q" {
			return m.closeViewer()
		}
	}
	_, cmd := m.viewer.Update(key)
	return cmd
}

// closeViewer cierra el visor a pantalla completa. El estado se recupera aquí,
// para que la TUI vuelva enseguida al mismo mensaje con la misma posición, y la
// sesión del renderizador se apaga y el documento temporal se borra en un
// comando aparte.
func (m *model) closeViewer() tea.Cmd {
	engine, dir := m.shutdownViewer()
	if engine == nil {
		return nil
	}
	return func() tea.Msg {
		err := engine.Close()
		if dir != "" {
			os.RemoveAll(dir)
		}
		return viewerClosedMsg{err: err}
	}
}

// shutdownViewerNow apaga la sesión y borra el documento temporal de forma
// síncrona: solo la usa la salida de la aplicación, donde no habrá otro turno
// de comandos que lo haga.
func (m *model) shutdownViewerNow() {
	engine, dir := m.shutdownViewer()
	if engine == nil {
		return
	}
	_ = engine.Close()
	if dir != "" {
		os.RemoveAll(dir)
	}
}

// shutdownViewer recupera el estado del modelo y devuelve el motor y el
// directorio temporal que el cierre debe apagar y borrar.
func (m *model) shutdownViewer() (*renderviewer.SerialEngine, string) {
	engine, dir := m.viewerEngine, m.viewerDir
	m.viewer, m.viewerEngine, m.viewerDir = nil, nil, ""
	return engine, dir
}
