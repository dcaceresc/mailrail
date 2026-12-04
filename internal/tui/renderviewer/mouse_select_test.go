package renderviewer

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// mouseFrame es un visor cargado, con su escritor de frames en un buffer: es
// el lienzo sobre el que el ratón arrastra la selección.
func mouseFrame(t *testing.T, engine *fakeEngine) (*Model, *bytes.Buffer) {
	t.Helper()
	engine.layout, engine.page = fixtureLayout()
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	out := &bytes.Buffer{}
	viewer.out = out
	loadFrame(t, viewer)
	return viewer, out
}

// driveMouse entrega un evento de ratón y, si trae una orden, su respuesta:
// la prueba de objetivo de un clic se procesa como haría Bubble Tea.
func driveMouse(t *testing.T, viewer *Model, msg tea.MouseMsg) {
	t.Helper()
	if _, cmd := viewer.Update(msg); cmd != nil {
		for _, answer := range runCmd(t, cmd) {
			viewer.Update(answer)
		}
	}
}

// mousePressDrag simula un arrastre: la pulsación fija el ancla, el
// movimiento extiende la selección hasta la celda dada y el soltado la suelta.
func mousePressDrag(t *testing.T, viewer *Model, from, to cellPos) {
	t.Helper()
	driveMouse(t, viewer, tea.MouseMsg{X: from.col, Y: from.row, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	driveMouse(t, viewer, tea.MouseMsg{X: to.col, Y: to.row, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft})
	driveMouse(t, viewer, tea.MouseMsg{X: to.col, Y: to.row, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
}

// TestMouseDragSelectsAndCopyCopiesIt fija la regla del ratón en el modo
// híbrido: pulsar, arrastrar y soltar deja la selección de texto activa, el
// frame la dibuja invertida y y la copia por OSC 52.
func TestMouseDragSelectsAndCopyCopiesIt(t *testing.T) {
	engine := &fakeEngine{}
	viewer, out := mouseFrame(t, engine)
	mousePressDrag(t, viewer, cellPos{col: 0, row: 0}, cellPos{col: 3, row: 1})
	if !viewer.sel.active {
		t.Fatal("dragging with the left button did not start a selection")
	}
	frame := viewer.frame()
	if !strings.Contains(frame, "\x1b[7mHola\x1b[0m") {
		t.Fatalf("the dragged selection did not render «Hola» reversed: %q", frame)
	}
	if _, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")}); cmd != nil {
		runCmd(t, cmd)
	}
	sequence := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("Hola")) + "\x1b\\"
	if !strings.Contains(out.String(), sequence) {
		t.Fatalf("the dragged selection did not reach the clipboard: %q", out.String())
	}
}

// TestMouseDragCancelsAPendingLinkConfirmation: arrastrar después de pulsar
// sobre un enlace es seleccionar texto, no abrir el enlace; la confirmación
// pendiente se retira y el soltado no propone nada.
func TestMouseDragCancelsAPendingLinkConfirmation(t *testing.T) {
	engine := &fakeEngine{}
	viewer, _ := mouseFrame(t, engine)
	// La celda (20,0) cae dentro del enlace del fixture: la pulsación propone
	// la confirmación, el arrastre la retira.
	driveMouse(t, viewer, tea.MouseMsg{X: 20, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if viewer.confirm == nil {
		t.Fatal("the press did not propose the link confirmation")
	}
	viewer.Update(tea.MouseMsg{X: 3, Y: 2, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft})
	if viewer.confirm != nil {
		t.Fatal("dragging kept the link confirmation pending")
	}
	if !viewer.sel.active {
		t.Fatal("dragging did not select text")
	}
}

// TestMouseJitterKeepsTheLinkClick fija el umbral del arrastre por abajo: un
// temblor menor que el umbral entre pulsar y soltar sigue siendo el clic que
// empezó en la pulsación. La confirmación del enlace se conserva y no nace
// ninguna selección.
func TestMouseJitterKeepsTheLinkClick(t *testing.T) {
	engine := &fakeEngine{}
	viewer, _ := mouseFrame(t, engine)
	// La celda (20,0) cae dentro del enlace del fixture.
	driveMouse(t, viewer, tea.MouseMsg{X: 20, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if viewer.confirm == nil {
		t.Fatal("the press did not propose the link confirmation")
	}
	// Umbral - 1: una celda en cada eje no es un arrastre.
	viewer.Update(tea.MouseMsg{X: 21, Y: 1, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft})
	if viewer.sel.active {
		t.Fatalf("a one-cell jitter started a selection: %+v", viewer.sel)
	}
	if viewer.confirm == nil {
		t.Fatal("a one-cell jitter cancelled the link confirmation")
	}
	driveMouse(t, viewer, tea.MouseMsg{X: 21, Y: 1, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	if viewer.confirm == nil {
		t.Fatal("the release after a jitter lost the link confirmation")
	}
	if viewer.sel.active {
		t.Fatalf("the release after a jitter left a selection: %+v", viewer.sel)
	}
}

// TestMouseMotionAtTheThresholdStartsTheDrag fija el umbral por arriba: en el
// umbral exacto ya no es un clic. La misma distancia en columnas que en filas
// abre la selección y retira la confirmación pendiente, porque la distancia se
// mide por eje.
func TestMouseMotionAtTheThresholdStartsTheDrag(t *testing.T) {
	for _, moved := range []cellPos{{col: 18, row: 0}, {col: 20, row: 2}} {
		engine := &fakeEngine{}
		viewer, _ := mouseFrame(t, engine)
		driveMouse(t, viewer, tea.MouseMsg{X: 20, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
		if viewer.confirm == nil {
			t.Fatal("the press did not propose the link confirmation")
		}
		driveMouse(t, viewer, tea.MouseMsg{X: moved.col, Y: moved.row, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft})
		if viewer.confirm != nil {
			t.Fatalf("motion to %+v kept the link confirmation pending", moved)
		}
		if !viewer.sel.active {
			t.Fatalf("motion to %+v did not start a selection", moved)
		}
	}
}

// TestHitTestArrivingDuringADragDoesNotConfirm: el arrastre manda. La respuesta
// de la pulsación que empezó el arrastre puede llegar cuando el arrastre ya
// retiró la confirmación; no puede volver a crearla, ni siquiera después del
// soltado. Un clic nuevo vuelve a proponer el enlace.
func TestHitTestArrivingDuringADragDoesNotConfirm(t *testing.T) {
	engine := &fakeEngine{}
	viewer, _ := mouseFrame(t, engine)
	// La pulsación pide el objetivo al motor; su respuesta se queda en vuelo.
	_, cmd := viewer.Update(tea.MouseMsg{X: 20, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if cmd == nil {
		t.Fatal("the press did not ask the engine for the click target")
	}
	// El arrastre empieza antes de que la respuesta llegue.
	viewer.Update(tea.MouseMsg{X: 5, Y: 3, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft})
	if !viewer.sel.active {
		t.Fatal("the drag did not start a selection")
	}
	for _, answer := range runCmd(t, cmd) {
		viewer.Update(answer)
	}
	if viewer.confirm != nil {
		t.Fatal("a hit-test result arriving during the drag resurrected the link confirmation")
	}
	if !viewer.sel.active {
		t.Fatal("the late hit-test result ended the drag selection")
	}
	// Tampoco después del soltado: la respuesta en vuelo describe el clic que
	// el arrastre ya había sustituido.
	viewer.Update(tea.MouseMsg{X: 5, Y: 3, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	for _, answer := range runCmd(t, cmd) {
		viewer.Update(answer)
	}
	if viewer.confirm != nil {
		t.Fatal("a hit-test result arriving after the release resurrected the link confirmation")
	}
	// Un clic nuevo sí propone el enlace: el arrastre no deja el visor sordo.
	driveMouse(t, viewer, tea.MouseMsg{X: 20, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if viewer.confirm == nil {
		t.Fatal("a new click after the drag no longer proposes the link")
	}
}

// TestMousePressAndReleaseWithoutMotionDoesNotSelect: un clic sin arrastre no
// deja selección y sigue preguntando al motor por el objetivo del clic.
func TestMousePressAndReleaseWithoutMotionDoesNotSelect(t *testing.T) {
	engine := &fakeEngine{}
	viewer, out := mouseFrame(t, engine)
	driveMouse(t, viewer, tea.MouseMsg{X: 0, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	driveMouse(t, viewer, tea.MouseMsg{X: 0, Y: 0, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	if viewer.sel.active {
		t.Fatal("a click without drag started a selection")
	}
	if strings.Contains(out.String(), "\x1b]52") {
		t.Fatalf("a click wrote to the clipboard: %q", out.String())
	}
}

// TestMouseDragAnchorsAtThePressCellEvenPastThePanel: el arrastre que sale del
// panel se recorta a él, como el cursor de la selección de teclado.
func TestMouseDragAnchorsAtThePressCellEvenPastThePanel(t *testing.T) {
	engine := &fakeEngine{}
	viewer, _ := mouseFrame(t, engine)
	mousePressDrag(t, viewer, cellPos{col: 0, row: 0}, cellPos{col: 500, row: 500})
	if viewer.sel.cursor != (cellPos{col: viewer.width - 1, row: viewer.contentRows() - 1}) {
		t.Fatalf("the drag cursor escaped the panel: %+v", viewer.sel.cursor)
	}
	if viewer.sel.anchor != (cellPos{col: 0, row: 0}) {
		t.Fatalf("the drag anchor moved: %+v", viewer.sel.anchor)
	}
}

// TestImageNoteIsAnnouncedInTheHints: el texto fijado por el modelo integrador
// encabeza la línea de ayuda, que conserva sus pistas después.
func TestImageNoteIsAnnouncedInTheHints(t *testing.T) {
	engine := &fakeEngine{}
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.SetImageNote("images: sixel (TERM=foot)")
	loadFrame(t, viewer)
	hints := viewer.hintLine()
	if !strings.Contains(hints, "images: sixel (TERM=foot)") {
		t.Fatalf("the image note is missing from the hints: %q", hints)
	}
	if !strings.Contains(hints, "↓/↑ scroll") {
		t.Fatalf("the hints disappeared behind the image note: %q", hints)
	}
}

// TestNoImageNoteKeepsTheHintsUnchanged: sin nota el visor se comporta como
// siempre, que es lo que deja la salida de render-viewer intacta.
func TestNoImageNoteKeepsTheHintsUnchanged(t *testing.T) {
	engine := &fakeEngine{}
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	loadFrame(t, viewer)
	want := styleDim("↓/↑ scroll · tab focus link · enter open · q quit")
	if got := viewer.hintLine(); got != want {
		t.Fatalf("hint line = %q, want %q", got, want)
	}
}

// TestCopyWithoutWriterReportsTheReason: sin escritor no hay secuencia que
// llegue al terminal y la línea de aviso lo dice tal cual.
func TestCopyWithoutWriterReportsTheReason(t *testing.T) {
	engine := &fakeEngine{}
	viewer, out := selectFrame(t, engine, []string{"l", "l", "l"})
	viewer.SetOut(nil)
	if _, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")}); cmd != nil {
		runCmd(t, cmd)
	}
	if strings.Contains(out.String(), "\x1b]52") {
		t.Fatalf("a copy happened without a writer: %q", out.String())
	}
	if !strings.Contains(viewer.notice, "Not copied: no clipboard writer is configured.") {
		t.Fatalf("the refusal is not visible: %q", viewer.notice)
	}
}

// TestClearErasesTheScreenForTheNextOwner: el borrado deja la pantalla limpia
// y, con Kitty, retira también los gráficos colocados.
func TestClearErasesTheScreenForTheNextOwner(t *testing.T) {
	engine := &fakeEngine{}
	viewer, out := mouseFrame(t, engine)
	viewer.Clear()
	if got := out.String(); !strings.Contains(got, "\x1b[2J\x1b[H") {
		t.Fatalf("the clear did not erase the screen: %q", got)
	}
	// Con Kitty el borrado propio del protocolo va con el de la pantalla.
	viewer.SetGraphics(GraphicsKitty, "kitty (TERM=kitty)")
	viewer.Clear()
	if !strings.Contains(out.String(), kittyDeleteAll) {
		t.Fatalf("the clear did not delete the kitty graphics: %q", out.String())
	}
}
