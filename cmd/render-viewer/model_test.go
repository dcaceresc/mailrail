package main

import (
	"context"
	"errors"
	"fmt"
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
	offsets                          []float64
	viewports                        []renderclient.Viewport
	closed                           bool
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

func (f *fakeEngine) Describe() string { return "fake renderer" }
func (f *fakeEngine) Close() error     { f.closed = true; return nil }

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
	lines := drawLayout(layout, 20, 4, "")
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
	line := drawLayout(layout, 40, 1, "")[0]
	if !strings.Contains(line, "…") {
		t.Fatalf("a run cut by its own box is not marked: %q", line)
	}
	if width := len([]rune(strings.ReplaceAll(line, "\x1b", ""))); width > 40 {
		t.Fatalf("row overflowed the terminal: %q", line)
	}
}

func TestDrawLayoutDropsGeometryOutsideTheViewport(t *testing.T) {
	layout, _ := fixtureLayout()
	lines := drawLayout(layout, 40, 1, "")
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
