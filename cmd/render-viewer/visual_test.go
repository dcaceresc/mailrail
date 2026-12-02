package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"mailrail/internal/renderclient"
)

// visualModel devuelve un modelo en modo visual, ya cargado, con SIXEL activo y
// sin medidas de celda: es la ruta de esta máquina y la que produce un raster de
// un píxel CSS por píxel de terminal.
func visualModel(t *testing.T, engine *fakeEngine) *model {
	t.Helper()
	layout, page := fixtureLayout()
	layout.Images[2] = renderclient.Image{
		Src:           "https://cdn.example/hero.png",
		Box:           renderclient.Box{X: 0, Y: 90, Width: 200, Height: 40},
		BlockedReason: "remote-blocked", InViewport: true,
	}
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.mode = modeVisual
	viewer.graphics = graphicsSixel
	loadFrame(t, viewer)
	return viewer
}

// TestParseModeKeepsHybridAsTheDefault deja el modo como una elección cerrada y
// con el valor de siempre: cualquier valor que no se reconozca se rechaza.
func TestParseModeKeepsHybridAsTheDefault(t *testing.T) {
	for value, want := range map[string]representationMode{
		"":       modeHybrid,
		"hybrid": modeHybrid,
		"visual": modeVisual,
		"VISUAL": modeVisual,
	} {
		got, err := parseMode(value)
		if err != nil || got != want {
			t.Fatalf("parseMode(%q) = %v, %v", value, got, err)
		}
	}
	if _, err := parseMode("kitty"); err == nil {
		t.Fatal("an unknown mode was accepted")
	}
}

// TestHybridModeIsUnchangedByTheNewFlag conserva el comportamiento por defecto:
// las imágenes se siguen dibujando una por una y la línea de estado no menciona
// el modo visual.
func TestHybridModeIsUnchangedByTheNewFlag(t *testing.T) {
	engine := &fakeEngine{}
	viewer := sixelModel(t, engine)
	if viewer.mode != modeHybrid {
		t.Fatalf("the default mode = %v, want hybrid", viewer.mode)
	}
	frame := viewer.frame()
	if got := strings.Count(frame, sixelIntroducer); got != 2 {
		t.Fatalf("hybrid frame carries %d sixel sequences, want one per image", got)
	}
	if strings.Contains(viewer.statusLine(), "visual") {
		t.Fatalf("the hybrid status line mentions the visual mode: %q", viewer.statusLine())
	}
	if !strings.Contains(viewer.View(), "Hola") {
		t.Fatalf("the hybrid frame lost its native text: %q", viewer.View())
	}
}

// TestVisualModeDrawsOneViewportRaster es la diferencia central de la rebanada:
// el viewport entero se dibuja como un único bloque SIXEL y el texto nativo deja
// de ocupar el cuerpo.
func TestVisualModeDrawsOneViewportRaster(t *testing.T) {
	engine := &fakeEngine{}
	viewer := visualModel(t, engine)
	if !viewer.loaded {
		t.Fatalf("the fixture did not load: %q", viewer.status)
	}
	if viewer.raster == nil {
		t.Fatal("visual mode did not build a viewport raster")
	}
	if engine.renders != 1 {
		t.Fatalf("renders = %d, want one viewport raster", engine.renders)
	}
	if engine.imageCalls != 0 {
		t.Fatalf("get_images calls = %d, want none: the raster already carries the images", engine.imageCalls)
	}
	frame := viewer.frame()
	if got := strings.Count(frame, sixelIntroducer); got != 1 {
		t.Fatalf("visual frame carries %d sixel sequences, want one whole viewport", got)
	}
	// El raster empieza en el origen del terminal.
	if !strings.Contains(frame, cursorHome+cursorTo(0, 0)+sixelIntroducer) {
		t.Fatalf("the raster is not placed at the origin: %q", frame[:min(len(frame), 80)])
	}
	// El cuerpo lo dibuja el raster: no se duplica como texto nativo.
	body := strings.Join(viewer.bodyLines(viewer.contentRows()), "\n")
	if strings.Contains(body, "Hola") {
		t.Fatalf("visual mode still drew native text over the raster: %q", body)
	}
	if !strings.Contains(viewer.statusLine(), "visual") {
		t.Fatalf("the status line does not say the mode: %q", viewer.statusLine())
	}
	if !strings.Contains(strings.Join(viewer.graphicsReport(), "\n"), "mode: visual") {
		t.Fatalf("the snapshot report does not say the mode: %q", viewer.graphicsReport())
	}
}

// TestVisualModeNeverRequestsARenderLargerThanTheViewport: el raster es del
// tamaño visible, no del documento. Se comprueba en la carga y al desplazar.
func TestVisualModeNeverRequestsARenderLargerThanTheViewport(t *testing.T) {
	engine := &fakeEngine{}
	viewer := visualModel(t, engine)
	visible := viewer.viewport()
	for index, requested := range engine.renderViewports {
		if requested != visible {
			t.Fatalf("render %d asked for %+v, the visible viewport is %+v", index, requested, visible)
		}
	}
	if engine.page.Height <= visible.Height {
		t.Fatalf("the fixture is not taller than the panel: page %d, viewport %d", engine.page.Height, visible.Height)
	}
	for _, msg := range pressKey(t, viewer, tea.KeyDown) {
		viewer.Update(msg)
	}
	if len(engine.renderOffsets) < 2 {
		t.Fatalf("renders = %d, want the scroll to request a new one", len(engine.renderOffsets))
	}
	if engine.renderOffsets[len(engine.renderOffsets)-1] != viewer.offsetY {
		t.Fatalf("the last render used offset %v, the applied offset is %v", engine.renderOffsets[len(engine.renderOffsets)-1], viewer.offsetY)
	}
	if engine.renderViewports[len(engine.renderViewports)-1] != viewer.viewport() {
		t.Fatalf("the scroll requested %+v, the visible viewport is %+v", engine.renderViewports[len(engine.renderViewports)-1], viewer.viewport())
	}
}

// TestVisualModeWithoutSixelSaysSoAndShowsHybrid es la degradación honesta: sin
// SIXEL no se pide ni se dibuja un raster; el mensaje sigue legible con el texto
// nativo y la línea de estado nombra el modo que se está usando.
func TestVisualModeWithoutSixelSaysSoAndShowsHybrid(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.mode = modeVisual
	viewer.graphics = graphicsPlaceholders
	loadFrame(t, viewer)
	if viewer.raster != nil {
		t.Fatal("visual mode built a raster without sixel support")
	}
	if engine.renders != 0 {
		t.Fatalf("renders = %d without sixel support", engine.renders)
	}
	frame := viewer.frame()
	if strings.Contains(frame, sixelIntroducer) {
		t.Fatal("a graphics sequence was emitted without support")
	}
	if !strings.Contains(viewer.View(), "Hola") {
		t.Fatalf("the fallback did not show the message as native text: %q", viewer.View())
	}
	status := viewer.statusLine()
	if !strings.Contains(status, "visual mode unavailable") {
		t.Fatalf("the status line does not say visual mode is unavailable: %q", status)
	}
	if !strings.Contains(status, "hybrid") {
		t.Fatalf("the status line does not offer hybrid mode: %q", status)
	}
	if !strings.Contains(strings.Join(viewer.graphicsReport(), "\n"), "visual mode unavailable") {
		t.Fatalf("the snapshot report does not say visual mode is unavailable: %q", viewer.graphicsReport())
	}
}

// TestVisualFallbackWithoutTheRendererSaysSo completa la degradación honesta: sin
// renderizador tampoco hay raster, y la línea de estado lo dice en vez de fingir
// el modo pedido.
func TestVisualFallbackWithoutTheRendererSaysSo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mensaje.html")
	if err := os.WriteFile(path, []byte(`<p>Hola desde el texto plano</p>`), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	engine := &fakeEngine{loadErr: fmt.Errorf("%w: the binary is missing", renderclient.ErrUnavailable)}
	viewer := newTestModel(t, engine, path)
	viewer.mode = modeVisual
	viewer.graphics = graphicsSixel
	loadFrame(t, viewer)
	if viewer.raster != nil {
		t.Fatal("a missing renderer still produced a raster")
	}
	if !strings.Contains(viewer.View(), "Hola desde el texto plano") {
		t.Fatalf("the fallback did not show the message: %q", viewer.View())
	}
	status := viewer.statusLine()
	if !strings.Contains(status, "visual mode unavailable") || !strings.Contains(status, "hybrid") {
		t.Fatalf("the status line does not explain the visual mode fallback: %q", status)
	}
}

// TestVisualModeSaysWhyTheRasterFailed mantiene la promesa del frame anterior:
// si el render del viewport falla, no queda un cuerpo vacío sin explicación.
// si el render del viewport falla, no queda un cuerpo vacío sin explicación.
func TestVisualModeSaysWhyTheRasterFailed(t *testing.T) {
	engine := &fakeEngine{renderErr: errors.New("render failed")}
	layout, page := fixtureLayout()
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.mode = modeVisual
	viewer.graphics = graphicsSixel
	loadFrame(t, viewer)
	if viewer.raster != nil {
		t.Fatal("a failed render still produced a raster")
	}
	status := viewer.statusLine()
	if !strings.Contains(status, "render failed") {
		t.Fatalf("the status line does not say why the raster is missing: %q", status)
	}
	if !strings.Contains(status, "hybrid") {
		t.Fatalf("the status line does not offer hybrid mode: %q", status)
	}
	if !strings.Contains(viewer.View(), "Hola") {
		t.Fatalf("the message disappeared with the raster: %q", viewer.View())
	}
}

// TestVisualScrollRequestsANewRenderAtTheNewOffset comprueba que el scroll no
// recorta el raster anterior: pide un render nuevo en el desplazamiento aplicado.
func TestVisualScrollRequestsANewRenderAtTheNewOffset(t *testing.T) {
	engine := &fakeEngine{}
	viewer := visualModel(t, engine)
	var out bytes.Buffer
	viewer.out = &out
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
	for _, msg := range runCmd(t, cmd) {
		viewer.Update(msg)
	}
	if viewer.offsetY == before {
		t.Fatal("the applied offset was not adopted")
	}
	if engine.renders < 2 {
		t.Fatalf("renders = %d, want the scroll to request a new viewport raster", engine.renders)
	}
	if got := engine.renderOffsets[len(engine.renderOffsets)-1]; got != viewer.offsetY {
		t.Fatalf("the new raster used offset %v, the applied offset is %v", got, viewer.offsetY)
	}
	written := out.String()
	if !strings.HasPrefix(written, clearScreen) {
		t.Fatalf("the scroll frame did not clear the screen: %q", written[:min(len(written), 24)])
	}
	if got := strings.Count(written, sixelIntroducer); got != 1 {
		t.Fatalf("the scroll frame carries %d raster(s), want one", got)
	}
}

// TestVisualResizeDropsTheRasterUntilTheNewOneArrives aplica la misma limpieza
// que la rebanada de imágenes: ninguna celda vieja sobrevive al cambio de tamaño.
func TestVisualResizeDropsTheRasterUntilTheNewOneArrives(t *testing.T) {
	engine := &fakeEngine{}
	viewer := visualModel(t, engine)
	var out bytes.Buffer
	viewer.out = &out
	viewer.Update(tea.WindowSizeMsg{Width: 50, Height: 14})
	if viewer.raster != nil {
		t.Fatal("the raster survived a resize")
	}
	if strings.Contains(out.String(), sixelIntroducer) {
		t.Fatalf("the resize frame repainted the old raster: %q", out.String())
	}
	if !strings.HasPrefix(out.String(), clearScreen) {
		t.Fatalf("the resize frame did not clear the screen: %q", out.String())
	}
	_, cmd := viewer.Update(resizeTickMsg{seq: viewer.resizeSeq})
	for _, msg := range runCmd(t, cmd) {
		viewer.Update(msg)
	}
	if viewer.raster == nil {
		t.Fatal("the debounced resize did not bring the raster back")
	}
	if !strings.Contains(viewer.frame(), sixelIntroducer) {
		t.Fatal("the new frame does not carry the raster")
	}
}

// TestVisualReloadReplacesTheRaster: R (recargar) es el "cambiar de mensaje" de
// esta rebanada y no puede dejar píxeles del documento anterior.
func TestVisualReloadReplacesTheRaster(t *testing.T) {
	engine := &fakeEngine{}
	viewer := visualModel(t, engine)
	before := viewer.raster
	if before == nil {
		t.Fatal("the loaded fixture carries no raster")
	}
	_, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	// Mientras el nuevo documento no llega, el raster anterior se descarta.
	if viewer.raster != nil {
		t.Fatal("the reload kept the previous raster before the new one arrived")
	}
	for _, msg := range runCmd(t, cmd) {
		viewer.Update(msg)
	}
	if viewer.raster == nil {
		t.Fatal("the reload did not draw a new raster")
	}
	if engine.loads != 2 {
		t.Fatalf("loads = %d, want the reload", engine.loads)
	}
}

// TestVisualQuitClearsTheScreen deja la terminal sin raster al salir, con el
// mismo borrado único que la rebanada de imágenes.
func TestVisualQuitClearsTheScreen(t *testing.T) {
	engine := &fakeEngine{}
	viewer := visualModel(t, engine)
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
		t.Fatalf("quit repainted the raster: %q", written)
	}
}

// TestVisualFocusUsesTheReportedGeometry conserva el foco por teclado: la capa de
// interacción se mueve sobre la geometría que el motor ya informa.
func TestVisualFocusUsesTheReportedGeometry(t *testing.T) {
	engine := &fakeEngine{}
	viewer := visualModel(t, engine)
	pressKey(t, viewer, tea.KeyTab)
	if viewer.focus != 0 {
		t.Fatalf("first tab focused %d", viewer.focus)
	}
	for _, msg := range pressKey(t, viewer, tea.KeyTab) {
		viewer.Update(msg)
	}
	if viewer.focus != 1 {
		t.Fatalf("second tab focused %d", viewer.focus)
	}
	if !strings.Contains(viewer.hintLine(), "link 2/2") {
		t.Fatalf("the interaction layer does not name the focused link: %q", viewer.hintLine())
	}
	if viewer.offsetY <= 0 {
		t.Fatalf("focusing the offscreen link did not scroll: offset %.1f", viewer.offsetY)
	}
}

// TestClickOnALinkAsksBeforeOpening cierra la interacción por coordenadas: el
// clic llega a hit_test, el enlace enfocado se propone y nada se abre sin y.
func TestClickOnALinkAsksBeforeOpening(t *testing.T) {
	engine := &fakeEngine{}
	opened := []string{}
	viewer := visualModel(t, engine)
	viewer.openURL = func(target string) error { opened = append(opened, target); return nil }
	// El enlace del fixture ocupa x 90–150, y 0–18 CSS px: la celda 20,0 cae
	// dentro con la conversión de esta rebanada.
	_, cmd := viewer.Update(tea.MouseMsg{X: 20, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	for _, msg := range runCmd(t, cmd) {
		viewer.Update(msg)
	}
	if engine.hitCalls != 1 {
		t.Fatalf("hit_test calls = %d, want one per click", engine.hitCalls)
	}
	if viewer.confirm == nil {
		t.Fatal("a click on a link did not ask for confirmation")
	}
	if len(opened) != 0 {
		t.Fatalf("the click opened %v without confirmation", opened)
	}
	if viewer.focus != 0 {
		t.Fatalf("the click focused %d, want the link with the clicked box", viewer.focus)
	}
	press(t, viewer, "n")
	if len(opened) != 0 {
		t.Fatalf("declining opened %v", opened)
	}
}

// TestCellToPointMapsCellsToViewportPixels fija la transformación entre la
// rejilla del terminal y los píxeles CSS que recibe hit_test.
func TestCellToPointMapsCellsToViewportPixels(t *testing.T) {
	x, y := cellToPoint(20, 0)
	if x != 112.75 || y != 11 {
		t.Fatalf("cellToPoint(20,0) = %v,%v, want the centre of the cell in css px", x, y)
	}
	if x, y := cellToPoint(0, 3); x != 2.75 || y != 77 {
		t.Fatalf("cellToPoint(0,3) = %v,%v", x, y)
	}
}

// TestClickOnTheInteractionLayerIsNotADocumentClick: la capa de estado no es
// contenido del mensaje, así que un clic ahí no pregunta al motor.
func TestClickOnTheInteractionLayerIsNotADocumentClick(t *testing.T) {
	engine := &fakeEngine{}
	viewer := visualModel(t, engine)
	_, cmd := viewer.Update(tea.MouseMsg{X: 2, Y: viewer.contentRows(), Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if cmd != nil {
		runCmd(t, cmd)
	}
	if engine.hitCalls != 0 {
		t.Fatalf("hit_test calls = %d for a click on the status row", engine.hitCalls)
	}
}

// TestClickOnEmptyContentSaysNothingToOpen evita inventar un objetivo cuando el
// motor responde que el punto no toca ningún enlace.
func TestClickOnEmptyContentSaysNothingToOpen(t *testing.T) {
	engine := &fakeEngine{}
	viewer := visualModel(t, engine)
	// Celda 0,5 cae fuera de la caja del enlace y del texto.
	_, cmd := viewer.Update(tea.MouseMsg{X: 0, Y: 5, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	for _, msg := range runCmd(t, cmd) {
		viewer.Update(msg)
	}
	if viewer.confirm != nil {
		t.Fatal("a click outside a link asked for confirmation")
	}
	if !strings.Contains(viewer.notice, "No link") {
		t.Fatalf("the viewer did not say the point has no link: %q", viewer.notice)
	}
}

// TestMouseIsIgnoredInHybridMode conserva el modo por defecto: el ratón no es
// parte del modo híbrido de esta rebanada.
func TestMouseIsIgnoredInHybridMode(t *testing.T) {
	engine := &fakeEngine{}
	viewer := sixelModel(t, engine)
	_, cmd := viewer.Update(tea.MouseMsg{X: 20, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if cmd != nil {
		runCmd(t, cmd)
	}
	if engine.hitCalls != 0 {
		t.Fatalf("hit_test calls = %d in hybrid mode", engine.hitCalls)
	}
}

// TestRasterFidelityComparesTheEncodedPixelsWithTheRendererPNG mide lo único que
// el visor cambia del PNG: el muestreo y la paleta. Un rojo y un azul puros caen
// en la paleta sin error.
func TestRasterFidelityComparesTheEncodedPixelsWithTheRendererPNG(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 8, 6))
	for y := 0; y < 6; y++ {
		for x := 0; x < 8; x++ {
			pixel := color.NRGBA{R: 255, A: 255}
			if x >= 4 {
				pixel = color.NRGBA{B: 255, A: 255}
			}
			source.Set(x, y, pixel)
		}
	}
	stats := rasterFidelity(source, image.Rect(0, 0, 8, 6))
	if stats.encodedWidth != 8 || stats.encodedHeight != 6 || stats.step != 1 {
		t.Fatalf("encoded %dx%d step %d, want 8x6 step 1", stats.encodedWidth, stats.encodedHeight, stats.step)
	}
	if stats.meanError != 0 {
		t.Fatalf("mean error = %v, want zero for palette-exact colours", stats.meanError)
	}
	if stats.within16 != 1 {
		t.Fatalf("within16 = %v, want every pixel exact", stats.within16)
	}
	// Un tono intermedio conserva el error acotado de la paleta 6×6×6: el peor
	// caso por canal es medio paso (25,5 sobre 255), nunca un error arbitrario.
	mid := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			mid.Set(x, y, color.NRGBA{R: 120, G: 130, B: 140, A: 255})
		}
	}
	stats = rasterFidelity(mid, mid.Bounds())
	if stats.meanError <= 0 || stats.meanError > 25.5 {
		t.Fatalf("mean error = %v, want the palette error between 0 and 25.5/255", stats.meanError)
	}
	if stats.within16 >= 1 {
		t.Fatalf("within16 = %v, want a mid tone to keep a measurable error", stats.within16)
	}
	if math.IsNaN(stats.meanError) || math.IsInf(stats.meanError, 0) {
		t.Fatalf("mean error = %v", stats.meanError)
	}
}

// TestVisualRasterIsScaledToTheMeasuredCell comprueba que el raster llena el
// área visible cuando la terminal informa del tamaño de su celda.
func TestVisualRasterIsScaledToTheMeasuredCell(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.mode = modeVisual
	viewer.graphics = graphicsSixel
	viewer.metrics = cellMetrics{width: 9, height: 18, known: true, source: "TIOCGWINSZ"}
	loadFrame(t, viewer)
	if viewer.raster == nil {
		t.Fatal("no raster")
	}
	// 40 columnas × 9 px de ancho y 10 filas × 18 px de alto, menos el margen
	// inferior de 6 px CSS (4,9 px de dispositivo) que evita el desplazamiento del
	// terminal. El escalado no conserva la proporción: la celda real manda.
	wantWidth := 40 * 9
	wantHeight := int(math.Floor(10*18 - 6.0/22.0*18.0))
	if viewer.raster.width != wantWidth || viewer.raster.height != wantHeight {
		t.Fatalf("raster %dx%d, want %dx%d from the measured cell",
			viewer.raster.width, viewer.raster.height, wantWidth, wantHeight)
	}
	if !strings.Contains(viewer.statusLine(), "cell 9.0x18.0 px") {
		t.Fatalf("the status line does not name the measured cell: %q", viewer.statusLine())
	}
}

// TestPrepareVisualRasterRefusesWithoutSixel mantiene la detección como única
// puerta: sin soporte no se pide un render para nada.
func TestPrepareVisualRasterRefusesWithoutSixel(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	engine.layout, engine.page = layout, page
	plan := prepareVisualRaster(context.Background(), engine, layout, layout.Viewport, 40, 10, graphicsPlaceholders, cellMetrics{})
	if plan.raster != nil {
		t.Fatal("a plan without sixel support produced a raster")
	}
	if !strings.Contains(plan.note, "sixel") {
		t.Fatalf("note = %q, want the missing support named", plan.note)
	}
	if engine.renders != 0 {
		t.Fatalf("renders = %d without sixel support", engine.renders)
	}
}

// TestVisualRasterSequenceStaysInsideTheSixelBudget deja el presupuesto como un
// límite explícito: el raster se dibuja o se explica, nunca se emite a medias.
func TestVisualRasterSequenceStaysInsideTheSixelBudget(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	engine.layout, engine.page = layout, page
	plan := prepareVisualRaster(context.Background(), engine, layout, layout.Viewport, 40, 10, graphicsSixel, cellMetrics{})
	if plan.raster == nil {
		t.Fatalf("no raster: %q", plan.note)
	}
	if len(plan.raster.seq) > sixelMaxBytes {
		t.Fatalf("raster sequence is %d bytes, over the %d budget", len(plan.raster.seq), sixelMaxBytes)
	}
	if plan.raster.row != 0 || plan.raster.col != 0 {
		t.Fatalf("raster placed at %d,%d, want the origin", plan.raster.row, plan.raster.col)
	}
}
