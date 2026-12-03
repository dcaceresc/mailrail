package renderviewer

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"mailrail/internal/renderclient"
)

// selectWith carga la maquetación dada y arranca una selección con v y los
// movimientos dados, como lo haría el teclado. Devuelve el modelo listo para
// aserciones, con su escritor de frames en un buffer.
func selectWith(t *testing.T, engine *fakeEngine, layout renderclient.Layout, page renderclient.PageSize, moves []string) (*Model, *bytes.Buffer) {
	t.Helper()
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	out := &bytes.Buffer{}
	viewer.out = out
	loadFrame(t, viewer)
	if _, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("v")}); cmd != nil {
		runCmd(t, cmd)
	}
	for _, move := range moves {
		if _, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(move)}); cmd != nil {
			runCmd(t, cmd)
		}
	}
	return viewer, out
}

// selectFrame es selectWith con la maquetación de referencia del paquete.
func selectFrame(t *testing.T, engine *fakeEngine, moves []string) (*Model, *bytes.Buffer) {
	t.Helper()
	layout, page := fixtureLayout()
	return selectWith(t, engine, layout, page, moves)
}

// TestVStartsSelectionAndArrowsExtendIt fija la regla central del teclado: v
// ancla la selección en la celda del cursor y las flechas la extienden dentro
// del panel dibujado.
func TestVStartsSelectionAndArrowsExtendIt(t *testing.T) {
	engine := &fakeEngine{}
	viewer, _ := selectFrame(t, engine, []string{"l", "l", "l", "j"})
	if !viewer.sel.active {
		t.Fatal("v did not start a selection")
	}
	// Del ancla (0,0) al cursor (3,1): el rectángulo cubre el texto «Hola»,
	// celdas 0–3 de la fila 0, y las cuatro celdas vacías de la fila 1.
	frame := viewer.frame()
	if !strings.Contains(frame, "\x1b[7mHola\x1b[0m") {
		t.Fatalf("the selection did not render «Hola» reversed: %q", frame)
	}
	if !strings.Contains(frame, "\x1b[7m    \x1b[0m") {
		t.Fatalf("the blank cells inside the selection are not reversed: %q", frame)
	}
	// Las tiradas fuera de la selección no se invierten.
	if strings.Contains(frame, "\x1b[7mmundo") || strings.Contains(frame, "\x1b[7mEnlace") {
		t.Fatalf("runs outside the selection were reversed: %q", frame)
	}
	if !strings.Contains(viewer.hintLine(), "y copy") {
		t.Fatalf("the hint does not offer the copy action: %q", viewer.hintLine())
	}
}

// TestSelectionSurvivesScroll: el ancla vive en coordenadas del documento, así
// que un desplazamiento y su vuelta no borran la selección ni la mueven.
func TestSelectionSurvivesScroll(t *testing.T) {
	engine := &fakeEngine{}
	viewer, _ := selectFrame(t, engine, []string{"l", "l", "l"})
	before := viewer.sel.docBox()
	if _, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyPgDown}); cmd != nil {
		for _, msg := range runCmd(t, cmd) {
			viewer.Update(msg)
		}
	}
	if viewer.offsetY == 0 {
		t.Fatal("the scroll did not happen")
	}
	if got := viewer.sel.docBox(); got != before {
		t.Fatalf("the selection moved with the scroll: %+v, want %+v", got, before)
	}
	if !viewer.sel.active {
		t.Fatal("the scroll cleared the selection")
	}
	if _, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyPgUp}); cmd != nil {
		for _, msg := range runCmd(t, cmd) {
			viewer.Update(msg)
		}
	}
	if viewer.offsetY != 0 {
		t.Fatalf("the scroll back did not return to the origin: %v", viewer.offsetY)
	}
	if !strings.Contains(viewer.frame(), "\x1b[7mHola\x1b[0m") {
		t.Fatal("the selection did not survive the round trip of scroll")
	}
}

// TestSelectionClearsWhenTheMessageChanges: recargar el mensaje es «cambiar de
// mensaje» en esta rebanada, y una selección del mensaje anterior no puede
// sobrevivirlo.
func TestSelectionClearsWhenTheMessageChanges(t *testing.T) {
	engine := &fakeEngine{}
	viewer, _ := selectFrame(t, engine, []string{"l", "l", "l"})
	if _, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")}); cmd != nil {
		for _, msg := range runCmd(t, cmd) {
			viewer.Update(msg)
		}
	}
	if viewer.sel.active {
		t.Fatal("the selection survived the message change")
	}
	if strings.Contains(viewer.frame(), "\x1b[7m") {
		t.Fatalf("the frame still shows the old selection: %q", viewer.frame())
	}
}

// TestSelectionNeverLeavesTheDrawnPanel: el cursor de selección se recorta a las
// columnas y filas del panel; el rectángulo del documento nunca sale de ahí.
func TestSelectionNeverLeavesTheDrawnPanel(t *testing.T) {
	engine := &fakeEngine{}
	viewer, _ := selectFrame(t, engine, []string{"h", "k", "k"})
	if viewer.sel.cursor != (cellPos{col: 0, row: 0}) {
		t.Fatalf("the cursor escaped the panel: %+v", viewer.sel.cursor)
	}
	for i := 0; i < 200; i++ {
		viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("l")})
	}
	for i := 0; i < 100; i++ {
		viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	}
	if viewer.sel.cursor.col != viewer.width-1 || viewer.sel.cursor.row != viewer.contentRows()-1 {
		t.Fatalf("the cursor = %+v, want the last cell of the panel", viewer.sel.cursor)
	}
	box := viewer.sel.docBox()
	if box.X < 0 || box.Y < 0 || box.X+box.Width > float64(viewer.width)*cellWidthPX ||
		box.Y+box.Height > float64(viewer.contentRows())*cellHeightPX {
		t.Fatalf("the selection left the drawn panel: %+v", box)
	}
}

// TestCopyEmitsOSC52WithBase64OfTheSelection fija la secuencia exacta: OSC 52
// con el portapapeles «c», base64 estándar del texto UTF‑8 saneado y ST de
// cierre, escrita solo por la acción explícita y.
func TestCopyEmitsOSC52WithBase64OfTheSelection(t *testing.T) {
	engine := &fakeEngine{}
	viewer, out := selectFrame(t, engine, []string{"l", "l", "l"})
	if _, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")}); cmd != nil {
		runCmd(t, cmd)
	}
	sequence := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("Hola")) + "\x1b\\"
	if !strings.Contains(out.String(), sequence) {
		t.Fatalf("the clipboard sequence is missing or wrong: %q", out.String())
	}
	if !strings.Contains(viewer.notice, "Copied 4 bytes") {
		t.Fatalf("the notice does not report the copy: %q", viewer.notice)
	}
}

// TestCopyRefusesAnEmptySelection: una selección sin texto no emite nada y lo
// dice en la línea de aviso.
func TestCopyRefusesAnEmptySelection(t *testing.T) {
	engine := &fakeEngine{}
	// Ocho pasos abajo y reancla con v: la celda (0,8) del fixture no tiene
	// texto debajo (el enlace de la fila 9 queda fuera de la selección).
	viewer, out := selectFrame(t, engine, []string{"j", "j", "j", "j", "j", "j", "j", "j", "v"})
	if _, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")}); cmd != nil {
		runCmd(t, cmd)
	}
	if strings.Contains(out.String(), "\x1b]52") {
		t.Fatalf("an empty selection was copied: %q", out.String())
	}
	if !strings.Contains(viewer.notice, "Not copied") {
		t.Fatalf("the refusal is not visible: %q", viewer.notice)
	}
}

// TestCopyRefusesPayloadAboveTheCap prueba el guardia del tope directamente:
// hoy ninguna selección de panel alcanza el tope, así que la regla se ejercita
// con el texto límite.
func TestCopyRefusesPayloadAboveTheCap(t *testing.T) {
	if _, err := buildClipboardPayload(""); err == nil {
		t.Fatal("an empty payload was accepted")
	}
	over := strings.Repeat("a", clipboardMaxBytes+1)
	if _, err := buildClipboardPayload(over); err == nil {
		t.Fatal("a payload above the cap was accepted")
	} else if !strings.Contains(err.Error(), "clipboard cap") {
		t.Fatalf("the error does not name the cap: %v", err)
	}
	if payload, err := buildClipboardPayload(strings.Repeat("a", clipboardMaxBytes)); err != nil {
		t.Fatalf("a payload at the cap was refused: %v", err)
	} else if !strings.HasPrefix(payload, "\x1b]52;c;") || !strings.HasSuffix(payload, "\x1b\\") {
		t.Fatalf("the payload is not an OSC 52 sequence: %q", payload[:20])
	}
}

// controlCharLayout es una maquetación cuyo texto trae C0, DEL y C1, como el
// que el visor nunca debería dejar llegar al portapapeles.
func controlCharLayout() (renderclient.Layout, renderclient.PageSize) {
	layout, page := fixtureLayout()
	layout.TextRuns = []renderclient.TextRun{{
		Text: "a\x1bb\x07c\x7fd\u0085e",
		Box:  renderclient.Box{X: 0, Y: 0, Width: 110, Height: 18},
	}}
	return layout, page
}

// TestClipboardNeverContainsControlCharacters: el copiado reutiliza la
// sanitización del visor, así que ni un byte de control llega a la secuencia.
func TestClipboardNeverContainsControlCharacters(t *testing.T) {
	layout, page := controlCharLayout()
	engine := &fakeEngine{}
	viewer, out := selectWith(t, engine, layout, page, nil)
	for i := 0; i < 10; i++ {
		viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("l")})
	}
	if _, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")}); cmd != nil {
		runCmd(t, cmd)
	}
	start := strings.Index(out.String(), "\x1b]52;c;")
	if start < 0 {
		t.Fatalf("no clipboard sequence was emitted: %q", out.String())
	}
	encoded := out.String()[start+len("\x1b]52;c;"):]
	end := strings.Index(encoded, "\x1b\\")
	decoded, err := base64.StdEncoding.DecodeString(encoded[:end])
	if err != nil {
		t.Fatalf("the payload is not valid base64: %v", err)
	}
	for _, b := range decoded {
		if b < 0x20 || b == 0x7f || (b >= 0x80 && b <= 0x9f) {
			t.Fatalf("the payload carries the control byte %#x: %q", b, decoded)
		}
	}
	// Los caracteres de control se volvieron espacios, no se recortaron.
	if string(decoded) != "a b c d e" {
		t.Fatalf("the sanitisation changed the text instead of replacing: %q", decoded)
	}
}

// TestNothingIsCopiedWithoutAnExplicitAction: desplazarse, enfocar, recargar o
// hacer clic nunca escribe en el portapapeles.
func TestNothingIsCopiedWithoutAnExplicitAction(t *testing.T) {
	engine := &fakeEngine{}
	viewer, out := selectFrame(t, engine, nil)
	viewer.Update(tea.KeyMsg{Type: tea.KeyTab})
	viewer.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	viewer.Update(tea.MouseMsg{X: 5, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	if _, cmd := viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")}); cmd != nil {
		for _, msg := range runCmd(t, cmd) {
			viewer.Update(msg)
		}
	}
	if strings.Contains(out.String(), "\x1b]52") {
		t.Fatalf("something was copied without an explicit action: %q", out.String())
	}
}

// TestMouseInHybridModeFollowsTheVisualRules: el modo híbrido comparte la capa
// de ratón del modo visual: la rueda desplaza y un clic sobre un enlace pide la
// misma confirmación; un clic fuera de un enlace o en el estado no hace nada.
func TestMouseInHybridModeFollowsTheVisualRules(t *testing.T) {
	engine := &fakeEngine{}
	viewer := sixelModel(t, engine)
	opened := []string{}
	viewer.openURL = func(target string) error { opened = append(opened, target); return nil }

	// Clic sobre el enlace (celda 20,0) y confirmación pendiente, nada abierto.
	_, cmd := viewer.Update(tea.MouseMsg{X: 20, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	for _, msg := range runCmd(t, cmd) {
		viewer.Update(msg)
	}
	if engine.hitCalls != 1 {
		t.Fatalf("hit_test calls = %d, want one per click", engine.hitCalls)
	}
	if viewer.confirm == nil {
		t.Fatal("a click on a link in hybrid mode did not ask for confirmation")
	}
	if len(opened) != 0 {
		t.Fatalf("the click opened %v without confirmation", opened)
	}
	press(t, viewer, "n") // declinar antes de probar los demás caminos

	// La rueda desplaza por el mismo camino del teclado.
	before := engine.scrolls
	_, cmd = viewer.Update(tea.MouseMsg{X: 0, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	for _, msg := range runCmd(t, cmd) {
		viewer.Update(msg)
	}
	if engine.scrolls == before {
		t.Fatal("the wheel did not scroll")
	}

	// Un clic en las filas de estado no pregunta al motor.
	statusCalls := engine.hitCalls
	_, cmd = viewer.Update(tea.MouseMsg{X: 2, Y: viewer.contentRows(), Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if cmd != nil {
		runCmd(t, cmd)
	}
	if engine.hitCalls != statusCalls {
		t.Fatalf("a click on the status rows called hit_test %d times", engine.hitCalls-statusCalls)
	}

	// Un clic fuera de cualquier enlace no propone nada.
	if _, cmd := viewer.Update(tea.MouseMsg{X: 0, Y: 5, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}); cmd != nil {
		for _, msg := range runCmd(t, cmd) {
			viewer.Update(msg)
		}
	}
	if viewer.confirm != nil {
		t.Fatal("a click outside a link asked for confirmation")
	}
}

// TestParseSelectReadsTwoCells: la especificación de -select es cerrada.
func TestParseSelectReadsTwoCells(t *testing.T) {
	anchor, head, err := ParseSelect("0,1:10,3")
	if err != nil || anchor != (cellPos{0, 1}) || head != (cellPos{10, 3}) {
		t.Fatalf("ParseSelect = %+v %+v, %v", anchor, head, err)
	}
	for _, bad := range []string{"", "0,1", "0,1:10,3:5,5", "a,1:2,2", "-1,0:2,2", "0,1:10"} {
		if _, _, err := ParseSelect(bad); err == nil {
			t.Fatalf("ParseSelect(%q) was accepted", bad)
		}
	}
}

// TestSnapshotRendersTheSelectionAndCopiesIt ejercita el camino de -snapshot:
// el frame lleva la selección invertida y -copy emite la secuencia y su informe.
func TestSnapshotRendersTheSelectionAndCopiesIt(t *testing.T) {
	engine := &fakeEngine{}
	engine.layout, engine.page = fixtureLayout()
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	out := &bytes.Buffer{}
	if err := RunSnapshot(viewer, 40, 12, out, "0,0:3,0", true); err != nil {
		t.Fatalf("RunSnapshot: %v", err)
	}
	if !strings.Contains(out.String(), "\x1b[7mHola\x1b[0m") {
		t.Fatalf("the snapshot frame does not render the selection reversed: %q", out.String())
	}
	want := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("Hola")) + "\x1b\\"
	if !strings.Contains(out.String(), want) {
		t.Fatalf("the snapshot did not emit the clipboard sequence: %q", out.String())
	}
}

// TestSnapshotCopyWithoutSelectionRefuses: -copy sin selección es la negación
// visible del guardia: ninguna secuencia y un error con el motivo.
func TestSnapshotCopyWithoutSelectionRefuses(t *testing.T) {
	engine := &fakeEngine{}
	engine.layout, engine.page = fixtureLayout()
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	out := &bytes.Buffer{}
	if err := RunSnapshot(viewer, 40, 12, out, "", true); err == nil {
		t.Fatal("a copy without a selection succeeded")
	}
	if strings.Contains(out.String(), "\x1b]52") {
		t.Fatalf("the refusal still emitted a sequence: %q", out.String())
	}
}
