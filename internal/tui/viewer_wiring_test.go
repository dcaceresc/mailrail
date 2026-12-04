package tui

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mailrail/internal/renderclient"
	"mailrail/internal/tui/renderviewer"
)

// recordingWriter separa cada escritura del visor: los frames, la copia y el
// borrado de cierre llegan como escrituras distintas, y las pruebas pueden
// mirar la última sin confundirla con el borrado que encabeza cada frame.
type recordingWriter struct {
	mu     sync.Mutex
	writes []string
}

func (w *recordingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writes = append(w.writes, string(p))
	return len(p), nil
}

func (w *recordingWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Join(w.writes, "")
}

func (w *recordingWriter) last() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.writes) == 0 {
		return ""
	}
	return w.writes[len(w.writes)-1]
}

// recordingProgram registra las peticiones de modo de ratón que el modelo
// hace al programa de Bubble Tea.
type recordingProgram struct {
	sent chan tea.Msg
}

func (p *recordingProgram) Send(msg tea.Msg) { p.sent <- msg }

func (p *recordingProgram) wait(t *testing.T) tea.Msg {
	t.Helper()
	select {
	case msg := <-p.sent:
		return msg
	case <-time.After(2 * time.Second):
		t.Fatal("the model never asked the program to change the mouse mode")
		return nil
	}
}

// wiredEngine es un motor de render falso para las pruebas del visor
// integrado: carga una maquetación fija y deja que el visor ejerza sus
// caminos de dibujo, copia y desplazamiento sin un proceso renderizador.
type wiredEngine struct {
	layout    renderclient.Layout
	page      renderclient.PageSize
	scrolls   int
	hitCalls  int
	closeErr  error
	closeCall bool
}

func (e *wiredEngine) Load(_ context.Context, _ string, viewport renderclient.Viewport, offsetY float64) (renderclient.Document, error) {
	return renderclient.Document{ID: 1, Kind: "html", Summary: e.summary(viewport, offsetY)}, nil
}

func (e *wiredEngine) Layout(_ context.Context, _ uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Layout, error) {
	layout := e.layout
	layout.Viewport = viewport
	layout.Scroll.Applied = offsetY
	layout.Page = e.page
	return layout, nil
}

func (e *wiredEngine) Scroll(_ context.Context, _ uint64, offsetY float64, viewport renderclient.Viewport) (renderclient.Summary, error) {
	e.scrolls++
	return e.summary(viewport, offsetY), nil
}

func (e *wiredEngine) Resize(_ context.Context, _ uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Summary, error) {
	return e.summary(viewport, offsetY), nil
}

// Images falla a propósito: el visor ejercita su respaldo, el render del
// viewport, que es lo que hace un motor sin bytes por imagen.
func (e *wiredEngine) Images(context.Context, uint64) ([]renderclient.Image, error) {
	return nil, errors.New("the fake renderer sends no per-image bytes")
}

func (e *wiredEngine) Render(_ context.Context, _ uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Render, error) {
	png := syntheticPNG(viewport.Width, viewport.Height)
	return renderclient.Render{PNG: png, Width: viewport.Width, Height: viewport.Height, Bytes: len(png)}, nil
}

func (e *wiredEngine) HitTest(_ context.Context, _ uint64, x, y float64) (renderclient.Hit, error) {
	e.hitCalls++
	hit := renderclient.Hit{X: x, Y: y, InViewport: true}
	for _, link := range e.layout.Links {
		if !link.Box.Drawable() {
			continue
		}
		if x >= link.X && x <= link.X+link.Width && y >= link.Y && y <= link.Y+link.Height {
			match := link
			hit.Link = &match
			return hit, nil
		}
	}
	return hit, nil
}

func (e *wiredEngine) Describe() string { return "wired fake renderer" }

func (e *wiredEngine) Close() error {
	e.closeCall = true
	return e.closeErr
}

// summary recorta el scroll pedido igual que el renderizador.
func (e *wiredEngine) summary(viewport renderclient.Viewport, offsetY float64) renderclient.Summary {
	applied := offsetY
	if applied < 0 {
		applied = 0
	}
	if limit := float64(e.page.Height - viewport.Height); applied > limit && limit > 0 {
		applied = limit
	}
	return renderclient.Summary{Viewport: viewport, Scroll: renderclient.Scroll{Requested: offsetY, Applied: applied}, Page: e.page}
}

// syntheticPNG pinta un rectángulo de color: es la carga mínima que el
// codificador SIXEL del visor convierte en gráfico.
func syntheticPNG(width, height int) []byte {
	frame := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			frame.Set(x, y, color.NRGBA{R: 40, G: 120, B: 200, A: 255})
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, frame); err != nil {
		panic(err)
	}
	return buffer.Bytes()
}

// wiredLayout es el documento del motor falso: dos líneas de texto, enlaces y
// imágenes con cajas, la misma forma que usa el visor en sus pruebas.
func wiredLayout() (renderclient.Layout, renderclient.PageSize) {
	page := renderclient.PageSize{Width: 260, Height: 1000}
	layout := renderclient.Layout{
		Engine:   "blitz",
		Fixture:  "message.html",
		Kind:     "html",
		Viewport: renderclient.Viewport{Width: 260, Height: 220},
		Page:     page,
		TextRuns: []renderclient.TextRun{
			{Text: "Hola", Box: renderclient.Box{X: 0, Y: 0, Width: 40, Height: 18}, FontSize: 15, Color: "#14202b"},
			{Text: "mundo", Box: renderclient.Box{X: 0, Y: 44, Width: 40, Height: 18}, FontSize: 15, Color: "#14202b"},
			{Text: "Enlace", Box: renderclient.Box{X: 0, Y: 200, Width: 60, Height: 18}, FontSize: 15, Color: "#1155cc", Href: "https://example.invalid/a"},
		},
		Links: []renderclient.Link{
			{Href: "https://example.invalid/a", Box: renderclient.Box{X: 90, Y: 0, Width: 60, Height: 18}, InViewport: true},
			{Href: "https://example.invalid/b", Box: renderclient.Box{X: 90, Y: 300, Width: 60, Height: 18}},
		},
		Images: []renderclient.Image{
			{Src: "cid:logo", Box: renderclient.Box{X: 120, Y: 0, Width: 130, Height: 50}, Available: true, InViewport: true},
			{Src: "cid:icon", Box: renderclient.Box{X: 170, Y: 60, Width: 40, Height: 10}, Available: true, InViewport: true},
		},
	}
	return layout, page
}

// stubViewerEngine sustituye la construcción de la sesión del renderizador
// por el motor falso, y devuelve la función que la restablece.
func stubViewerEngine(engine renderviewer.Engine) func() {
	previous := newViewerEngine
	newViewerEngine = func(*renderclient.Client) renderviewer.Engine { return engine }
	return func() { newViewerEngine = previous }
}

// rendererStub crea en dir un archivo que la plataforma acepta como ejecutable.
// El motor de estas pruebas es el falso, así que la ruta solo tiene que pasar el
// orden de búsqueda del visor.
func rendererStub(t *testing.T, dir string) string {
	t.Helper()
	name := "mailrail-renderer"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("not a real renderer binary\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// wiredViewerModel prepara la bandeja con un mensaje HTML cargado y el motor
// falso, sin abrir el visor: el binario del renderizador sale del orden de
// búsqueda con un archivo temporal en $MAILRAIL_RENDERER.
func wiredViewerModel(t *testing.T, out io.Writer) (*model, *recordingWriter, *recordingProgram) {
	t.Helper()
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	engine := &wiredEngine{}
	engine.layout, engine.page = wiredLayout()
	t.Cleanup(stubViewerEngine(engine))
	t.Setenv(renderclient.RendererEnv, rendererStub(t, temp))
	var m *model
	if tm, ok := NewWithOutput(context.Background(), nil, out).(*model); ok {
		m = tm
	} else {
		t.Fatal("NewWithOutput did not return the model")
	}
	program := &recordingProgram{sent: make(chan tea.Msg, 8)}
	m.program = program
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.screen = inbox
	m.items = []inboxEntry{{id: "beta", subject: "Subject for beta"}}
	m.cursor = 0
	m.bodyID = "beta"
	m.bodyHTML = "<html><body><p>Hola</p><p>mundo</p></body></html>"
	writer, ok := out.(*recordingWriter)
	if out != nil && !ok {
		t.Fatal("the wired viewer needs a recordingWriter")
	}
	return m, writer, program
}

// openWiredViewer abre el visor a pantalla completa con la tecla o y entrega su
// primer frame. Devuelve el modelo, el escritor con lo que el visor haya escrito
// y el programa falso.
func openWiredViewer(t *testing.T, out io.Writer) (*model, *recordingWriter, *recordingProgram) {
	t.Helper()
	m, writer, program := wiredViewerModel(t, out)
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")}); cmd == nil {
		t.Fatal("o did not open the viewer")
	} else {
		m.Update(cmd())
	}
	return m, writer, program
}

// pressViewerKeys manda teclas al modelo mientras el visor está abierto.
func pressViewerKeys(m *model, values ...string) {
	for _, value := range values {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value)})
	}
}

// TestViewerWiresGraphicsSixelsAndSaysSo: con un terminal que anuncia SIXEL el
// visor integrado dibuja gráficos por el stdout del programa, dice en sus
// pistas cuál de los dos caminos usó y pide el modo de ratón al programa.
func TestViewerWiresGraphicsSixelsAndSaysSo(t *testing.T) {
	t.Setenv("TERM", "foot")
	out := &recordingWriter{}
	m, frames, program := openWiredViewer(t, out)
	painted := frames.String()
	if !strings.Contains(painted, "\x1bP") {
		t.Fatalf("the viewer did not draw any sixel graphic: %q", painted)
	}
	if !strings.Contains(painted, "sixel") {
		t.Fatalf("the status line does not name the graphics protocol: %q", painted)
	}
	if !strings.Contains(painted, "images: sixel (TERM=foot)") {
		t.Fatalf("the hints do not say which image path was used: %q", painted)
	}
	if msg := program.wait(t); msg != tea.EnableMouseCellMotion() {
		t.Fatalf("opening the viewer asked the program for %v, want the mouse mode", msg)
	}
	_ = m
}

// TestViewerShowsMarkersWithoutGraphicsAndSaysSo: sin soporte anunciado las
// imágenes conservan su caja etiquetada y las pistas dicen que se usaron
// marcadores, no SIXEL.
func TestViewerShowsMarkersWithoutGraphicsAndSaysSo(t *testing.T) {
	t.Setenv("TERM", "dumb")
	out := &recordingWriter{}
	m, frames, _ := openWiredViewer(t, out)
	painted := frames.String()
	if !strings.Contains(painted, "images: placeholders") {
		t.Fatalf("the hints do not say the images are markers: %q", painted)
	}
	if strings.Contains(painted, "\x1bP") {
		t.Fatalf("a terminal without graphics got sixel bytes: %q", painted)
	}
	_ = m
}

// TestViewerCopyReachesTheTerminalWriter: la copia del visor integrado escribe
// la secuencia OSC 52 por el stdout del programa y lo dice en sus pistas.
func TestViewerCopyReachesTheTerminalWriter(t *testing.T) {
	out := &recordingWriter{}
	m, frames, _ := openWiredViewer(t, out)
	pressViewerKeys(m, "v", "l", "l", "l", "y")
	copied := frames.String()
	sequence := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("Hola")) + "\x1b\\"
	if !strings.Contains(copied, sequence) {
		t.Fatalf("the copy did not reach the terminal writer: %q", copied)
	}
	if !strings.Contains(copied, "Copied 4 bytes to the clipboard (OSC 52).") {
		t.Fatalf("the copy notice is missing: %q", copied)
	}
}

// TestViewerCopyWithoutWriterExplainsIt: sin escritor del terminal la copia no
// emite nada y la línea de pistas lo dice tal cual. La regla ya vivía en el
// visor reutilizable; aquí se fija a través del modelo integrado.
func TestViewerCopyWithoutWriterExplainsIt(t *testing.T) {
	m, _, _ := openWiredViewer(t, nil)
	pressViewerKeys(m, "v", "l", "l", "l", "y")
	view := m.View()
	if !strings.Contains(view, "Not copied: no clipboard writer is configured.") {
		t.Fatalf("the refusal is not visible without a writer: %q", view)
	}
}

// TestViewerWheelScrollsTheDocument: la rueda del ratón desplaza el documento
// por el mismo camino del teclado, con la geometría del renderizador.
func TestViewerWheelScrollsTheDocument(t *testing.T) {
	out := &recordingWriter{}
	m, frames, _ := openWiredViewer(t, out)
	if !strings.Contains(frames.String(), "scroll 0/") {
		t.Fatalf("the first frame does not show the scroll position: %q", frames.String())
	}
	_, cmd := m.Update(tea.MouseMsg{X: 0, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	if cmd == nil {
		t.Fatal("the wheel did not scroll the viewer")
	}
	m.Update(cmd())
	if !strings.Contains(frames.String(), "scroll 66/") {
		t.Fatalf("the wheel did not scroll the document: %q", frames.String())
	}
}

// TestMouseDoesNothingInTheTUIWithoutTheViewer: fuera del visor la TUI no usa
// el ratón; un evento de rueda no cambia nada de su vista.
func TestMouseDoesNothingInTheTUIWithoutTheViewer(t *testing.T) {
	out := &recordingWriter{}
	m, _, _ := openWiredViewer(t, out)
	closeWiredViewer(t, m)
	before := m.View()
	if before == "" {
		t.Fatal("the workspace view is empty with the viewer closed")
	}
	m.Update(tea.MouseMsg{X: 3, Y: 3, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	m.Update(tea.MouseMsg{X: 3, Y: 3, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	if after := m.View(); after != before {
		t.Fatalf("a mouse event changed the TUI outside the viewer:\n%q", after)
	}
}

// closeWiredViewer cierra el visor con Esc y entrega el resultado del cierre.
func closeWiredViewer(t *testing.T, m *model) {
	t.Helper()
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc}); cmd == nil {
		t.Fatal("Esc did not close the viewer")
	} else {
		m.Update(cmd())
	}
}

// TestViewerOwnsTheScreenWhileItIsOpen: con escritor del terminal, la vista de
// la TUI queda vacía mientras el visor dibuja por su cuenta, y vuelve a la
// bandeja en cuanto se cierra.
func TestViewerOwnsTheScreenWhileItIsOpen(t *testing.T) {
	out := &recordingWriter{}
	m, _, _ := openWiredViewer(t, out)
	if view := m.View(); view != "" {
		t.Fatalf("the TUI repainted while the viewer owned the screen: %q", view)
	}
	closeWiredViewer(t, m)
	if view := m.View(); view == "" {
		t.Fatal("the workspace view stayed empty after the viewer closed")
	}
}

// TestViewerCloseClearsTheScreenAndDropsTheMouse: cerrar el visor borra la
// pantalla (fuera de los frames, que ya llevan su propio borrado) y pide al
// programa apagar el modo de ratón.
func TestViewerCloseClearsTheScreenAndDropsTheMouse(t *testing.T) {
	out := &recordingWriter{}
	m, frames, program := openWiredViewer(t, out)
	// La apertura ya pidió el modo de ratón: esa petición sale del canal antes
	// de mirar el cierre.
	if msg := program.wait(t); msg != tea.EnableMouseCellMotion() {
		t.Fatalf("opening the viewer asked the program for %v, want the mouse on", msg)
	}
	closeWiredViewer(t, m)
	if got := frames.last(); got != "\x1b[2J\x1b[H" {
		t.Fatalf("closing the viewer wrote %q, want the clear sequence", got)
	}
	if msg := program.wait(t); msg != tea.DisableMouse() {
		t.Fatalf("closing the viewer asked the program for %v, want the mouse off", msg)
	}
}

// TestViewerSaysWhichRuleFoundTheRenderer: la pista de imágenes nombra la regla
// del orden documentado que eligió el binario, para que nadie tenga que adivinar
// de dónde salió el renderizador.
func TestViewerSaysWhichRuleFoundTheRenderer(t *testing.T) {
	out := &recordingWriter{}
	_, frames, _ := openWiredViewer(t, out)
	if painted := frames.String(); !strings.Contains(painted, "renderer: "+renderclient.RendererRuleEnv) {
		t.Fatalf("the hints do not name the matched rule: %q", painted)
	}
}

// TestViewerOpensWithASiblingRenderer: con $MAILRAIL_RENDERER vacía el visor usa
// el binario que resuelve el orden documentado, y la pista dice que lo encontró
// la regla del hermano del ejecutable.
func TestViewerOpensWithASiblingRenderer(t *testing.T) {
	out := &recordingWriter{}
	m, frames, _ := wiredViewerModel(t, out)
	t.Setenv(renderclient.RendererEnv, "")
	previous := viewerRenderer
	viewerRenderer = func() (renderclient.RendererBinary, bool) {
		return renderclient.RendererBinary{Path: "sibling-renderer", Rule: renderclient.RendererRuleSibling}, true
	}
	t.Cleanup(func() { viewerRenderer = previous })
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")}); cmd == nil {
		t.Fatal("o did not open the viewer with the sibling renderer")
	} else {
		m.Update(cmd())
	}
	if view := m.View(); view != "" {
		t.Fatalf("the TUI repainted while the viewer owned the screen: %q", view)
	}
	if painted := frames.String(); !strings.Contains(painted, "renderer: "+renderclient.RendererRuleSibling) {
		t.Fatalf("the hints do not name the sibling rule: %q", painted)
	}
}
