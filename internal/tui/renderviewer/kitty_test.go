package renderviewer

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"mailrail/internal/renderclient"
)

// TestDetectGraphicsAddsKittyWhenTheTerminalDeclaresIt fija la detección de
// Kitty: solo terminales que anuncian el protocolo en el entorno reciben sus
// secuencias, nunca una terminal muda.
func TestDetectGraphicsAddsKittyWhenTheTerminalDeclaresIt(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want GraphicsMode
	}{
		{"TERM xterm-kitty", map[string]string{"TERM": "xterm-kitty"}, GraphicsKitty},
		{"TERM kitty", map[string]string{"TERM": "kitty"}, GraphicsKitty},
		{"TERM_PROGRAM kitty", map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "kitty"}, GraphicsKitty},
		{"KITTY_WINDOW_ID", map[string]string{"TERM": "xterm-256color", "KITTY_WINDOW_ID": "3"}, GraphicsKitty},
		{"kitty antes que sixel", map[string]string{"TERM": "xterm-kitty", "TERM_PROGRAM": "WezTerm"}, GraphicsKitty},
		{"terminal muda", map[string]string{"TERM": "xterm-256color"}, GraphicsPlaceholders},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			mode, note := DetectGraphics("auto", environment(test.env))
			if mode != test.want {
				t.Fatalf("mode = %v, want %v (note %q)", mode, test.want, note)
			}
			if note == "" {
				t.Fatal("the detection did not explain itself")
			}
		})
	}
}

// TestForcedKittyFallsBackToSixelThenPlaceholders es la cadena de degradación
// pedida: -graphics=kitty sin soporte Kitty retrocede a SIXEL cuando el entorno
// lo anuncia y a marcadores cuando no; con soporte Kitty se obedece.
func TestForcedKittyFallsBackToSixelThenPlaceholders(t *testing.T) {
	mode, note := DetectGraphics("kitty", environment(map[string]string{"TERM": "xterm-kitty"}))
	if mode != GraphicsKitty {
		t.Fatalf("mode = %v, want kitty in a kitty terminal (note %q)", mode, note)
	}
	if !strings.Contains(note, "kitty") {
		t.Fatalf("note = %q, want the forced flag named", note)
	}
	mode, note = DetectGraphics("kitty", environment(map[string]string{"TERM": "foot"}))
	if mode != GraphicsSixel {
		t.Fatalf("mode = %v, want the sixel fallback (note %q)", mode, note)
	}
	if !strings.Contains(note, "kitty") || !strings.Contains(note, "sixel") {
		t.Fatalf("note = %q, want both the request and the fallback named", note)
	}
	mode, note = DetectGraphics("kitty", environment(map[string]string{"TERM": "xterm-256color"}))
	if mode != GraphicsPlaceholders {
		t.Fatalf("mode = %v, want placeholders when nothing is detected (note %q)", mode, note)
	}
	if !strings.Contains(note, "kitty") {
		t.Fatalf("note = %q, want the refused request named", note)
	}
	// La orden explícita de SIXEL sigue mandando incluso en una terminal Kitty:
	// la bandera no se descarta en silencio.
	if mode, _ := DetectGraphics("sixel", environment(map[string]string{"TERM": "xterm-kitty"})); mode != GraphicsSixel {
		t.Fatal("the explicit sixel flag stopped being obeyed")
	}
	// none no emite gráficos en ninguna terminal.
	if mode, _ := DetectGraphics("none", environment(map[string]string{"TERM": "xterm-kitty"})); mode != GraphicsPlaceholders {
		t.Fatal("-graphics=none stopped being obeyed")
	}
}

// TestEncodeKittyEmitsAPCTransmissionAndCellPlacement comprueba las secuencias
// exactas: APC con a=T, f=32, q=1, la rejilla c,r y ST al final, con el payload
// PNG dentro.
func TestEncodeKittyEmitsAPCTransmissionAndCellPlacement(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	source.Set(0, 0, color.NRGBA{R: 255, A: 255})
	source.Set(1, 0, color.NRGBA{B: 255, A: 255})
	source.Set(0, 1, color.NRGBA{R: 255, A: 255})
	source.Set(1, 1, color.NRGBA{B: 255, A: 255})

	encoded, ok := encodeKitty(source, 1, 1)
	if !ok {
		t.Fatal("encodeKitty refused a 2x2 image")
	}
	if !strings.HasPrefix(encoded.seq, "\x1b_Ga=T,f=32,q=1,c=1,r=1;") {
		t.Fatalf("sequence = %q, want the APC transmission header", encoded.seq)
	}
	if !strings.HasSuffix(encoded.seq, "\x1b\\") {
		t.Fatalf("sequence = %q, want ST at the end", encoded.seq)
	}
	if strings.Contains(encoded.seq, "m=1") {
		t.Fatalf("a small payload was split: %q", encoded.seq)
	}
	payload := strings.TrimSuffix(strings.TrimPrefix(encoded.seq, "\x1b_Ga=T,f=32,q=1,c=1,r=1;"), "\x1b\\")
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatalf("payload is not base64: %v", err)
	}
	if !bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("payload does not start with the PNG signature: %x", raw[:min(len(raw), 8)])
	}
	frame, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("payload does not decode as PNG: %v", err)
	}
	if got := frame.Bounds(); got.Dx() != 2 || got.Dy() != 2 {
		t.Fatalf("payload carries %dx%d, want the 2x2 image", got.Dx(), got.Dy())
	}
	if encoded.width != 2 || encoded.height != 2 {
		t.Fatalf("encoded %dx%d, want the pixel size 2x2", encoded.width, encoded.height)
	}
}

// TestEncodeKittyChunksThePayloadInto4096ByteAPCs fija el troceado del payload:
// cada APC lleva como mucho 4096 bytes base64, los intermedios declaran m=1 y
// cada trozo cierra con ST.
func TestEncodeKittyChunksThePayloadInto4096ByteAPCs(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			source.Set(x, y, color.NRGBA{R: uint8(x * 4), G: uint8(y * 4), B: uint8(x * y), A: 255})
		}
	}
	encoded, ok := encodeKitty(source, 3, 3)
	if !ok {
		t.Fatal("encodeKitty refused a 64x64 image")
	}
	parts := strings.Split(encoded.seq, "\x1b_G")
	if len(parts) < 2 {
		t.Fatalf("sequence = %q, want several APC chunks", encoded.seq[:min(len(encoded.seq), 96)])
	}
	total := 0
	for index, part := range parts[1:] {
		if !strings.HasSuffix(part, "\x1b\\") {
			t.Fatalf("chunk %d does not end with ST: %q", index, part)
		}
		body := strings.TrimSuffix(part, "\x1b\\")
		if index == 0 {
			if !strings.HasPrefix(body, "a=T,f=32,q=1,c=3,r=3;") {
				t.Fatalf("first chunk header = %q, want the transmission header", body)
			}
			body = strings.TrimPrefix(body, "a=T,f=32,q=1,c=3,r=3;")
		} else if !strings.HasPrefix(body, "m=1;") {
			t.Fatalf("continuation chunk %d = %q, want m=1", index, body)
		} else {
			body = strings.TrimPrefix(body, "m=1;")
		}
		if index < len(parts)-2 && !strings.HasSuffix(body, "m=1") {
			t.Fatalf("chunk %d does not declare m=1 for the next one: %q", index, body)
		}
		if index < len(parts)-2 {
			body = strings.TrimSuffix(body, "m=1")
		}
		if len(body) > kittyChunkBase64Bytes {
			t.Fatalf("chunk %d carries %d base64 bytes, over the %d cap", index, len(body), kittyChunkBase64Bytes)
		}
		total += len(body)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.Join(func() []string {
		out := make([]string, 0, len(parts))
		for index, part := range parts[1:] {
			body := strings.TrimSuffix(part, "\x1b\\")
			if index == 0 {
				body = strings.TrimPrefix(body, "a=T,f=32,q=1,c=3,r=3;")
			} else {
				body = strings.TrimPrefix(body, "m=1;")
			}
			body = strings.TrimSuffix(body, "m=1")
			out = append(out, body)
		}
		return out
	}(), ""))
	if err != nil {
		t.Fatalf("the chunks do not join into base64: %v", err)
	}
	if !bytes.HasPrefix(decoded, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("the joined chunks do not carry a PNG")
	}
	if got := strings.Count(encoded.seq, "m=1;"); got != len(parts)-2 {
		t.Fatalf("continuation headers = %d, want one less than the %d chunks", got, len(parts)-1)
	}
}

// TestEncodeKittyRefusesAnEmptyOrOversizedSequence deja la imagen en su marcador
// cuando no hay nada que codificar o la secuencia supera el presupuesto. El tope
// se ejerce con un payload construido, no con una imagen cuya compresión podría
// quedar por debajo y dejar la regla sin probar.
func TestEncodeKittyRefusesAnEmptyOrOversizedSequence(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	if _, ok := encodeKitty(source, 1, 1); !ok {
		t.Fatal("encodeKitty refused a 4x4 image")
	}
	if _, ok := encodeKitty(source, 0, 1); ok {
		t.Fatal("encodeKitty accepted a zero-column placement")
	}
	if _, ok := encodeKitty(image.NewNRGBA(image.Rect(0, 0, 0, 0)), 1, 1); ok {
		t.Fatal("encodeKitty accepted an empty image")
	}
	if _, ok := kittySequence(nil, 1, 1); ok {
		t.Fatal("kittySequence accepted an empty payload")
	}
	// El presupuesto acota la secuencia emitida, no el PNG en crudo: base64 la
	// expande y cada APC añade cabecera. Un payload que cómodamente quepa se
	// acepta; uno cuyos bytes codificados superen el tope se rechaza entero.
	accepted, ok := kittySequence(make([]byte, kittyMaxBytes/2), 1, 1)
	if !ok {
		t.Fatal("kittySequence refused a payload that fits the budget")
	}
	if len(accepted) > kittyMaxBytes {
		t.Fatalf("accepted sequence is %d bytes, above the %d budget", len(accepted), kittyMaxBytes)
	}
	if _, ok := kittySequence(make([]byte, kittyMaxBytes), 1, 1); ok {
		t.Fatal("kittySequence accepted a payload whose sequence exceeds the budget")
	}
}

// TestKittyModeDrawsImagesLikeSixel comprueba el camino por imagen con Kitty:
// mismas celdas que SIXEL, secuencias propias del protocolo y el estado que
// nombra lo que se dibujó.
func TestKittyModeDrawsImagesLikeSixel(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	layout.Images[2] = renderclient.Image{
		Src:           "https://cdn.example/hero.png",
		Box:           renderclient.Box{X: 0, Y: 90, Width: 200, Height: 40},
		BlockedReason: "remote-blocked", InViewport: true,
	}
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.graphics = GraphicsKitty
	loadFrame(t, viewer)
	if !viewer.loaded {
		t.Fatalf("the fixture did not load: %q", viewer.status)
	}
	if got := len(viewer.images); got != 2 {
		t.Fatalf("graphics = %d, want the two available images", got)
	}
	if !strings.Contains(viewer.View(), "▣ 200x40 blocked: remote-blocked") {
		t.Fatalf("the blocked image lost its marker: %q", viewer.View())
	}
	frame := viewer.frame()
	if got := strings.Count(frame, sixelIntroducer); got != 0 {
		t.Fatalf("kitty mode emitted %d sixel sequences", got)
	}
	if got := strings.Count(frame, kittyIntroducer+"a=T"); got != 2 {
		t.Fatalf("kitty frame carries %d image transmissions, want one per image", got)
	}
	// La primera imagen empieza en x=120, y=0: fila 1, columna 23, la misma
	// celda que SIXEL.
	if !strings.Contains(frame, "\x1b[1;23H") {
		t.Fatalf("frame does not place the first image in its cell: %q", frame[:min(len(frame), 200)])
	}
	if !strings.Contains(viewer.statusLine(), "2 kitty") {
		t.Fatalf("the status line does not name the protocol: %q", viewer.statusLine())
	}
	report := strings.Join(viewer.graphicsReport(), "\n")
	if !strings.Contains(report, "kitty") || !strings.Contains(report, `\x1b_Ga=T,f=32,q=1`) {
		t.Fatalf("the report does not name the kitty sequences: %q", report)
	}
	if !strings.Contains(report, "blocked") {
		t.Fatalf("the report does not mention the marker kept for the blocked image: %q", report)
	}
}

// TestKittySequenceFollowsTheSixelScalingRules mantiene la misma regla de
// tamaño: con medidas de celda el destino son las columnas y filas que la caja
// reserva en píxeles de dispositivo, y la colocación c,r reproduce esas celdas.
func TestKittySequenceFollowsTheSixelScalingRules(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	engine.layout, engine.page = layout, page
	engine.imageBytes = imageBytesFor(layout)
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.graphics = GraphicsKitty
	viewer.metrics = cellMetrics{width: 9, height: 18, known: true, source: "TIOCGWINSZ"}
	loadFrame(t, viewer)
	if len(viewer.images) != 2 {
		t.Fatalf("graphics = %d, want the two available images", len(viewer.images))
	}
	// La misma caja de 40x10 px CSS reserva 7 columnas y una fila: 63x18 px de
	// dispositivo con la celda de 9x18, y la colocación pide 7x1 celdas.
	sixelViewer, _ := bytesModel(t, cellMetrics{width: 9, height: 18, known: true, source: "TIOCGWINSZ"})
	if viewer.images[1].width != sixelViewer.images[1].width || viewer.images[1].height != sixelViewer.images[1].height {
		t.Fatalf("kitty target %dx%d differs from the sixel target %dx%d",
			viewer.images[1].width, viewer.images[1].height,
			sixelViewer.images[1].width, sixelViewer.images[1].height)
	}
	seq := viewer.images[1].seq
	if !strings.Contains(seq, "c=7,r=1") {
		t.Fatalf("the kitty placement does not ask for the 7x1 cell grid: %q", seq[:min(len(seq), 80)])
	}
}

// TestKittyFrameDeletesPlacedGraphicsBeforeRepainting es la garantía de limpieza
// del protocolo: el borrado propio de Kitty va antes de cualquier gráfico nuevo
// y el borrado de pantalla sigue abriendo el frame.
func TestKittyFrameDeletesPlacedGraphicsBeforeRepainting(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.graphics = GraphicsKitty
	loadFrame(t, viewer)
	if len(viewer.images) == 0 {
		t.Fatal("the loaded layout carries no kitty graphics")
	}
	frame := viewer.frame()
	clear := strings.Index(frame, clearScreen)
	deleted := strings.Index(frame, kittyDeleteAll)
	first := strings.Index(frame, kittyIntroducer+"a=T")
	if clear != 0 || deleted < 0 || first < 0 || !(clear < deleted && deleted < first) {
		t.Fatalf("frame order is clear=%d delete=%d kitty=%d", clear, deleted, first)
	}
}

// TestKittyCleanupOnScrollResizeReloadAndQuit cierra las tres vías de residuo:
// desplazar, redimensionar y salir dejan la terminal sin gráficos y cada frame
// borra los gráficos colocados antes de repintar.
func TestKittyCleanupOnScrollResizeReloadAndQuit(t *testing.T) {
	// Quit.
	engine := &fakeEngine{}
	viewer := kittyModel(t, engine)
	var out bytes.Buffer
	viewer.out = &out
	out.Reset()
	_, cmd := viewer.Update(teaKeyQuit())
	runCmd(t, cmd)
	written := out.String()
	if !strings.HasPrefix(written, clearScreen) {
		t.Fatalf("quit wrote %q, want the screen cleared first", written[:min(len(written), 24)])
	}
	if !strings.Contains(written, kittyDeleteAll) {
		t.Fatalf("quit did not delete the placed graphics: %q", written)
	}
	if strings.Contains(written, kittyIntroducer+"a=T") {
		t.Fatalf("quit repainted a graphic: %q", written)
	}

	// Resize: los gráficos se descartan en el acto y el frame no lleva ninguno.
	engine = &fakeEngine{}
	viewer = kittyModel(t, engine)
	viewer.out = &out
	out.Reset()
	viewer.Update(tea.WindowSizeMsg{Width: 50, Height: 14})
	if got := len(viewer.images); got != 0 {
		t.Fatalf("graphics = %d across a resize, want none until the new layout", got)
	}
	written = out.String()
	if !strings.Contains(written, kittyDeleteAll) {
		t.Fatalf("the resize frame did not delete the placed graphics: %q", written)
	}
	if strings.Contains(written, kittyIntroducer+"a=T") {
		t.Fatalf("the resize frame repainted a graphic: %q", written)
	}

	// Reload: R sustituye los gráficos del documento anterior por los del nuevo;
	// cada frame empieza con el borrado del protocolo, así que en pantalla no
	// quedan los píxeles del documento anterior.
	engine = &fakeEngine{}
	viewer = kittyModel(t, engine)
	if len(viewer.images) == 0 {
		t.Fatal("the loaded fixture carries no graphics")
	}
	_, cmd = viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	for _, msg := range runCmd(t, cmd) {
		viewer.Update(msg)
	}
	if len(viewer.images) != 2 {
		t.Fatalf("graphics = %d after the reload, want the two images", len(viewer.images))
	}
	frame := viewer.frame()
	clear := strings.Index(frame, clearScreen)
	deleted := strings.Index(frame, kittyDeleteAll)
	first := strings.Index(frame, kittyIntroducer+"a=T")
	if clear != 0 || deleted < 0 || first < 0 || !(clear < deleted && deleted < first) {
		t.Fatalf("reload frame order is clear=%d delete=%d kitty=%d", clear, deleted, first)
	}

	// Scroll: el frame tras el desplazamiento borra antes de repintar y lleva
	// un gráfico por imagen.
	engine = &fakeEngine{}
	viewer = kittyModel(t, engine)
	viewer.out = &out
	out.Reset()
	viewer.paint()
	out.Reset()
	_, cmd = viewer.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	for _, msg := range runCmd(t, cmd) {
		viewer.Update(msg)
	}
	written = out.String()
	clear = strings.Index(written, clearScreen)
	deleted = strings.Index(written, kittyDeleteAll)
	first = strings.Index(written, kittyIntroducer+"a=T")
	if clear < 0 || deleted < 0 || first < 0 || !(clear < deleted && deleted < first) {
		t.Fatalf("scroll frame order is clear=%d delete=%d kitty=%d", clear, deleted, first)
	}
	if got := strings.Count(written, kittyIntroducer+"a=T"); got != 2 {
		t.Fatalf("the scroll frame carries %d graphics, want 2", got)
	}
}

// TestVisualKittyModeDrawsOneViewportRaster aplica el protocolo al modo visual:
// el viewport entero como un único APC de Kitty y ninguna secuencia SIXEL.
func TestVisualKittyModeDrawsOneViewportRaster(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.mode = ModeVisual
	viewer.graphics = GraphicsKitty
	loadFrame(t, viewer)
	if !viewer.loaded || viewer.raster == nil {
		t.Fatalf("visual mode did not build a kitty raster: %q", viewer.visualNote)
	}
	if engine.renders != 1 || engine.imageCalls != 0 {
		t.Fatalf("renders = %d, get_images = %d, want one render and no per-image payload", engine.renders, engine.imageCalls)
	}
	frame := viewer.frame()
	if got := strings.Count(frame, sixelIntroducer); got != 0 {
		t.Fatalf("kitty visual mode emitted %d sixel sequences", got)
	}
	if got := strings.Count(frame, kittyIntroducer+"a=T"); got != 1 {
		t.Fatalf("kitty visual frame carries %d rasters, want one whole viewport", got)
	}
	if !strings.Contains(frame, "\x1b[1;1H") {
		t.Fatalf("the raster is not placed at the origin: %q", frame[:min(len(frame), 96)])
	}
	// El tamaño sigue la misma regla que SIXEL: a 40x12 celdas sin medidas de
	// celda, el raster sale del mismo escalado.
	sixelEngine := &fakeEngine{}
	sixelEngine.layout, sixelEngine.page = layout, page
	sixelViewer := newTestModel(t, sixelEngine, "fixtures/fake.html")
	sixelViewer.mode = ModeVisual
	sixelViewer.graphics = GraphicsSixel
	loadFrame(t, sixelViewer)
	if viewer.raster.width != sixelViewer.raster.width || viewer.raster.height != sixelViewer.raster.height {
		t.Fatalf("kitty raster %dx%d differs from the sixel raster %dx%d",
			viewer.raster.width, viewer.raster.height, sixelViewer.raster.width, sixelViewer.raster.height)
	}
	if !strings.Contains(viewer.statusLine(), "visual raster") {
		t.Fatalf("the status line does not name the raster: %q", viewer.statusLine())
	}
}

// TestVisualKittyModeStillDegradesWithoutSupport mantiene la cadena completa:
// sin soporte declarado el modo visual no emite nada de Kitty ni de SIXEL y
// vuelve al texto híbrido diciéndolo.
func TestVisualKittyModeStillDegradesWithoutSupport(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	engine.layout, engine.page = layout, page
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.mode = ModeVisual
	viewer.graphics = GraphicsPlaceholders
	loadFrame(t, viewer)
	if viewer.raster != nil {
		t.Fatal("visual mode built a raster without support")
	}
	if engine.renders != 0 {
		t.Fatalf("renders = %d without support", engine.renders)
	}
	frame := viewer.frame()
	if strings.Contains(frame, sixelIntroducer) || strings.Contains(frame, kittyIntroducer) {
		t.Fatal("a graphics sequence was emitted without support")
	}
	if !strings.Contains(viewer.View(), "Hola") {
		t.Fatalf("the fallback did not show the message as native text: %q", viewer.View())
	}
}

// TestKittyRefusalKeepsPlaceholders cierra la regla del visor: en una terminal
// que no declara Kitty no se envía ni un byte de Kitty, incluso con la bandera
// forzada; el dibujo retrocede a marcadores.
func TestKittyRefusalKeepsPlaceholders(t *testing.T) {
	mode, note := DetectGraphics("kitty", environment(map[string]string{"TERM": "xterm-256color"}))
	if mode != GraphicsPlaceholders {
		t.Fatalf("mode = %v, want placeholders (note %q)", mode, note)
	}
	if note == "" {
		t.Fatal("the refusal did not explain itself")
	}
}

// kittyModel devuelve un modelo híbrido con Kitty activo y dos imágenes
// disponibles, ya cargado.
func kittyModel(t *testing.T, engine *fakeEngine) *Model {
	t.Helper()
	layout, page := fixtureLayout()
	layout.Images[2] = renderclient.Image{
		Src:           "https://cdn.example/hero.png",
		Box:           renderclient.Box{X: 0, Y: 90, Width: 200, Height: 40},
		BlockedReason: "remote-blocked", InViewport: true,
	}
	engine.layout, engine.page = layout, page
	engine.imageBytes = imageBytesFor(layout)
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.graphics = GraphicsKitty
	loadFrame(t, viewer)
	return viewer
}

// teaKeyQuit es la pulsación de salida, compartida por las pruebas de limpieza.
func teaKeyQuit() tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")}
}
