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
	// statusViewerNoRenderer explica la ausencia del binario del renderizador
	// cuando se agotó el orden de búsqueda documentado, y dice cómo conseguirlo:
	// la orden que lo compila y la variable que apunta a uno ya compilado. Una
	// fila de estado que solo lamenta la ausencia no deja salida.
	statusViewerNoRenderer = "No renderer: set MAILRAIL_RENDERER or cargo build --release in mailrail-renderer-poc."
)

// viewerClosedMsg avisa el resultado de apagar la sesión del renderizador al
// cerrar el visor. El estado de la TUI ya se recuperó al pulsar la tecla: el
// mensaje solo alimenta la línea de estado.
type viewerClosedMsg struct{ err error }

// viewerRenderer resuelve el binario del renderizador en el orden documentado
// en docs/renderer/interactive-viewer.md: $MAILRAIL_RENDERER, el hermano del
// ejecutable de Mailrail y el release compilado en este árbol de trabajo. Es una
// variable para que las pruebas del visor integrado fijen el binario sin
// depender del ejecutable ni del directorio de trabajo reales.
var viewerRenderer = func() (renderclient.RendererBinary, bool) {
	return renderclient.ResolveRenderer(os.Getenv(renderclient.RendererEnv), renderclient.SelfExecutable(), renderclient.WorkingDirectory())
}

// viewerStatus explica por qué la tecla no abriría el visor: falta el mensaje o
// su cuerpo HTML. El binario del renderizador se resuelve aparte, en openViewer,
// para usar la misma ruta que se comprobó.
func (m *model) viewerStatus() string {
	if len(m.items) == 0 || m.cursor >= len(m.items) || m.items[m.cursor].unavailable ||
		m.bodyID != m.items[m.cursor].id || m.bodyHTML == "" {
		return statusViewerNoBody
	}
	return ""
}

// newViewerEngine construye la sesión del renderizador del visor. Es una
// variable para que las pruebas internas la sustituyan por un motor falso y
// ejerzan el visor integrado sin un proceso renderizador.
var newViewerEngine = func(client *renderclient.Client) renderviewer.Engine {
	return renderviewer.NewSerialEngine(client)
}

// openViewer prepara el documento del mensaje en un directorio temporal que el
// renderizador puede leer (RootFor del archivo), construye la sesión del
// renderizador con el binario que resuelve el orden documentado y cambia la vista
// al visor a pantalla completa. Sin las condiciones reunidas la tecla no hace
// nada y la línea de estado dice por qué y qué hacer: la TUI no se rompe.
func (m *model) openViewer() tea.Cmd {
	if status := m.viewerStatus(); status != "" {
		m.viewerNotice = status
		return nil
	}
	renderer, ok := viewerRenderer()
	if !ok {
		m.viewerNotice = statusViewerNoRenderer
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
		Binary:         renderer.Path,
		Root:           root,
		ClientName:     "mailrail-render-viewer",
		IdleTimeout:    viewerIdleTimeout,
		RequestTimeout: viewerRequestTimeout,
	}
	engine := newViewerEngine(client)
	viewer := renderviewer.New(engine, path, renderviewer.Opener())
	// El visor escribe sus frames y su copia al portapapeles por el stdout del
	// programa: sin escritor no se pinta nada y la copia lo dice.
	viewer.SetOut(m.stdout)
	// El protocolo de gráficos se detecta por el entorno, igual que la orden
	// render-viewer sin bandera: SIXEL cuando el terminal lo anuncia y
	// marcadores cuando no. La línea de ayuda dice cuál de los dos caminos se
	// usó, con o sin soporte.
	mode, note := renderviewer.DetectGraphics(renderviewer.GraphicsAuto, os.Getenv)
	viewer.SetGraphics(mode, note)
	// La pista de imágenes dice también qué regla del orden de búsqueda encontró
	// el binario: nadie tiene que adivinar de dónde salió el renderizador.
	viewer.SetImageNote("images: " + note + " · renderer: " + renderer.Rule)
	if m.width > 0 && m.height > 0 {
		viewer.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
	}
	m.viewer, m.viewerEngine, m.viewerDir = viewer, engine, dir
	// La rueda y el arrastre del ratón son del visor mientras está abierto: el
	// modo se apaga al cerrarlo, fuera del visor la TUI no usa el ratón.
	m.requestMouse(true)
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
	engine, dir, viewer := m.shutdownViewer()
	if viewer != nil {
		// El visor deja la pantalla limpia antes de volver: sin esto, los
		// píxeles y el texto de su último frame quedarían bajo la bandeja. El
		// modo de ratón se apaga con el mismo turno.
		viewer.Clear()
		m.requestMouse(false)
	}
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
	engine, dir, viewer := m.shutdownViewer()
	if viewer != nil {
		viewer.Clear()
		m.requestMouse(false)
	}
	if engine == nil {
		return
	}
	_ = engine.Close()
	if dir != "" {
		os.RemoveAll(dir)
	}
}

// shutdownViewer recupera el estado del modelo y devuelve el visor, el motor
// y el directorio temporal que el cierre debe limpiar, apagar y borrar.
func (m *model) shutdownViewer() (renderviewer.Engine, string, *renderviewer.Model) {
	engine, dir, viewer := m.viewerEngine, m.viewerDir, m.viewer
	m.viewer, m.viewerEngine, m.viewerDir = nil, nil, ""
	return engine, dir, viewer
}
