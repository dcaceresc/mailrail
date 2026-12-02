package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mailrail/internal/renderclient"
)

// fakeEngine responde a las solicitudes del visor con una maquetación que controla,
// para probar el dibujo y las reglas de interacción sin un proceso renderizador.
type fakeEngine struct {
	document renderclient.Document
	layout   renderclient.Layout
	page     renderclient.PageSize
	loadErr  error

	loads, layouts, scrolls, resizes int
	renders                          int
	imageCalls                       int
	// renderViewports y renderOffsets registran cada render pedido: son lo que
	// prueba que el raster nunca supera el viewport visible ni usa un offset
	// viejo.
	renderViewports []renderclient.Viewport
	renderOffsets   []float64
	// hitCalls cuenta las llamadas a hit_test que provoca la capa de interacción.
	hitCalls  int
	hitPoints []renderclient.Box
	hitErr    error
	offsets   []float64
	viewports []renderclient.Viewport
	closed    bool
	renderErr error
	// imageBytes son los bytes por imagen que devuelve get_images. Sin ellos, el
	// motor falso se comporta como uno que no puede enviarlos y el visor usa el
	// respaldo del viewport.
	imageBytes []renderclient.Image
	imagesErr  error
}

func (f *fakeEngine) Load(_ context.Context, _ string, viewport renderclient.Viewport, offsetY float64) (renderclient.Document, error) {
	f.loads++
	f.viewports = append(f.viewports, viewport)
	if f.loadErr != nil {
		return renderclient.Document{}, f.loadErr
	}
	f.document = renderclient.Document{ID: 1, Kind: "html", Summary: f.summary(viewport, offsetY)}
	return f.document, nil
}

func (f *fakeEngine) Layout(_ context.Context, _ uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Layout, error) {
	f.layouts++
	f.viewports = append(f.viewports, viewport)
	f.offsets = append(f.offsets, offsetY)
	layout := f.layout
	layout.Viewport = viewport
	layout.Scroll.Applied = offsetY
	layout.Page = f.page
	f.layout = layout
	return layout, nil
}

func (f *fakeEngine) Scroll(_ context.Context, _ uint64, offsetY float64, viewport renderclient.Viewport) (renderclient.Summary, error) {
	f.scrolls++
	f.offsets = append(f.offsets, offsetY)
	return f.summary(viewport, offsetY), nil
}

func (f *fakeEngine) Resize(_ context.Context, _ uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Summary, error) {
	f.resizes++
	f.viewports = append(f.viewports, viewport)
	return f.summary(viewport, offsetY), nil
}

// Images devuelve los bytes por imagen que el motor falso tenga configurados. Un
// motor sin ellos falla, que es lo que hace que el visor ejerza el respaldo.
func (f *fakeEngine) Images(_ context.Context, _ uint64) ([]renderclient.Image, error) {
	f.imageCalls++
	if f.imagesErr != nil {
		return nil, f.imagesErr
	}
	if len(f.imageBytes) == 0 {
		return nil, errors.New("the fake renderer sends no per-image bytes")
	}
	return f.imageBytes, nil
}

// Render devuelve un PNG sintético del tamaño del viewport, como el frame
// binario del renderizador real.
func (f *fakeEngine) Render(_ context.Context, _ uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Render, error) {
	f.renders++
	f.renderViewports = append(f.renderViewports, viewport)
	f.renderOffsets = append(f.renderOffsets, offsetY)
	if f.renderErr != nil {
		return renderclient.Render{}, f.renderErr
	}
	png := syntheticPNG(viewport.Width, viewport.Height)
	return renderclient.Render{PNG: png, Width: viewport.Width, Height: viewport.Height, Bytes: len(png)}, nil
}

// HitTest responde con la caja del enlace que contiene el punto, como el motor
// real; sin coincidencia el punto queda dentro del viewport pero sin objetivo.
func (f *fakeEngine) HitTest(_ context.Context, _ uint64, x, y float64) (renderclient.Hit, error) {
	f.hitCalls++
	f.hitPoints = append(f.hitPoints, renderclient.Box{X: x, Y: y})
	if f.hitErr != nil {
		return renderclient.Hit{}, f.hitErr
	}
	viewport := f.layout.Viewport
	inside := x >= 0 && y >= 0 && x <= float64(viewport.Width) && y <= float64(viewport.Height)
	hit := renderclient.Hit{X: x, Y: y, InViewport: inside}
	if !inside {
		return hit, nil
	}
	for _, link := range f.layout.Links {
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

func (f *fakeEngine) Describe() string { return "fake renderer" }
func (f *fakeEngine) Close() error     { f.closed = true; return nil }

// syntheticPNG pinta cuadrantes de color para que el codificador SIXEL tenga
// más de un registro en cada banda.
func syntheticPNG(width, height int) []byte {
	frame := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			pixel := color.NRGBA{R: 40, G: 120, B: 200, A: 255}
			if x < width/2 && y < height/2 {
				pixel = color.NRGBA{R: 220, G: 60, B: 40, A: 255}
			} else if x >= width/2 && y >= height/2 {
				pixel = color.NRGBA{R: 250, G: 250, B: 250, A: 255}
			}
			frame.Set(x, y, pixel)
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, frame); err != nil {
		panic(err)
	}
	return buffer.Bytes()
}

// summary recorta el scroll pedido igual que el renderizador.
func (f *fakeEngine) summary(viewport renderclient.Viewport, offsetY float64) renderclient.Summary {
	applied := offsetY
	if applied < 0 {
		applied = 0
	}
	if limit := float64(f.page.Height - viewport.Height); applied > limit && limit > 0 {
		applied = limit
	}
	return renderclient.Summary{Viewport: viewport, Scroll: renderclient.Scroll{Requested: offsetY, Applied: applied}, Page: f.page}
}

func newTestModel(t *testing.T, engine *fakeEngine, path string) *model {
	t.Helper()
	viewer := newModel(engine, path, func(string) error { return nil })
	viewer.width, viewer.height = 40, 12
	return viewer
}

// loadFrame entrega el primer frame al modelo, como haría Bubble Tea.
func loadFrame(t *testing.T, viewer *model) {
	t.Helper()
	if msg := viewer.loadCmd()(); msg != nil {
		viewer.Update(msg)
	}
}

func press(t *testing.T, viewer *model, key string) []tea.Msg {
	t.Helper()
	_, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	return runCmd(t, cmd)
}

func pressKey(t *testing.T, viewer *model, key tea.KeyType) []tea.Msg {
	t.Helper()
	_, cmd := viewer.Update(tea.KeyMsg{Type: key})
	return runCmd(t, cmd)
}

func runCmd(t *testing.T, cmd tea.Cmd) []tea.Msg {
	t.Helper()
	if cmd == nil {
		return nil
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	var messages []tea.Msg
	for _, item := range batch {
		if item == nil {
			continue
		}
		messages = append(messages, item())
	}
	return messages
}

// fixtureLayout es un documento: dos líneas de texto, un enlace y una imagen.
func fixtureLayout() (renderclient.Layout, renderclient.PageSize) {
	page := renderclient.PageSize{Width: 260, Height: 1000}
	layout := renderclient.Layout{
		Engine:   "blitz",
		Fixture:  "fixtures/fake.html",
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
			{Href: "https://example.invalid/c", Box: renderclient.Box{X: 0, Y: 0, Width: 30, Height: 0}, InViewport: true},
		},
		Images: []renderclient.Image{
			{Src: "cid:logo", Box: renderclient.Box{X: 120, Y: 0, Width: 130, Height: 50}, Available: true, InViewport: true},
			{Src: "cid:icon", Box: renderclient.Box{X: 170, Y: 60, Width: 40, Height: 10}, Available: true, InViewport: true},
			{Src: "https://cdn.example/hero.png", Box: renderclient.Box{X: 0, Y: 90, Width: 200, Height: 0}, BlockedReason: "remote-blocked", InViewport: true},
		},
	}
	return layout, page
}

func TestViewDrawsAHeadingBoldAndBodyTextWithoutTheAttribute(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	// 24 px y peso 700 para la cabecera; 15 px y peso 400 para el cuerpo. El
	// negro casi puro cae al color por defecto, así que el único atributo de la
	// fila es el que se está probando.
	layout.TextRuns[0] = renderclient.TextRun{
		Text: "Cabecera", Box: renderclient.Box{X: 0, Y: 0, Width: 60, Height: 24}, FontSize: 24,
		FontWeight: availableWeight(700), Italic: availableItalic(false), Color: "#14202b",
	}
	layout.TextRuns[1] = renderclient.TextRun{
		Text: "cuerpo", Box: renderclient.Box{X: 0, Y: 44, Width: 60, Height: 18}, FontSize: 15,
		FontWeight: availableWeight(400), Italic: availableItalic(false), Color: "#14202b",
	}
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	loadFrame(t, viewer)
	if !viewer.loaded {
		t.Fatalf("the fixture did not load: %q", viewer.status)
	}
	lines := strings.Split(viewer.View(), "\n")
	if !strings.Contains(lines[0], "Cabecera") {
		t.Fatalf("first row = %q, want the heading", lines[0])
	}
	if !strings.Contains(lines[0], "\x1b[1m") {
		t.Fatalf("first row = %q, want the bold attribute on the heading", lines[0])
	}
	if !strings.Contains(lines[2], "cuerpo") {
		t.Fatalf("third row = %q, want the body run", lines[2])
	}
	if strings.Contains(lines[2], "\x1b[1m") {
		t.Fatalf("third row = %q, want body text without the bold attribute", lines[2])
	}
}

func TestViewDrawsItalicAndBoldOnlyWhenTheEngineReportsThem(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	layout.TextRuns[0] = renderclient.TextRun{
		Text: "cursiva", Box: renderclient.Box{X: 0, Y: 0, Width: 60, Height: 18}, FontSize: 15,
		FontWeight: availableWeight(400), Italic: availableItalic(true), Color: "#14202b",
	}
	// Una tirada a la que el motor no le informó del estilo no se vuelve
	// negrita ni cursiva por defecto.
	layout.TextRuns[1] = renderclient.TextRun{
		Text: "sin estilo", Box: renderclient.Box{X: 0, Y: 44, Width: 60, Height: 18}, FontSize: 15,
		Color: "#14202b",
	}
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	loadFrame(t, viewer)
	lines := strings.Split(viewer.View(), "\n")
	if !strings.Contains(lines[0], "\x1b[3m") {
		t.Fatalf("first row = %q, want the italic attribute", lines[0])
	}
	if strings.Contains(lines[0], "\x1b[1m") {
		t.Fatalf("first row = %q, want no bold attribute on weight 400", lines[0])
	}
	if strings.Contains(lines[2], "\x1b[3m") || strings.Contains(lines[2], "\x1b[1m") {
		t.Fatalf("third row = %q, want no style the engine did not report", lines[2])
	}
}

func TestViewCombinesBoldWithTheColourItAlreadyDrew(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	layout.TextRuns[0] = renderclient.TextRun{
		Text: "Hola", Box: renderclient.Box{X: 0, Y: 0, Width: 40, Height: 18}, FontSize: 15,
		FontWeight: availableWeight(700), Italic: availableItalic(false), Color: "#5a6b7c",
	}
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	loadFrame(t, viewer)
	row := strings.Split(viewer.View(), "\n")[0]
	if !strings.Contains(row, "\x1b[38;2;90;107;124m\x1b[1m") {
		t.Fatalf("first row = %q, want the colour and then the bold attribute", row)
	}
}

func availableWeight(value float64) renderclient.ReportedNumber {
	return renderclient.ReportedNumber{Available: true, Value: &value}
}

func availableItalic(value bool) renderclient.ReportedFlag {
	return renderclient.ReportedFlag{Available: true, Value: &value}
}

func TestViewDrawsTextRunsAtTheirCellsWithTheirColour(t *testing.T) {
	engine := &fakeEngine{}
	engine.layout, engine.page = fixtureLayout()
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	loadFrame(t, viewer)
	if !viewer.loaded {
		t.Fatalf("the fixture did not load: %q", viewer.status)
	}
	lines := strings.Split(viewer.View(), "\n")
	if !strings.Contains(lines[0], "Hola") {
		t.Fatalf("first row = %q, want the first run", lines[0])
	}
	// 44 px con una caja de línea de 18 px centra en la fila 2, a 22 px por fila.
	if !strings.Contains(lines[2], "mundo") {
		t.Fatalf("third row = %q, want the second run", lines[2])
	}
	// Un correo lleva texto casi negro porque está pensado para fondo blanco.
	// En un terminal oscuro ese color desaparecería, así que cae al color por
	// defecto; solo los tonos intermedios se conservan.
	if strings.Contains(lines[0], "\x1b[38;2;20;32;43m") {
		t.Fatalf("first row = %q, want the near-black colour dropped", lines[0])
	}
	if got := strings.Count(lines[0], "Hola"); got != 1 {
		t.Fatalf("the run was drawn %d times: %q", got, lines[0])
	}
}

func TestViewNeverEmitsControlCharactersFromGeometry(t *testing.T) {
	engine := &fakeEngine{}
	engine.layout, engine.page = fixtureLayout()
	engine.layout.TextRuns[0].Text = "\x1b[31mrojo"
	engine.layout.TextRuns[0].Width = 100
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	loadFrame(t, viewer)
	view := viewer.View()
	if strings.Contains(view, "\x1b[31m") {
		t.Fatalf("a control sequence from the message reached the terminal: %q", view)
	}
	if !strings.Contains(view, "rojo") {
		t.Fatalf("the sanitised run disappeared: %q", view)
	}
}

func TestViewReportsRealImageBoxesAndSkipsEmptyOnes(t *testing.T) {
	engine := &fakeEngine{}
	engine.layout, engine.page = fixtureLayout()
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	loadFrame(t, viewer)
	view := viewer.View()
	if !strings.Contains(view, "▣ 130x50 cid:logo") {
		t.Fatalf("a wide image box is not reported with its source: %q", view)
	}
	if !strings.Contains(view, "▣ 40x10") {
		t.Fatalf("a narrow image box is not reported: %q", view)
	}
	if strings.Contains(view, "cid:icon") {
		t.Fatalf("a narrow box wrote its detail outside its cells: %q", view)
	}
	if strings.Contains(view, "blocked:") {
		t.Fatalf("a zero-height box was drawn: %q", view)
	}
	if !strings.Contains(view, "2 images") {
		t.Fatalf("the status line does not report the image count: %q", view)
	}
}

func TestViewerFallsBackToPlainTextWithoutTheRenderer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mensaje.html")
	if err := os.WriteFile(path, []byte(`<p>Hola desde el texto plano</p>`), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	engine := &fakeEngine{loadErr: fmt.Errorf("%w: the binary is missing", renderclient.ErrUnavailable)}
	viewer := newTestModel(t, engine, path)
	loadFrame(t, viewer)
	view := viewer.View()
	if !strings.Contains(view, "Hola desde el texto plano") {
		t.Fatalf("the fallback did not show the message: %q", view)
	}
	if !strings.Contains(view, "plain text (Go)") || !strings.Contains(view, "unavailable") {
		t.Fatalf("the viewer does not say the renderer is missing: %q", view)
	}
	// Desplazar el respaldo no debe romper ni llamar al motor.
	pressKey(t, viewer, tea.KeyDown)
	if engine.scrolls != 0 {
		t.Fatalf("the fallback scrolled through the renderer")
	}
}

func TestTabFocusesLinksAndRevealsTheOffscreenOne(t *testing.T) {
	engine := &fakeEngine{}
	engine.layout, engine.page = fixtureLayout()
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	loadFrame(t, viewer)
	if got := len(viewer.links); got != 2 {
		t.Fatalf("focusable links = %d, want the two with an area", got)
	}
	pressKey(t, viewer, tea.KeyTab)
	if viewer.focus != 0 {
		t.Fatalf("first tab focused %d", viewer.focus)
	}
	messages := pressKey(t, viewer, tea.KeyTab)
	if viewer.focus != 1 {
		t.Fatalf("second tab focused %d", viewer.focus)
	}
	for _, msg := range messages {
		viewer.Update(msg)
	}
	if viewer.offsetY <= 0 {
		t.Fatalf("focusing an offscreen link did not scroll: offset %.1f", viewer.offsetY)
	}
	if engine.scrolls == 0 {
		t.Fatal("the viewer scrolled without asking the renderer to clamp the offset")
	}
	// La tirada que apunta al primer enlace es la que dibuja la maquetación.
	viewer.focus = 0
	body := viewer.bodyLines(viewer.contentRows())
	if !strings.Contains(strings.Join(body, "\n"), "\x1b[7m") {
		t.Fatal("the focused run is not highlighted")
	}
	if !strings.Contains(strings.Join(body, "\n"), "Enlace") {
		t.Fatalf("the link text is not drawn: %q", strings.Join(body, "\n"))
	}
}

func TestEnterAsksBeforeOpeningALink(t *testing.T) {
	engine := &fakeEngine{}
	engine.layout, engine.page = fixtureLayout()
	opened := []string{}
	viewer := newModel(engine, "fixtures/fake.html", func(target string) error {
		opened = append(opened, target)
		return nil
	})
	viewer.width, viewer.height = 40, 12
	loadFrame(t, viewer)
	pressKey(t, viewer, tea.KeyTab)

	pressKey(t, viewer, tea.KeyEnter)
	if viewer.confirm == nil {
		t.Fatal("enter did not ask for confirmation")
	}
	if len(opened) != 0 {
		t.Fatalf("enter opened %v without confirmation", opened)
	}
	if !strings.Contains(viewer.View(), "y/n") {
		t.Fatalf("the confirmation prompt is not shown: %q", viewer.View())
	}
	press(t, viewer, "n")
	if viewer.confirm != nil || len(opened) != 0 {
		t.Fatalf("declining opened %v", opened)
	}

	pressKey(t, viewer, tea.KeyEnter)
	for _, msg := range press(t, viewer, "y") {
		viewer.Update(msg)
	}
	if len(opened) != 1 || opened[0] != "https://example.invalid/a" {
		t.Fatalf("opened = %v", opened)
	}
	if !strings.Contains(viewer.View(), "Opened") {
		t.Fatalf("the viewer did not report the open: %q", viewer.View())
	}
}

func TestUnopenableSchemeIsRefusedBeforeTheOpenerRuns(t *testing.T) {
	engine := &fakeEngine{}
	engine.layout, engine.page = fixtureLayout()
	engine.layout.Links[0].Href = "javascript:alert(1)"
	engine.layout.Links[1].Href = "javascript:alert(2)"
	ran := false
	viewer := newModel(engine, "fixtures/fake.html", func(string) error { ran = true; return nil })
	viewer.width, viewer.height = 40, 12
	loadFrame(t, viewer)
	pressKey(t, viewer, tea.KeyTab)
	pressKey(t, viewer, tea.KeyEnter)
	if viewer.confirm != nil || ran {
		t.Fatal("a javascript: link reached the confirmation or the opener")
	}
	if !strings.Contains(viewer.View(), "Not opened") {
		t.Fatalf("the refusal is not reported: %q", viewer.View())
	}
}

func TestResizeIsDebouncedToTheLastTerminalSize(t *testing.T) {
	engine := &fakeEngine{}
	engine.layout, engine.page = fixtureLayout()
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	loadFrame(t, viewer)
	loads, layoutsBefore := engine.loads, engine.layouts

	viewer.Update(tea.WindowSizeMsg{Width: 50, Height: 14})
	stale := viewer.resizeSeq
	viewer.Update(tea.WindowSizeMsg{Width: 70, Height: 18})
	if stale == viewer.resizeSeq {
		t.Fatal("a second resize did not start a new debounce window")
	}
	// La primera ventana se cierra con el terminal ya quieto: no debe hacer nada.
	if messages := runCmd(t, firstCmd(viewer.Update(resizeTickMsg{seq: stale}))); len(messages) != 0 && engine.resizes != 0 {
		t.Fatalf("a stale tick relaid out %d times", engine.resizes)
	}
	if engine.resizes != 0 {
		t.Fatalf("a stale tick sized for %d columns", engine.resizes)
	}
	_, cmd := viewer.Update(resizeTickMsg{seq: viewer.resizeSeq})
	for _, msg := range runCmd(t, cmd) {
		viewer.Update(msg)
	}
	if engine.resizes != 1 {
		t.Fatalf("resizes = %d, want one after the burst", engine.resizes)
	}
	want := renderclient.Viewport{
		Width:  int(math.Round(70 * cellWidthPX)),
		Height: int(math.Round(16 * cellHeightPX)),
	}
	if viewer.layout.Viewport != want {
		t.Fatalf("resize used %+v, want %+v", viewer.layout.Viewport, want)
	}
	if engine.loads != loads {
		t.Fatalf("a resize reloaded the document")
	}
	if engine.layouts <= layoutsBefore {
		t.Fatalf("a resize did not fetch the new geometry")
	}
}

// firstCmd devuelve el comando de un resultado de Update, para que la prueba decida
// si ejecutarlo.
func firstCmd(_ tea.Model, cmd tea.Cmd) tea.Cmd { return cmd }

func TestScrollClampsToTheDocumentAndStopsAtTheEnd(t *testing.T) {
	engine := &fakeEngine{}
	engine.layout, engine.page = fixtureLayout()
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	loadFrame(t, viewer)
	want := float64(engine.page.Height - viewer.viewport().Height)
	for _, msg := range pressKey(t, viewer, tea.KeyEnd) {
		viewer.Update(msg)
	}
	if viewer.offsetY != want {
		t.Fatalf("end scrolled to %.1f, want %.1f", viewer.offsetY, want)
	}
	for _, msg := range pressKey(t, viewer, tea.KeyDown) {
		viewer.Update(msg)
	}
	if viewer.offsetY != want {
		t.Fatalf("scrolling past the end moved to %.1f", viewer.offsetY)
	}
	for _, msg := range pressKey(t, viewer, tea.KeyUp) {
		viewer.Update(msg)
	}
	if viewer.offsetY >= want {
		t.Fatalf("up from the end left the offset at %.1f", viewer.offsetY)
	}
}

func TestFirstFrameLatencyIsRecordedOnceAndNotOverwritten(t *testing.T) {
	engine := &fakeEngine{}
	engine.layout, engine.page = fixtureLayout()
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	clock := &fakeClock{base: time.Unix(0, 0), step: 20 * time.Millisecond}
	viewer.now = clock.now
	loadFrame(t, viewer)
	if viewer.firstFrame != 20*time.Millisecond {
		t.Fatalf("first frame = %s, want 20ms", viewer.firstFrame)
	}
	clock.step = 90 * time.Millisecond
	for _, msg := range pressKey(t, viewer, tea.KeyDown) {
		viewer.Update(msg)
	}
	if viewer.firstFrame != 20*time.Millisecond {
		t.Fatalf("a later layout overwrote the first frame latency: %s", viewer.firstFrame)
	}
	if viewer.layoutMS != 90*time.Millisecond {
		t.Fatalf("last layout latency = %s, want 90ms", viewer.layoutMS)
	}
}

type fakeClock struct {
	base  time.Time
	step  time.Duration
	calls int
}

func (c *fakeClock) now() time.Time {
	at := c.base.Add(time.Duration(c.calls) * c.step)
	c.calls++
	return at
}

func TestDrawLayoutClipsInsteadOfOverflowingTheTerminal(t *testing.T) {
	layout, _ := fixtureLayout()
	layout.TextRuns = []renderclient.TextRun{
		{Text: strings.Repeat("a", 200), Box: renderclient.Box{X: 0, Y: 0, Width: 2000, Height: 18}, FontSize: 15},
		{Text: "fuera", Box: renderclient.Box{X: 0, Y: 44, Width: 40, Height: 18}, FontSize: 15},
	}
	lines := drawLayout(layout, 20, 4, "", nil, nil)
	if width := len(strings.ReplaceAll(lines[0], "\x1b", "")); width > 20 {
		t.Fatalf("row is %d cells wide, want at most 20: %q", width, lines[0])
	}
	if !strings.Contains(lines[0], "aaaaaaaaaa") {
		t.Fatalf("the run was not drawn: %q", lines[0])
	}
	if lines[2] != "fuera" {
		t.Fatalf("second row = %q", lines[2])
	}
}

func TestDrawLayoutMarksTextCutByItsOwnBox(t *testing.T) {
	layout, _ := fixtureLayout()
	layout.TextRuns = []renderclient.TextRun{
		{Text: "una tirada mucho mas larga que su caja", Box: renderclient.Box{X: 0, Y: 0, Width: 65, Height: 18}, FontSize: 15},
	}
	line := drawLayout(layout, 40, 1, "", nil, nil)[0]
	if !strings.Contains(line, "…") {
		t.Fatalf("a run cut by its own box is not marked: %q", line)
	}
	if width := len([]rune(strings.ReplaceAll(line, "\x1b", ""))); width > 40 {
		t.Fatalf("row overflowed the terminal: %q", line)
	}
}

func TestDrawLayoutDropsGeometryOutsideTheViewport(t *testing.T) {
	layout, _ := fixtureLayout()
	lines := drawLayout(layout, 40, 1, "", nil, nil)
	if strings.Contains(strings.Join(lines, "\n"), "Enlace") {
		t.Fatalf("a run below the last row was drawn: %q", lines)
	}
	if strings.Contains(strings.Join(lines, "\n"), "Hola") == false {
		t.Fatalf("the visible run disappeared: %q", lines)
	}
}

func TestStatusForErrorUnderlinesTheFallbackReason(t *testing.T) {
	if got := statusForError(fmt.Errorf("%w: no binary", renderclient.ErrUnavailable)); !strings.Contains(got, "unavailable") {
		t.Fatalf("status = %q", got)
	}
	if got := statusForError(errors.New("other")); got != "other" {
		t.Fatalf("status = %q", got)
	}
}

func TestViewKeepsAColourThatStaysReadable(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	layout.TextRuns[0].Color = "#5a6b7c"
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	loadFrame(t, viewer)
	if !viewer.loaded {
		t.Fatalf("the fixture did not load: %q", viewer.status)
	}
	lines := strings.Split(viewer.View(), "\n")
	if !strings.Contains(lines[0], "\x1b[38;2;90;107;124m") {
		t.Fatalf("first row = %q, want the mid-tone colour kept", lines[0])
	}
}

// sixelModel devuelve un modelo con una imagen disponible y otra bloqueada, ya
// cargado, para las pruebas de gráficos.
func sixelModel(t *testing.T, engine *fakeEngine) *model {
	t.Helper()
	layout, page := fixtureLayout()
	// La tercera caja del fixture no tiene área: se sustituye por una bloqueada
	// que sí reserva espacio, que es la que debe conservar su marcador.
	layout.Images[2] = renderclient.Image{
		Src:           "https://cdn.example/hero.png",
		Box:           renderclient.Box{X: 0, Y: 90, Width: 200, Height: 40},
		BlockedReason: "remote-blocked", InViewport: true,
	}
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.graphics = graphicsSixel
	loadFrame(t, viewer)
	return viewer
}

// TestSixelModeDrawsTheAvailableImageAndKeepsTheBlockedMarker comprueba las dos
// mitades de la política: los píxeles llegan a su celda y la imagen bloqueada
// sigue con su marcador declarado, sin red.
func TestSixelModeDrawsTheAvailableImageAndKeepsTheBlockedMarker(t *testing.T) {
	engine := &fakeEngine{}
	viewer := sixelModel(t, engine)
	if !viewer.loaded {
		t.Fatalf("the fixture did not load: %q", viewer.status)
	}
	if engine.renders != 1 {
		t.Fatalf("renders = %d, want one raster for the two available images", engine.renders)
	}
	if got := len(viewer.images); got != 2 {
		t.Fatalf("graphics = %d, want the two available images", got)
	}
	view := viewer.View()
	if strings.Contains(view, "▣ 130x50") {
		t.Fatalf("a drawn image still drew its placeholder: %q", view)
	}
	if !strings.Contains(view, "▣ 200x40 blocked: remote-blocked") {
		t.Fatalf("the blocked image lost its marker: %q", view)
	}
	frame := viewer.frame()
	if !strings.HasPrefix(frame, clearScreen) {
		t.Fatalf("frame does not start by clearing the screen: %q", frame[:min(len(frame), 24)])
	}
	if got := strings.Count(frame, sixelIntroducer); got != 2 {
		t.Fatalf("frame carries %d sixel sequences, want 2", got)
	}
	// La primera imagen empieza en x=120, y=0: fila 1, columna 23.
	if !strings.Contains(frame, "\x1b[1;23H") {
		t.Fatalf("frame does not place the first image in its cell: %q", frame)
	}
}

// TestPlaceholderModeNeverAsksForARaster evita un render por frame cuando la
// terminal no consume gráficos.
func TestPlaceholderModeNeverAsksForARaster(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	loadFrame(t, viewer)
	if engine.renders != 0 {
		t.Fatalf("renders = %d without sixel support", engine.renders)
	}
	if got := len(viewer.images); got != 0 {
		t.Fatalf("graphics = %d with placeholders only", got)
	}
	if strings.Contains(viewer.frame(), sixelIntroducer) {
		t.Fatal("a graphics sequence was emitted without support")
	}
}

// TestGraphicsAreDroppedWhenTheRasterFails mantiene el mensaje visible: un frame
// que no se puede decodificar no borra los marcadores.
func TestGraphicsAreDroppedWhenTheRasterFails(t *testing.T) {
	engine := &fakeEngine{renderErr: errors.New("render failed")}
	layout, page := fixtureLayout()
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.graphics = graphicsSixel
	loadFrame(t, viewer)
	if got := len(viewer.images); got != 0 {
		t.Fatalf("graphics = %d after a failed raster", got)
	}
	if !strings.Contains(viewer.View(), "▣ 130x50 cid:logo") {
		t.Fatalf("the marker disappeared with the raster: %q", viewer.View())
	}
	if !strings.Contains(viewer.statusLine(), "render failed") {
		t.Fatalf("the status line does not say why the graphics are missing: %q", viewer.statusLine())
	}
}

// TestLayoutChangeDropsStaleGraphicsUntilTheNewRasterArrives es la garantía de
// limpieza dentro del modelo: una maquetación nueva no puede repintar los píxeles
// de la anterior.
func TestLayoutChangeDropsStaleGraphicsUntilTheNewRasterArrives(t *testing.T) {
	engine := &fakeEngine{}
	viewer := sixelModel(t, engine)
	if len(viewer.images) == 0 {
		t.Fatal("the loaded layout carries no graphics")
	}
	shifted := viewer.layout
	shifted.Images = append([]renderclient.Image(nil), viewer.layout.Images...)
	shifted.Images[0].Y = -40
	viewer.Update(relayoutMsg{layout: shifted})
	if got := len(viewer.images); got != 0 {
		t.Fatalf("graphics = %d before the new raster arrived", got)
	}
	if strings.Contains(viewer.frame(), sixelIntroducer) {
		t.Fatal("the frame repainted pixels from the previous layout")
	}
	graphics := prepareGraphics(context.Background(), engine, shifted, viewer.viewport(), viewer.width, viewer.contentRows(), graphicsSixel, imageSourceAuto, viewer.metrics)
	if graphics.note != "" && len(graphics.images) == 0 {
		t.Fatalf("prepareGraphics refused the shift: %q", graphics.note)
	}
	viewer.Update(relayoutMsg{layout: shifted, graphics: graphics})
	if len(viewer.images) != 2 {
		t.Fatalf("graphics = %d after the new raster", len(viewer.images))
	}
	// La caja desplazada por encima del viewport empieza en la fila 1.
	if !strings.Contains(viewer.frame(), "\x1b[1;23H") {
		t.Fatalf("the shifted image is not clipped to the first row: %q", viewer.frame())
	}
}

// TestQuitClearsTheImageArea antes de devolver el control a la terminal.
func TestQuitClearsTheImageArea(t *testing.T) {
	engine := &fakeEngine{}
	viewer := sixelModel(t, engine)
	var out bytes.Buffer
	viewer.out = &out
	out.Reset()
	_, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	messages := runCmd(t, cmd)
	if len(messages) != 1 || messages[0] != (tea.QuitMsg{}) {
		t.Fatalf("q returned %v, want tea.Quit", messages)
	}
	written := out.String()
	if !strings.HasPrefix(written, clearScreen) {
		t.Fatalf("quit wrote %q, want the screen cleared first", written)
	}
	if strings.Contains(written, sixelIntroducer) {
		t.Fatalf("quit repainted a graphic: %q", written)
	}
}

// TestEveryPaintStartsWithAClearWritesOneWholeFrame comprueba el escritor único:
// cada frame es un borrado más el texto y los gráficos, en ese orden.
func TestEveryPaintStartsWithAClearWritesOneWholeFrame(t *testing.T) {
	engine := &fakeEngine{}
	viewer := sixelModel(t, engine)
	var out bytes.Buffer
	viewer.out = &out
	viewer.paint()
	written := out.String()
	if !strings.HasPrefix(written, clearScreen) {
		t.Fatalf("frame starts with %q, want the clear sequence", written[:min(len(written), 24)])
	}
	clear := strings.Index(written, clearScreen)
	sixel := strings.Index(written, sixelIntroducer)
	text := strings.Index(written, "Hola")
	if clear < 0 || sixel < 0 || text < 0 || !(clear < text && text < sixel) {
		t.Fatalf("frame order is clear=%d text=%d sixel=%d", clear, text, sixel)
	}
}

// TestResizeDropsGraphicsUntilTheDebouncedLayoutArrives: cambiar el tamaño
// invalida las celdas, así que el modelo no puede repintar los píxeles viejos
// mientras espera la nueva maquetación.
func TestResizeDropsGraphicsUntilTheDebouncedLayoutArrives(t *testing.T) {
	engine := &fakeEngine{}
	viewer := sixelModel(t, engine)
	var out bytes.Buffer
	viewer.out = &out
	out.Reset()
	viewer.Update(tea.WindowSizeMsg{Width: 50, Height: 14})
	if got := len(viewer.images); got != 0 {
		t.Fatalf("graphics = %d across a resize, want none until the new raster", got)
	}
	if strings.Contains(out.String(), sixelIntroducer) {
		t.Fatalf("the resize frame repainted a graphic: %q", out.String())
	}
	if !strings.HasPrefix(out.String(), clearScreen) {
		t.Fatalf("the resize frame did not clear the screen: %q", out.String())
	}
	// La ventana de espera cierra y el nuevo frame trae los gráficos otra vez.
	_, cmd := viewer.Update(resizeTickMsg{seq: viewer.resizeSeq})
	for _, msg := range runCmd(t, cmd) {
		viewer.Update(msg)
	}
	if len(viewer.images) == 0 {
		t.Fatal("the debounced layout did not bring the graphics back")
	}
	if !strings.Contains(viewer.frame(), sixelIntroducer) {
		t.Fatal("the new frame does not carry the image")
	}
}

// TestGraphicsReportNamesTheCellsAndTheEscapePrefix es lo que imprime el modo
// -snapshot para poder verificar qué celdas reciben gráficos.
func TestGraphicsReportNamesTheCellsAndTheEscapePrefix(t *testing.T) {
	engine := &fakeEngine{}
	viewer := sixelModel(t, engine)
	report := strings.Join(viewer.graphicsReport(), "\n")
	if !strings.Contains(report, "row 1 column 23") {
		t.Fatalf("report does not name the first cell: %q", report)
	}
	if !strings.Contains(report, "crop 100x50") {
		t.Fatalf("report does not name the crop: %q", report)
	}
	if !strings.Contains(report, `\x1bP0;1;0q`) {
		t.Fatalf("report does not quote the escape prefix: %q", report)
	}
	if !strings.Contains(report, "blocked") {
		t.Fatalf("report does not mention the marker kept for the blocked image: %q", report)
	}
}

// TestPaintSkipsAFrameThatWouldNotChangeAnything evita reenviar el gráfico
// cuando el estado visible es el mismo.
func TestPaintSkipsAFrameThatWouldNotChangeAnything(t *testing.T) {
	engine := &fakeEngine{}
	viewer := sixelModel(t, engine)
	var out bytes.Buffer
	viewer.out = &out
	viewer.paint()
	first := out.Len()
	if first == 0 {
		t.Fatal("the first paint wrote nothing")
	}
	viewer.paint()
	if out.Len() != first {
		t.Fatalf("a frame that changed nothing was written again: %d bytes after %d", out.Len(), first)
	}
}

// TestScrollWaitsForTheAppliedOffsetBeforeRepainting comprueba que una tecla de
// scroll no coloca el gráfico con una geometría que el renderizador todavía no
// confirmó.
func TestScrollWaitsForTheAppliedOffsetBeforeRepainting(t *testing.T) {
	engine := &fakeEngine{}
	viewer := sixelModel(t, engine)
	var out bytes.Buffer
	viewer.out = &out
	// El frame ya cargado se pinta una vez; a partir de aquí, lo que se mida es
	// lo que provoca la tecla.
	viewer.paint()
	out.Reset()
	before := viewer.offsetY
	_, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	if out.Len() != 0 {
		t.Fatalf("the scroll key repainted before the renderer answered: %q", out.String())
	}
	if viewer.offsetY != before {
		t.Fatalf("the optimistic offset moved to %.1f before the answer", viewer.offsetY)
	}
	messages := runCmd(t, cmd)
	for _, msg := range messages {
		viewer.Update(msg)
	}
	if engine.renders < 2 {
		t.Fatalf("renders = %d, want the scroll to re-render the frame", engine.renders)
	}
	if viewer.offsetY == before {
		t.Fatal("the applied offset was not adopted")
	}
	written := out.String()
	if !strings.Contains(written, sixelIntroducer) {
		t.Fatalf("the frame after scrolling carries no image: %q", written)
	}
	if !strings.HasPrefix(written, clearScreen) {
		t.Fatalf("the scroll frame did not clear the screen: %q", written[:min(len(written), 24)])
	}
}
