package renderviewer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mailrail/internal/renderclient"
)

const (
	// cellWidthPX y cellHeightPX convierten píxeles CSS en celdas de terminal. Los
	// dos salen del texto del propio fixture: una línea de 15 px avanza unos 6,5 px
	// por carácter y ocupa 23 px de caja de línea, así que una tirada cae en
	// aproximadamente una celda por carácter y una fila por línea. Son constantes,
	// no un modelo tipográfico: el texto proporcional, los títulos y las tablas son
	// aproximaciones de una correspondencia que esta rebanada no resuelve.
	//
	// Se elige 5,5 px por celda, por debajo del avance del cuerpo, para que el texto
	// de cada tirada quepa en su caja; con 6,5 px el pie de 12 px se cortaba.
	cellWidthPX  = 5.5
	cellHeightPX = 22.0

	// statusRows es el espacio reservado bajo el documento: estado y ayuda.
	statusRows = 2
	// scrollRows son las filas de terminal que cubre un paso de scroll.
	scrollRows = 3
	// resizeDebounce agrupa una ráfaga de redimensiones en una sola remaquetación.
	// El renderizador no encola el trabajo intermedio por el cliente.
	resizeDebounce = 150 * time.Millisecond

	// dragThresholdCells es la distancia, en celdas y por eje, que el puntero
	// debe recorrer para que una pulsación con movimiento cuente como arrastre.
	// Dos celdas: un temblor de una celda entre pulsar y soltar sigue siendo un
	// clic, que es lo que hacía la capa antes de seleccionar arrastrando, y a
	// partir de ahí el gesto es deliberado. La unidad es la celda porque es lo
	// único que informa el evento de ratón; el tamaño en píxeles de una celda no
	// se conoce en todas las plataformas, así que el umbral no depende de él.
	dragThresholdCells = 2
)

// Engine es la parte del cliente de render que necesita el visor. Es una
// interfaz para poder probar el modelo sin un proceso renderizador, y es
// exportada para que el modelo que integra el visor pueda aportar un motor
// propio, igual que hace SerialEngine.
type Engine interface {
	Load(ctx context.Context, path string, viewport renderclient.Viewport, offsetY float64) (renderclient.Document, error)
	Layout(ctx context.Context, documentID uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Layout, error)
	Scroll(ctx context.Context, documentID uint64, offsetY float64, viewport renderclient.Viewport) (renderclient.Summary, error)
	Resize(ctx context.Context, documentID uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Summary, error)
	// Images devuelve las cajas con los bytes codificados de cada imagen visible.
	// Es la fuente normal de píxeles; Render queda como respaldo explícito.
	Images(ctx context.Context, documentID uint64) ([]renderclient.Image, error)
	// Render devuelve el PNG del viewport en su frame binario. En el modo híbrido
	// solo lo usa el camino de respaldo, que recorta cada caja de ese frame; en el
	// modo visual es la fuente única del raster.
	Render(ctx context.Context, documentID uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Render, error)
	// HitTest resuelve por coordenadas qué hay en un punto del viewport. Es la
	// operación con la que el clic del modo visual encuentra un enlace.
	HitTest(ctx context.Context, documentID uint64, x, y float64) (renderclient.Hit, error)
	Describe() string
	Close() error
}

// confirmation es el paso explícito entre enfocar un enlace y abrirlo.
type confirmation struct {
	href string
}

// loadedMsg es el primer frame de un documento, o el respaldo de texto plano.
type loadedMsg struct {
	document renderclient.Document
	layout   renderclient.Layout
	graphics graphicsPlan
	// visual es el raster del viewport en el modo visual. En el modo híbrido es
	// el plan vacío y el cuerpo lo dibujan las tiradas de texto.
	visual   visualPlan
	plain    []string
	fallback string
	elapsed  time.Duration
	err      error
}

// relayoutMsg es cualquier maquetación posterior: un scroll o un redimensionado.
type relayoutMsg struct {
	layout   renderclient.Layout
	graphics graphicsPlan
	visual   visualPlan
	summary  renderclient.Summary
	elapsed  time.Duration
	err      error
}

// resizeTickMsg salta cuando se cierra la ventana de espera de una ráfaga de
// redimensiones.
type resizeTickMsg struct {
	seq int
}

// openedMsg informa el resultado de entregar un enlace al abridor del sistema.
type openedMsg struct {
	href string
	err  error
}

type Model struct {
	engine  Engine
	path    string
	openURL func(string) error
	now     func() time.Time
	// out es el único escritor de frames. Sin él (pruebas y -snapshot) el modelo
	// no escribe nada y el llamador pide el frame explícitamente.
	out io.Writer

	width, height int
	offsetY       float64

	// mode elige la representación: texto nativo con imágenes por caja (híbrido)
	// o el viewport entero como un raster (visual). El valor cero es híbrido.
	mode RepresentationMode

	document renderclient.Document
	layout   renderclient.Layout
	loaded   bool
	links    []renderclient.Link
	focus    int

	// graphics es el protocolo con el que se dibujan las cajas de imagen y
	// graphicsNote explica por qué se eligió.
	graphics     GraphicsMode
	graphicsNote string
	// ImageSource elige de dónde salen los píxeles y metrics es el tamaño real de
	// celda que el visor consultó al terminal.
	ImageSource ImageSource
	metrics     cellMetrics
	// imageSourcePath dice qué camino dibujó las imágenes y imageScaleNote qué
	// regla de tamaño se aplicó. Los dos salen en la línea de estado: el respaldo
	// y el dibujo 1:1 se anuncian, nunca se callan.
	imageSourcePath string
	imageScaleNote  string
	// images son las secuencias ya codificadas de esta maquetación. Se vacían en
	// cuanto cambia la geometría, para que un frame intermedio no repinte píxeles
	// de una maquetación anterior.
	images      []imageGraphic
	graphicsErr string
	// raster es el viewport entero en una secuencia SIXEL (modo visual). Se vacía
	// con la misma regla que images: ninguna maquetación vieja sobrevive a un
	// scroll, un redimensionado o una recarga. visualNote explica su ausencia y
	// visualPath/visualScale qué camino y qué tamaño se aplicaron.
	raster      *imageGraphic
	visualNote  string
	visualPath  string
	visualScale string
	quitting    bool
	// lastFrame es el último frame escrito, para no repetir un gráfico cuando
	// nada visible cambió.
	lastFrame string

	confirm *confirmation

	// sel es la selección de texto del modo híbrido: un rectángulo anclado en
	// coordenadas del documento que se dibuja invertido y se copia con OSC 52.
	// selCursor es la celda del panel donde queda el cursor de selección, incluso
	// fuera del modo de selección, para que v vuelva a empezar ahí.
	sel       selectionState
	selCursor cellPos
	// mousePress es la celda donde empezó la pulsación izquierda y mousePressed
	// dice que sigue pulsada: son lo que un arrastre convierte en selección.
	// dragging dice que el arrastre ya empezó: manda sobre el clic, así que la
	// respuesta de hit_test que llegue tarde no puede proponer el enlace.
	mousePress   cellPos
	mousePressed bool
	dragging     bool

	plain       []string
	plainOffset int
	fallback    string
	// imageNote es el texto que la línea de ayuda muestra sobre las imágenes:
	// qué protocolo de gráficos se eligió y por qué. El modelo que integra el
	// visor lo fija al abrirlo; la orden render-viewer no lo fija.
	imageNote  string
	renderer   string
	status     string
	notice     string
	layoutMS   time.Duration
	firstFrame time.Duration
	resizeSeq  int
}

func New(engine Engine, path string, openURL func(string) error) *Model {
	metrics := detectCellMetrics()
	return &Model{
		engine:       engine,
		path:         path,
		openURL:      openURL,
		now:          time.Now,
		focus:        -1,
		graphics:     GraphicsPlaceholders,
		graphicsNote: "placeholders (no graphics support detected)",
		ImageSource:  ImageSourceAuto,
		metrics:      metrics,
		renderer:     engine.Describe(),
		// A default size keeps the first frame useful on a terminal that never
		// reports its own: the first WindowSizeMsg replaces it.
		width:  envInt("COLUMNS", 100),
		height: envInt("LINES", 30),
	}
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.loadCmd(), tea.WindowSize())
}

// viewport es el viewport en píxeles CSS en el que el renderizador maqueta.
func (m *Model) viewport() renderclient.Viewport {
	return renderclient.Viewport{
		Width:  int(float64(m.width)*cellWidthPX + 0.5),
		Height: int(float64(m.contentRows())*cellHeightPX + 0.5),
	}
}

// contentRows son las filas de terminal que quedan para el cuerpo del documento.
func (m *Model) contentRows() int {
	rows := m.height - statusRows
	if rows < 1 {
		rows = 1
	}
	return rows
}

// loadCmd carga el fixture y produce su primer frame.
func (m *Model) loadCmd() tea.Cmd {
	path, viewport, graphics := m.path, m.viewport(), m.graphics
	source, metrics, mode := m.ImageSource, m.metrics, m.mode
	columns, rows := m.width, m.contentRows()
	engine, now := m.engine, m.now
	started := now()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		document, err := engine.Load(ctx, path, viewport, 0)
		if err != nil {
			plain, _ := m.plainFallback()
			return loadedMsg{err: err, elapsed: now().Sub(started), plain: plain, fallback: "plain text"}
		}
		layout, err := engine.Layout(ctx, document.ID, viewport, 0)
		if err != nil {
			plain, _ := m.plainFallback()
			return loadedMsg{err: err, elapsed: now().Sub(started), plain: plain, fallback: "plain text"}
		}
		if mode == ModeVisual {
			visual := prepareVisualRaster(ctx, engine, layout, layout.Viewport, columns, rows, graphics, metrics)
			return loadedMsg{document: document, layout: layout, visual: visual, elapsed: now().Sub(started)}
		}
		plan := prepareGraphics(ctx, engine, layout, viewport, columns, rows, graphics, source, metrics)
		return loadedMsg{document: document, layout: layout, graphics: plan, elapsed: now().Sub(started)}
	}
}

// plainFallback lee el fixture y lo reduce a texto. Es el camino que toma el visor
// cuando falta el binario de Rust, para que el mensaje siga legible. Se ejecuta
// dentro de un comando, así que devuelve su resultado en vez de tocar el modelo
// que posee Update.
func (m *Model) plainFallback() ([]string, string) {
	raw, err := os.ReadFile(m.path)
	if err != nil {
		return []string{plainText(fmt.Sprintf("Cannot read %s: %v", filepath.Base(m.path), err))}, "unreadable"
	}
	lines, err := renderclient.PlainText(fallbackMarkup(m.path, raw), m.width, m.contentRows())
	if err != nil {
		return []string{plainText(fmt.Sprintf("Plain text fallback failed: %v", err))}, "plain text"
	}
	return lines, "plain text"
}

// scrollCmd pide al renderizador un desplazamiento autoritativo y después la
// geometría en ese desplazamiento. El protocolo informa el offset aplicado con
// scroll y las cajas con get_layout, así que cuesta dos pasadas de maquetación;
// queda documentado como limitación de esta rebanada. Con SIXEL activo se piden
// además los bytes de cada imagen (o el render del viewport en el respaldo).
func (m *Model) scrollCmd(target float64) tea.Cmd {
	documentID, viewport, offset := m.document.ID, m.viewport(), target
	columns, rows, graphics := m.width, m.contentRows(), m.graphics
	source, metrics, mode := m.ImageSource, m.metrics, m.mode
	engine, now := m.engine, m.now
	started := now()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		summary, err := engine.Scroll(ctx, documentID, offset, viewport)
		if err != nil {
			return relayoutMsg{err: err, elapsed: now().Sub(started)}
		}
		layout, err := engine.Layout(ctx, documentID, viewport, summary.Scroll.Applied)
		if err != nil {
			return relayoutMsg{summary: summary, err: err, elapsed: now().Sub(started)}
		}
		if mode == ModeVisual {
			visual := prepareVisualRaster(ctx, engine, layout, layout.Viewport, columns, rows, graphics, metrics)
			return relayoutMsg{layout: layout, visual: visual, summary: summary, elapsed: now().Sub(started)}
		}
		plan := prepareGraphics(ctx, engine, layout, viewport, columns, rows, graphics, source, metrics)
		return relayoutMsg{layout: layout, graphics: plan, summary: summary, elapsed: now().Sub(started)}
	}
}

// resizeCmd remaqueta para el último tamaño del terminal.
func (m *Model) resizeCmd() tea.Cmd {
	documentID, viewport, offset := m.document.ID, m.viewport(), m.offsetY
	columns, rows, graphics := m.width, m.contentRows(), m.graphics
	source, metrics, mode := m.ImageSource, m.metrics, m.mode
	engine, now := m.engine, m.now
	started := now()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		summary, err := engine.Resize(ctx, documentID, viewport, offset)
		if err != nil {
			return relayoutMsg{err: err, elapsed: now().Sub(started)}
		}
		layout, err := engine.Layout(ctx, documentID, viewport, summary.Scroll.Applied)
		if err != nil {
			return relayoutMsg{summary: summary, err: err, elapsed: now().Sub(started)}
		}
		if mode == ModeVisual {
			visual := prepareVisualRaster(ctx, engine, layout, layout.Viewport, columns, rows, graphics, metrics)
			return relayoutMsg{layout: layout, visual: visual, summary: summary, elapsed: now().Sub(started)}
		}
		plan := prepareGraphics(ctx, engine, layout, viewport, columns, rows, graphics, source, metrics)
		return relayoutMsg{layout: layout, graphics: plan, summary: summary, elapsed: now().Sub(started)}
	}
}

// openCmd corre solo después de que el usuario confirme. La URL se valida otra vez
// aquí: un mensaje puede llevar cualquier href y solo se abren enlaces web y de
// correo.
func (m *Model) openCmd(href string) tea.Cmd {
	open := m.openURL
	return func() tea.Msg {
		target, err := renderclient.OpenableURL(href)
		if err != nil {
			return openedMsg{href: href, err: err}
		}
		if open == nil {
			return openedMsg{href: target, err: errors.New("no system Opener is configured")}
		}
		return openedMsg{href: target, err: open(target)}
	}
}

// Update aplica el mensaje y escribe el frame completo, salvo que el visor esté
// cerrándose: entonces solo deja la pantalla limpia. Escribir aquí mantiene un
// único escritor para texto y gráficos.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	Model, cmd := m.update(msg)
	if m.quitting {
		m.clear()
		return Model, cmd
	}
	m.paint()
	return Model, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width <= 0 || msg.Height <= 0 {
			// A terminal that cannot report its size must not erase the default.
			return m, nil
		}
		m.width, m.height = msg.Width, msg.Height
		// El tamaño de celda también puede cambiar con el tamaño de la ventana (por
		// ejemplo, al cambiar la fuente del terminal), así que se vuelve a
		// preguntar en vez de reutilizar el valor anterior.
		m.metrics = detectCellMetrics()
		// Las celdas donde se dibujan los gráficos cambian con el tamaño: los
		// píxeles anteriores no se pueden reutilizar, ni los de cada imagen ni el
		// raster del viewport.
		m.images = nil
		m.raster = nil
		if m.loaded || m.fallback != "" {
			m.resizeSeq++
			seq := m.resizeSeq
			return m, tea.Tick(resizeDebounce, func(time.Time) tea.Msg { return resizeTickMsg{seq: seq} })
		}
		return m, nil
	case resizeTickMsg:
		if msg.seq != m.resizeSeq || (!m.loaded && m.fallback == "") {
			return m, nil
		}
		if !m.loaded {
			return m, nil
		}
		return m, m.resizeCmd()
	case loadedMsg:
		m.layoutMS = msg.elapsed
		if msg.err != nil {
			m.loaded = false
			m.document = renderclient.Document{}
			m.layout = renderclient.Layout{}
			m.links = nil
			m.images = nil
			m.raster = nil
			m.graphicsErr = ""
			m.imageSourcePath = ""
			m.imageScaleNote = ""
			m.visualNote = ""
			m.visualPath = ""
			m.visualScale = ""
			m.focus = -1
			m.clearSelection()
			m.plain = msg.plain
			m.plainOffset = 0
			if msg.fallback != "" {
				m.fallback = msg.fallback
			}
			m.status = statusForError(msg.err)
			m.notice = "The renderer could not draw this message; showing plain text."
			if m.firstFrame == 0 {
				m.firstFrame = msg.elapsed
			}
			return m, nil
		}
		m.loaded = true
		m.fallback = ""
		m.plain = nil
		m.document = msg.document
		m.clearSelection()
		m.setLayout(msg.layout, msg.graphics, msg.visual)
		if m.firstFrame == 0 {
			m.firstFrame = msg.elapsed
		}
		m.status = fmt.Sprintf("document %d · %s", msg.document.ID, msg.document.Kind)
		m.notice = ""
		return m, nil
	case relayoutMsg:
		m.layoutMS = msg.elapsed
		if msg.err != nil {
			// La geometría anterior tampoco vale: sus píxeles describen otra
			// pasada de maquetación.
			m.images = nil
			m.raster = nil
			m.imageSourcePath = ""
			m.imageScaleNote = ""
			m.notice = statusForError(msg.err)
			return m, nil
		}
		m.setLayout(msg.layout, msg.graphics, msg.visual)
		m.offsetY = m.layout.Scroll.Applied
		m.notice = ""
		return m, nil
	case openedMsg:
		if msg.err != nil {
			m.notice = "Not opened: " + statusForError(msg.err)
			return m, nil
		}
		m.notice = "Opened " + msg.href + " in the system browser."
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	case tea.MouseMsg:
		return m.handleMouse(msg)
	case hitTestMsg:
		return m.handleHitTest(msg)
	}
	return m, nil
}

// handleMouse es la capa de interacción del ratón, compartida por los dos
// modos: la rueda desplaza por el mismo camino del teclado, un clic izquierdo
// resuelve el objetivo con hit_test y un arrastre izquierdo selecciona el
// texto que recorre. Abrir un enlace sigue exigiendo la confirmación
// explícita, en los dos modos. Sin documento cargado no hay geometría que
// preguntar: el clic no hace nada, aunque la rueda sigue desplazando el
// respaldo de texto plano.
func (m *Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	switch msg.Action {
	case tea.MouseActionPress:
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			return m, m.scrollBy(-scrollRows)
		case tea.MouseButtonWheelDown:
			return m, m.scrollBy(scrollRows)
		case tea.MouseButtonLeft:
			// La pulsación fija el ancla del arrastre; el objetivo del clic se
			// resuelve más abajo, igual que siempre. Un clic nuevo vuelve a
			// escuchar el resultado del motor: el arrastre anterior ya no manda.
			m.mousePressed = true
			m.dragging = false
			m.mousePress = m.clampCell(cellPos{col: msg.X, row: msg.Y})
		default:
			return m, nil
		}
	case tea.MouseActionMotion:
		if msg.Button != tea.MouseButtonLeft || !m.mousePressed {
			return m, nil
		}
		return m, m.dragSelectionTo(msg.X, msg.Y)
	case tea.MouseActionRelease:
		m.mousePressed = false
		return m, nil
	}
	if msg.Button != tea.MouseButtonLeft {
		return m, nil
	}
	if !m.loaded {
		return m, nil
	}
	// La capa de estado no es contenido del mensaje: un clic ahí no es un clic al
	// documento y no se pregunta al motor.
	if msg.X < 0 || msg.Y < 0 || msg.X >= m.width || msg.Y >= m.contentRows() {
		return m, nil
	}
	x, y := cellToPoint(msg.X, msg.Y)
	return m, m.hitTestCmd(x, y)
}

// dragSelectionTo extiende la selección hasta la celda del arrastre, anclada
// en la pulsación. Un movimiento menor que dragThresholdCells sigue siendo el
// clic que empezó en la pulsación: no toca la confirmación pendiente ni abre
// selección. Al llegar al umbral el arrastre manda, así que retira la
// confirmación pendiente de un enlace y limpia el aviso anterior.
func (m *Model) dragSelectionTo(col, row int) tea.Cmd {
	head := m.clampCell(cellPos{col: col, row: row})
	if !m.dragging && cellDistance(m.mousePress, head) < dragThresholdCells {
		return nil
	}
	m.dragging = true
	m.confirm = nil
	m.applySelectionCells(m.mousePress, head)
	m.notice = ""
	return nil
}

// cellDistance es la distancia de Chebyshev entre dos celdas: cuántas celdas
// hay que recorrer en el eje que más se movió. Se mide por eje porque el
// evento de ratón llega en celdas y el tamaño de una celda no se conoce en
// todas las plataformas, así que una media entre ejes inventaría una.
func cellDistance(a, b cellPos) int {
	cols, rows := a.col-b.col, a.row-b.row
	if cols < 0 {
		cols = -cols
	}
	if rows < 0 {
		rows = -rows
	}
	if rows > cols {
		return rows
	}
	return cols
}

// handleHitTest adopta el resultado del clic. Abrir un enlace sigue siendo el
// único paso que sale del terminal, así que un clic solo propone el enlace: la
// confirmación explícita sigue haciendo falta. Mientras un arrastre está en
// curso el resultado se descarta entero: la pulsación que lo pidió ya no es un
// clic, y adoptarlo volvería a crear la confirmación que el arrastre retiró.
func (m *Model) handleHitTest(msg hitTestMsg) (tea.Model, tea.Cmd) {
	if m.dragging {
		return m, nil
	}
	if msg.err != nil {
		m.notice = "hit test: " + statusForError(msg.err)
		return m, nil
	}
	if msg.hit.Link == nil {
		m.notice = "No link at that point."
		return m, nil
	}
	if _, err := renderclient.OpenableURL(msg.hit.Link.Href); err != nil {
		m.notice = "Not opened: " + statusForError(err)
		return m, nil
	}
	m.focus = m.focusForLink(msg.hit.Link.Href, msg.hit.Link.Box)
	m.confirm = &confirmation{href: msg.hit.Link.Href}
	m.notice = ""
	return m, nil
}

func (m *Model) setLayout(layout renderclient.Layout, plan graphicsPlan, visual visualPlan) {
	m.layout = layout
	m.images = plan.images
	m.graphicsErr = plan.note
	m.imageSourcePath = plan.path
	m.imageScaleNote = plan.scale
	m.raster = visual.raster
	m.visualNote = visual.note
	m.visualPath = visual.path
	m.visualScale = visual.scale
	m.offsetY = layout.Scroll.Applied
	m.links = layout.FocusableLinks()
	if m.focus >= len(m.links) {
		m.focus = len(m.links) - 1
	}
}

func (m *Model) handleKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.confirm != nil {
		switch key.String() {
		case "y", "Y":
			target := m.confirm.href
			m.confirm = nil
			return m, m.openCmd(target)
		case "n", "N", "esc":
			m.confirm = nil
			m.notice = "Link not opened."
			return m, nil
		}
		return m, nil
	}
	// El modo de selección es modal: las flechas y hjkl mueven el cursor de
	// celda en vez de desplazar el documento. Las demás teclas conservan su
	// comportamiento, así que el scroll sigue posible con la selección abierta.
	if m.sel.active {
		switch key.String() {
		case "up", "k":
			m.moveSelectionCursor(0, -1)
			return m, nil
		case "down", "j":
			m.moveSelectionCursor(0, 1)
			return m, nil
		case "left", "h":
			m.moveSelectionCursor(-1, 0)
			return m, nil
		case "right", "l":
			m.moveSelectionCursor(1, 0)
			return m, nil
		case "v":
			m.reanchorSelection()
			return m, nil
		case "y", "Y":
			// Sin escritor no hay secuencia que llegue al terminal: la línea de
			// aviso lo dice en vez de anunciar una copia que nunca ocurrió. La
			// orden render-viewer siempre tiene escritor; -snapshot escribe el
			// resultado por su cuenta con RunSnapshot.
			if m.out == nil {
				m.notice = "Not copied: no clipboard writer is configured."
				return m, nil
			}
			payload, _, err := m.copySelection()
			if err != nil {
				return m, nil
			}
			_, _ = io.WriteString(m.out, payload)
			return m, nil
		case "esc":
			m.clearSelection()
			m.notice = "Selection cleared."
			return m, nil
		}
	}
	switch key.String() {
	case "ctrl+c", "q":
		m.quitting = true
		return m, tea.Quit
	case "down", "j":
		return m, m.scrollBy(scrollRows)
	case "up", "k":
		return m, m.scrollBy(-scrollRows)
	case "pgdown", " ":
		return m, m.scrollBy(m.contentRows())
	case "pgup", "b":
		return m, m.scrollBy(-m.contentRows())
	case "home", "g":
		return m, m.scrollTo(0)
	case "end", "G":
		return m, m.scrollTo(m.maxOffset())
	case "tab":
		return m, m.focusShift(1)
	case "shift+tab":
		return m, m.focusShift(-1)
	case "enter":
		return m, m.beginOpen()
	case "v":
		if m.mode != ModeHybrid {
			m.notice = "Selection is a hybrid-mode feature."
			return m, nil
		}
		m.startSelection()
		return m, nil
	case "R":
		m.resizeSeq++
		// Cambiar de mensaje no puede dejar en pantalla los píxeles del anterior:
		// el raster se descarta antes de pedir el documento nuevo. El modo híbrido
		// conserva su comportamiento de siempre.
		if m.mode == ModeVisual {
			m.raster = nil
		}
		return m, m.loadCmd()
	}
	return m, nil
}

// maxOffset es el desplazamiento máximo que aún muestra parte del documento.
func (m *Model) maxOffset() float64 {
	if !m.loaded {
		return 0
	}
	limit := float64(m.layout.Page.Height - m.viewport().Height)
	if limit < 0 {
		return 0
	}
	return limit
}

func (m *Model) scrollBy(rows int) tea.Cmd {
	if !m.loaded {
		// El respaldo de texto plano se desplaza en filas de terminal.
		limit := len(m.plain) - m.contentRows()
		if limit < 0 {
			limit = 0
		}
		m.plainOffset += rows
		if m.plainOffset < 0 {
			m.plainOffset = 0
		}
		if m.plainOffset > limit {
			m.plainOffset = limit
		}
		return nil
	}
	return m.scrollTo(m.offsetY + float64(rows)*cellHeightPX)
}

func (m *Model) scrollTo(target float64) tea.Cmd {
	if !m.loaded {
		return nil
	}
	if target < 0 {
		target = 0
	}
	if limit := m.maxOffset(); target > limit {
		target = limit
	}
	if target == m.offsetY {
		return nil
	}
	// El desplazamiento se aplica cuando el renderizador lo confirma: así un
	// frame intermedio no repite un gráfico en la celda anterior.
	return m.scrollCmd(target)
}

// focusShift mueve el foco del teclado entre enlaces y desplaza el enfocado al
// viewport, para que el resaltado siempre se vea.
func (m *Model) focusShift(delta int) tea.Cmd {
	if !m.loaded {
		m.notice = "No links in the plain-text fallback."
		return nil
	}
	if len(m.links) == 0 {
		m.notice = "This message has no links."
		return nil
	}
	switch {
	case m.focus < 0 && delta > 0:
		m.focus = 0
	case m.focus < 0:
		m.focus = len(m.links) - 1
	default:
		m.focus = (m.focus + delta + len(m.links)) % len(m.links)
	}
	m.notice = ""
	return m.revealFocus()
}

func (m *Model) revealFocus() tea.Cmd {
	link := m.links[m.focus]
	height := float64(m.viewport().Height)
	switch {
	case link.Y < 0:
		return m.scrollTo(m.offsetY + link.Y)
	case link.Y+link.Height > height:
		return m.scrollTo(m.offsetY + link.Y + link.Height - height)
	}
	return nil
}

// beginOpen pregunta antes de actuar. Abrir un enlace es la única operación del
// visor que sale del terminal, así que siempre necesita confirmación explícita.
func (m *Model) beginOpen() tea.Cmd {
	if !m.loaded || len(m.links) == 0 || m.focus < 0 {
		m.notice = "Focus a link with tab before opening it."
		return nil
	}
	link := m.links[m.focus]
	if _, err := renderclient.OpenableURL(link.Href); err != nil {
		m.notice = "Not opened: " + statusForError(err)
		return nil
	}
	m.confirm = &confirmation{href: link.Href}
	m.notice = ""
	return nil
}

// cellDocPoint convierte una celda del panel al punto del documento, en
// píxeles CSS, que esa celda muestra ahora: el centro de la celda más el
// desplazamiento aplicado. Es lo que hace que la selección ancle al documento y
// sobreviva al scroll.
func (m *Model) cellDocPoint(c cellPos) floatPoint {
	x, y := cellToPoint(c.col, c.row)
	return floatPoint{x: x, y: y + m.offsetY}
}

// clampCell recorta una celda al panel dibujado: la selección nunca sale de
// las columnas y filas del terminal.
func (m *Model) clampCell(c cellPos) cellPos {
	if c.col < 0 {
		c.col = 0
	}
	if c.col > m.width-1 {
		c.col = m.width - 1
	}
	if c.row < 0 {
		c.row = 0
	}
	if c.row > m.contentRows()-1 {
		c.row = m.contentRows() - 1
	}
	return c
}

// startSelection abre el modo de selección con el ancla en el cursor de celda.
// Sin geometría del renderizador no hay tiradas que seleccionar: el respaldo
// de texto plano lo dice y no entra en el modo.
func (m *Model) startSelection() {
	if !m.loaded {
		m.notice = "Selection needs the renderer geometry."
		return
	}
	m.sel = selectionState{active: true, anchor: m.selCursor, cursor: m.selCursor}
	point := m.cellDocPoint(m.selCursor)
	m.sel.anchorPt, m.sel.headPt = point, point
	m.notice = ""
}

// reanchorSelection vuelve a fijar el ancla en el cursor actual.
func (m *Model) reanchorSelection() {
	m.sel.anchor = m.sel.cursor
	point := m.cellDocPoint(m.sel.cursor)
	m.sel.anchorPt = point
	m.notice = ""
}

// moveSelectionCursor mueve el cursor de celda dentro del panel y extiende la
// selección hasta él. La cabeza se captura con el desplazamiento del momento,
// así que un scroll posterior no la mueve.
func (m *Model) moveSelectionCursor(dc, dr int) {
	c := m.clampCell(cellPos{col: m.sel.cursor.col + dc, row: m.sel.cursor.row + dr})
	m.sel.cursor = c
	m.selCursor = c
	m.sel.headPt = m.cellDocPoint(c)
}

// clearSelection deja la selección vacía: al cambiar de mensaje no puede
// sobrevivir ninguna selección del mensaje anterior.
func (m *Model) clearSelection() {
	m.sel = selectionState{}
}

// applySelectionCells fija la selección a dos celdas del panel, recortadas a
// él. Es el camino de -snapshot: reproduce con celdas lo que el teclado hace
// con v y los movimientos, sin interacción.
func (m *Model) applySelectionCells(anchor, head cellPos) {
	anchor, head = m.clampCell(anchor), m.clampCell(head)
	m.selCursor = head
	m.sel = selectionState{active: true, anchor: anchor, cursor: head}
	anchorPt, headPt := m.cellDocPoint(anchor), m.cellDocPoint(head)
	m.sel.anchorPt, m.sel.headPt = anchorPt, headPt
}

// copySelection reúne el texto de la selección y construye la secuencia OSC 52.
// Devuelve la secuencia para que cada llamador la escriba con su único
// escritor: el modo interactivo escribe en m.out y -snapshot la imprime junto
// al frame. Una selección vacía o por encima del tope se rechaza con el motivo
// en la línea de aviso: nunca se copia nada sin decirlo.
func (m *Model) copySelection() (string, int, error) {
	text := m.selectionText()
	payload, err := buildClipboardPayload(text)
	if err != nil {
		m.notice = "Not copied: " + err.Error()
		return "", 0, err
	}
	m.notice = fmt.Sprintf("Copied %d bytes to the clipboard (OSC 52).", len(text))
	return payload, len(text), nil
}

// selectionText reúne el texto de las celdas dentro de la selección, con la
// misma rejilla que dibuja el frame: seleccionar es seleccionar lo visible.
func (m *Model) selectionText() string {
	if !m.sel.active || !m.loaded {
		return ""
	}
	box := m.sel.viewBox(m.offsetY, m.viewport())
	if box == nil {
		return ""
	}
	canvas := layoutCanvas(m.layout, m.width, m.contentRows(), m.focusHref(), func(index int) bool { return m.drawnImages()[index] }, box)
	return canvas.selectedText(*box)
}

// focusHref es el href del enlace enfocado, o vacío.
func (m *Model) focusHref() string {
	if m.focus >= 0 && m.focus < len(m.links) {
		return m.links[m.focus].Href
	}
	return ""
}

// drawnImages dice qué cajas de imagen ya tienen sus píxeles dibujados.
func (m *Model) drawnImages() map[int]bool {
	drawn := make(map[int]bool, len(m.images))
	for _, graphic := range m.images {
		drawn[graphic.reportIndex] = true
	}
	return drawn
}

func statusForError(err error) string {
	switch {
	case errors.Is(err, renderclient.ErrUnavailable):
		return "renderer unavailable: " + err.Error()
	case errors.Is(err, renderclient.ErrTimeout):
		return "renderer timed out: " + err.Error()
	default:
		return err.Error()
	}
}

// View dibuja el cuerpo, la línea de estado y la de ayuda o confirmación. No
// incluye los gráficos: `frame` los coloca después del texto.
func (m *Model) View() string {
	if m.width <= 0 || m.height <= 0 {
		return "Waiting for the terminal size…"
	}
	rows := m.contentRows()
	body := m.bodyLines(rows)
	for len(body) < rows {
		body = append(body, "")
	}
	lines := append(body, m.statusLine(), m.hintLine())
	return strings.Join(lines, "\n")
}

func (m *Model) bodyLines(rows int) []string {
	// En el modo visual con raster el cuerpo son píxeles: no se duplica el texto
	// nativo debajo de la imagen. Si el raster no existe (sin SIXEL o render
	// fallido), el cuerpo vuelve a las tiradas del modo híbrido para no dejar el
	// mensaje vacío.
	if m.mode == ModeVisual && m.raster != nil {
		return make([]string, rows)
	}
	if !m.loaded {
		if len(m.plain) == 0 {
			return []string{plainText("Loading " + filepath.Base(m.path) + "…")}
		}
		lines := make([]string, 0, rows)
		for index := 0; index < rows; index++ {
			position := m.plainOffset + index
			if position < len(m.plain) {
				lines = append(lines, plainText(m.plain[position]))
				continue
			}
			lines = append(lines, "")
		}
		return lines
	}
	// Una imagen que ya tiene sus píxeles no dibuja su etiqueta: los taparía el
	// propio gráfico, o quedaría texto a través de su fondo transparente.
	var selection *renderclient.Box
	if m.sel.active {
		selection = m.sel.viewBox(m.offsetY, m.viewport())
	}
	return drawLayout(m.layout, m.width, rows, m.focusHref(), func(index int) bool { return m.drawnImages()[index] }, selection)
}

func (m *Model) statusLine() string {
	if !m.loaded && m.fallback != "" {
		// Ningún renderizador respondió: la línea de estado no puede decir que sí.
		parts := []string{"plain text (Go)"}
		if m.status != "" {
			parts = append(parts, plainText(m.status))
		}
		if m.mode == ModeVisual {
			parts = append(parts, "visual mode unavailable: the renderer did not answer · showing hybrid")
		}
		return styleDim(strings.Join(parts, " · "))
	}
	parts := []string{plainText(m.renderer)}
	if m.loaded {
		parts = append(parts, fmt.Sprintf("%dx%d css", m.layout.Page.Width, m.layout.Page.Height))
		parts = append(parts, fmt.Sprintf("scroll %.0f/%.0f", m.offsetY, m.maxOffset()))
		parts = append(parts, fmt.Sprintf("%d links", len(m.links)))
		parts = append(parts, fmt.Sprintf("%d images", len(m.layout.ReportableImages())))
		if m.mode == ModeHybrid && m.graphics != GraphicsPlaceholders {
			parts = append(parts, fmt.Sprintf("%d %s", len(m.images), graphicsName(m.graphics)))
			// Qué camino dibujó los píxeles y qué regla de tamaño se aplicó: el
			// respaldo y el dibujo 1:1 se anuncian en la misma línea.
			if m.imageSourcePath != "" {
				parts = append(parts, plainText(m.imageSourcePath))
			}
			if m.imageScaleNote != "" {
				parts = append(parts, plainText(m.imageScaleNote))
			}
		}
	}
	if m.mode == ModeVisual {
		// El modo y el raster se anuncian siempre, con o sin píxeles: un cuerpo
		// vacío sin explicación es justo lo que esta rebanada evita.
		switch {
		case m.raster != nil:
			parts = append(parts, "visual raster")
			parts = append(parts, fmt.Sprintf("%dx%d px", m.raster.width, m.raster.height))
			if m.visualPath != "" {
				parts = append(parts, plainText(m.visualPath))
			}
			if m.visualScale != "" {
				parts = append(parts, plainText(m.visualScale))
			}
		case m.loaded:
			reason := m.visualNote
			if reason == "" {
				reason = "no viewport raster"
			}
			parts = append(parts, "visual mode unavailable: "+plainText(reason)+" · showing hybrid")
		default:
			if m.visualNote != "" {
				parts = append(parts, "visual mode unavailable: "+plainText(m.visualNote))
			}
		}
	}
	if m.graphicsErr != "" {
		parts = append(parts, plainText(m.graphicsErr))
	}
	parts = append(parts, fmt.Sprintf("frame %s", m.layoutMS.Round(time.Millisecond)))
	if m.firstFrame > 0 {
		parts = append(parts, fmt.Sprintf("first frame %s", m.firstFrame.Round(time.Millisecond)))
	}
	line := strings.Join(parts, " · ")
	if m.status != "" {
		line += " · " + plainText(m.status)
	}
	return styleDim(line)
}

func (m *Model) hintLine() string {
	if m.confirm != nil {
		return styleReverse("Open " + plainText(truncate(m.confirm.href, 96)) + " in the system browser? y/n")
	}
	if m.notice != "" {
		return styleDim(truncate(plainText(m.notice), m.width))
	}
	if m.sel.active {
		cols := m.sel.cursor.col - m.sel.anchor.col
		if cols < 0 {
			cols = -cols
		}
		rows := m.sel.cursor.row - m.sel.anchor.row
		if rows < 0 {
			rows = -rows
		}
		return styleDim(fmt.Sprintf("select %d cells · y copy · esc cancel", (cols+1)*(rows+1)))
	}
	hint := ""
	if m.focus >= 0 && m.focus < len(m.links) {
		link := m.links[m.focus]
		if m.mode == ModeVisual {
			hint = fmt.Sprintf("link %d/%d %s · enter open · tab next · click link · q quit",
				m.focus+1, len(m.links), truncate(plainText(link.Href), 64))
		} else {
			hint = fmt.Sprintf("link %d/%d %s · enter open · tab next · q quit",
				m.focus+1, len(m.links), truncate(plainText(link.Href), 64))
		}
	} else if m.mode == ModeVisual {
		hint = "↓/↑ scroll · tab focus link · enter open · click link · q quit"
	} else {
		hint = "↓/↑ scroll · tab focus link · enter open · q quit"
	}
	// El camino que dibuja las imágenes se anuncia delante de las pistas, que
	// se conservan: así la línea dice siempre qué se usó, con o sin gráficos.
	// Solo se trunca cuando la nota alarga la línea; sin ella el texto es
	// idéntico al de siempre, que es lo que deja la salida de render-viewer
	// intacta.
	if m.imageNote != "" {
		hint = truncate(plainText(m.imageNote)+" · "+hint, m.width)
	}
	return styleDim(hint)
}

func styleDim(text string) string     { return "\x1b[2m" + text + "\x1b[0m" }
func styleReverse(text string) string { return "\x1b[7m" + text + "\x1b[0m" }

// frame compone un frame completo para el único escritor: borra la pantalla,
// escribe cada fila en su sitio y después coloca cada gráfico en su celda. El
// borrado inicial es la garantía de limpieza: no queda ningún píxel de un frame
// anterior al desplazar, redimensionar o cambiar de mensaje.
//
// En el modo visual el cuerpo es un único raster colocado en el origen y después
// se escribe la capa de interacción (estado y ayuda) en sus filas. Como el raster
// está acotado al área de contenido con el margen inferior, esas filas quedan
// fuera de sus píxeles.
func (m *Model) frame() string {
	var out strings.Builder
	out.WriteString(clearScreen)
	out.WriteString(cursorHome)
	// En Kitty el borrado de pantalla no retira los gráficos ya colocados: el
	// borrado propio del protocolo (a=d,d=A) va antes de cualquier gráfico
	// nuevo, con lo que un scroll, un redimensionado o un recarga no dejan
	// residuo ni duplicado.
	if m.graphics == GraphicsKitty {
		out.WriteString(kittyDeleteAll)
	}
	lines := strings.Split(m.View(), "\n")
	if m.raster != nil {
		out.WriteString(cursorTo(m.raster.row, m.raster.col))
		out.WriteString(m.raster.seq)
		for row := m.contentRows(); row < len(lines) && row < m.height; row++ {
			out.WriteString(cursorTo(row, 0))
			out.WriteString(lines[row])
		}
		// El cursor queda en la última fila, fuera de cualquier gráfico.
		out.WriteString(cursorTo(m.height-1, 0))
		return out.String()
	}
	for row, line := range lines {
		out.WriteString(cursorTo(row, 0))
		out.WriteString(line)
	}
	for _, graphic := range m.images {
		out.WriteString(cursorTo(graphic.row, graphic.col))
		out.WriteString(graphic.seq)
	}
	// El cursor queda en la última fila, fuera de cualquier gráfico.
	out.WriteString(cursorTo(m.height-1, 0))
	return out.String()
}

// paint escribe el frame entero. Sin escritor (pruebas y -snapshot) no hace
// nada: el llamador pide el frame cuando lo necesita.
func (m *Model) paint() {
	if m.out == nil {
		return
	}
	frame := m.frame()
	if frame == m.lastFrame {
		// Nada visible cambió: no se repite el gráfico, que es la parte caras del
		// frame.
		return
	}
	m.lastFrame = frame
	_, _ = io.WriteString(m.out, frame)
}

// clear deja la pantalla sin gráficos ni texto. Se escribe antes de devolver el
// control a la terminal, además del cierre de la pantalla alternativa que hace
// Bubble Tea.
func (m *Model) clear() {
	if m.out == nil {
		return
	}
	m.lastFrame = ""
	// Al salir, Kitty pide además el borrado propio del protocolo: los gráficos
	// colocados no desaparecen solo con el borrado de pantalla.
	suffix := ""
	if m.graphics == GraphicsKitty {
		suffix = kittyDeleteAll
	}
	_, _ = io.WriteString(m.out, clearScreen+cursorHome+suffix)
}

// Load lanza la carga del documento y produce su primer frame. Es la mitad de
// Init que la aplicación puede encadenar con su propio bucle: el tamaño del
// terminal ya llegó por WindowSizeMsg antes de abrirla.
func (m *Model) Load() tea.Cmd {
	return m.loadCmd()
}

// Owns informa si un mensaje pertenece a este visor: una respuesta asíncrona de
// su carga, su desplazamiento o su prueba de objetivo. El modelo que lo integra
// reenvía estos mensajes aquí en vez de repetir su propio reparto.
func (m *Model) Owns(msg tea.Msg) bool {
	switch msg.(type) {
	case loadedMsg, relayoutMsg, resizeTickMsg, openedMsg, hitTestMsg:
		return true
	}
	return false
}

// Modal informa si el visor está en un estado que consume Escape: la
// confirmación de abrir un enlace o una selección de texto activa. El modelo que
// lo integra usa esta respuesta para decidir si Esc cierra el visor o se la
// deja a su estado interno.
func (m *Model) Modal() bool {
	return m.confirm != nil || m.sel.active
}

// SetMode elige la representación del mensaje después de construir el visor.
func (m *Model) SetMode(mode RepresentationMode) { m.mode = mode }

// SetOut fija el escritor al que el visor escribe sus frames y la secuencia
// OSC 52 de la copia. El modelo que integra el visor lo llama con el stdout
// del programa antes de abrirlo; sin escritor el visor no pinta nada y la
// copia lo dice en la línea de aviso.
func (m *Model) SetOut(out io.Writer) { m.out = out }

// SetImageNote fija el texto sobre el camino de las imágenes que la línea de
// ayuda muestra junto a las pistas. La orden render-viewer no lo fija, así
// que su salida queda intacta.
func (m *Model) SetImageNote(note string) { m.imageNote = note }

// Clear borra el terminal: pantalla, cursor y los gráficos que el protocolo
// de Kitty dejó colocados. El modelo que integra el visor lo llama al cerrarlo,
// antes de que su propia vista vuelva a pintarse.
func (m *Model) Clear() { m.clear() }

// SetImageSource elige de dónde salen los píxeles de las imágenes.
func (m *Model) SetImageSource(source ImageSource) { m.ImageSource = source }

// SetGraphics fija el protocolo de gráficos detectado y el motivo de la
// elección, para la línea de estado.
func (m *Model) SetGraphics(mode GraphicsMode, note string) {
	m.graphics, m.graphicsNote = mode, note
}
