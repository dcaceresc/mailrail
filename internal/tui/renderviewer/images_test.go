package renderviewer

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mailrail/internal/renderclient"
)

// errNoPerImageBytes es lo que responde un motor que no puede enviar bytes por
// imagen: exactamente el caso que debe ejercer el respaldo.
var errNoPerImageBytes = errors.New("the fake renderer sends no per-image bytes")

// imageBytesFor imita la respuesta de get_images con bytes: una copia de cada
// caja dibujable con sus píxeles codificados y validados. Es lo que el motor real
// envía por el canal binario.
func imageBytesFor(layout renderclient.Layout) []renderclient.Image {
	served := make([]renderclient.Image, 0, len(layout.ReportableImages()))
	for _, image := range layout.ReportableImages() {
		if !drawableImage(image) {
			continue
		}
		payload := syntheticPNG(8, 4)
		clone := image
		clone.Data = &renderclient.ImageData{
			Encoding:  "binary-frame",
			MediaType: "image/png",
			Bytes:     len(payload),
			Width:     8,
			Height:    4,
		}
		clone.Payload = payload
		served = append(served, clone)
	}
	return served
}

// bytesModel devuelve un modelo cargado cuyas imágenes llegan con bytes por
// imagen, con el tamaño de celda indicado.
func bytesModel(t *testing.T, metrics cellMetrics) (*Model, *fakeEngine) {
	t.Helper()
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	// La tercera caja del fixture no tiene área: se sustituye por una bloqueada
	// que sí reserva espacio, que es la que debe conservar su marcador.
	layout.Images[2] = renderclient.Image{
		Src:           "https://cdn.example/hero.png",
		Box:           renderclient.Box{X: 0, Y: 90, Width: 200, Height: 40},
		BlockedReason: "remote-blocked", InViewport: true,
	}
	engine.layout, engine.page = layout, page
	engine.imageBytes = imageBytesFor(layout)
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.graphics = GraphicsSixel
	viewer.metrics = metrics
	loadFrame(t, viewer)
	return viewer, engine
}

// TestImagesAreDrawnFromThePerImageBytes cierra el primer hueco: el visor dibuja
// desde los bytes de cada imagen y no vuelve a pintar el viewport.
func TestImagesAreDrawnFromThePerImageBytes(t *testing.T) {
	viewer, engine := bytesModel(t, cellMetrics{width: 9, height: 18, known: true, source: "TIOCGWINSZ"})
	if !viewer.loaded {
		t.Fatalf("the fixture did not load: %q", viewer.status)
	}
	if engine.imageCalls != 1 {
		t.Fatalf("get_images calls = %d, want one", engine.imageCalls)
	}
	if engine.renders != 0 {
		t.Fatalf("renders = %d, want none: the viewport must not be re-rendered to crop", engine.renders)
	}
	if got := len(viewer.images); got != 2 {
		t.Fatalf("graphics = %d, want the two available images", got)
	}
	if viewer.imageSourcePath != "per-image bytes" {
		t.Fatalf("drawing path = %q, want the per-image bytes", viewer.imageSourcePath)
	}
	if !strings.Contains(viewer.statusLine(), "per-image bytes") {
		t.Fatalf("the status line does not say which path drew the images: %q", viewer.statusLine())
	}
	if strings.Contains(viewer.View(), "▣ 130x50") {
		t.Fatalf("a drawn image still drew its placeholder: %q", viewer.View())
	}
	// El informe de -snapshot nombra los píxeles del payload y el tamaño final.
	report := strings.Join(viewer.graphicsReport(), "\n")
	if !strings.Contains(report, "payload 8x4 px scaled to") {
		t.Fatalf("the report does not name the payload and its drawn size: %q", report)
	}
	if !strings.Contains(report, "blocked") {
		t.Fatalf("the report does not mention the marker kept for the blocked image: %q", report)
	}
}

// TestScalingUsesTheReportedCellSize escala la imagen a las celdas que reserva su
// caja, con los píxeles reales de la celda.
func TestScalingUsesTheReportedCellSize(t *testing.T) {
	metrics := cellMetrics{width: 9, height: 18, known: true, source: "TIOCGWINSZ"}
	// 40 px CSS de caja son 7 columnas y 10 px son una fila: la imagen ocupa
	// 7x9=63 px de ancho y 1x18=18 px de alto.
	width, height := imageTargetSize(renderclient.Box{X: 0, Y: 0, Width: 40, Height: 10}, metrics, 1000, 1000)
	if width != 63 || height != 18 {
		t.Fatalf("target = %dx%d, want 63x18 from the 9x18 px cell", width, height)
	}
	viewer, _ := bytesModel(t, metrics)
	if got := viewer.images[1]; got.width != 63 || got.height != 18 {
		t.Fatalf("second image encoded %dx%d, want 63x18", got.width, got.height)
	}
	if !strings.Contains(viewer.statusLine(), "cell 9.0x18.0 px") {
		t.Fatalf("the status line does not name the measured cell: %q", viewer.statusLine())
	}
}

// TestMissingCellMetricsFallBackToOneToOne cierra el segundo hueco sin adivinar:
// sin medidas del terminal la imagen se queda en sus píxeles CSS y la línea de
// estado lo dice.
func TestMissingCellMetricsFallBackToOneToOne(t *testing.T) {
	unknown := cellMetrics{}
	if note := unknown.note(); !strings.Contains(note, "1:1") {
		t.Fatalf("note = %q, want the 1:1 fallback named", note)
	}
	// 7 columnas de 5,5 px y una fila de 22 px.
	width, height := imageTargetSize(renderclient.Box{X: 0, Y: 0, Width: 40, Height: 10}, unknown, 1000, 1000)
	if width != 39 || height != 22 {
		t.Fatalf("target = %dx%d, want the 39x22 of the 1:1 fallback", width, height)
	}
	viewer, _ := bytesModel(t, unknown)
	if got := viewer.images[1]; got.width != 39 || got.height != 22 {
		t.Fatalf("second image encoded %dx%d, want 39x22 without cell metrics", got.width, got.height)
	}
	if !strings.Contains(viewer.statusLine(), "no cell metrics: 1:1 css px") {
		t.Fatalf("the status line does not announce the 1:1 fallback: %q", viewer.statusLine())
	}
}

// TestImageTargetSizeClampsToTheAvailableSpace mantiene el gráfico dentro del
// terminal: una caja más ancha que las columnas que quedan se recorta en
// proporción, no se dibuja fuera de la pantalla.
func TestImageTargetSizeClampsToTheAvailableSpace(t *testing.T) {
	metrics := cellMetrics{width: 9, height: 18, known: true}
	// La caja reserva 73 columnas y 9 filas (657x162 px de dispositivo). Con 90
	// columnas de ancho disponible el alto se reduce en la misma proporción; con
	// 36 px de alto disponible es el ancho el que cede.
	width, height := imageTargetSize(renderclient.Box{X: 0, Y: 0, Width: 400, Height: 200}, metrics, 90, 1000)
	if width != 90 || height != 22 {
		t.Fatalf("target = %dx%d, want 90x22 clamped by width", width, height)
	}
	width, height = imageTargetSize(renderclient.Box{X: 0, Y: 0, Width: 400, Height: 200}, metrics, 1000, 36)
	if width != 146 || height != 36 {
		t.Fatalf("target = %dx%d, want 146x36 clamped by height", width, height)
	}
}

// TestImageViewportFallbackIsExplicit mantiene el camino anterior como respaldo
// anunciado: sin bytes por imagen se pide el render del viewport y la línea de
// estado dice que se usó ese camino.
func TestImageViewportFallbackIsExplicit(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	layout.Images[2] = renderclient.Image{
		Src:           "https://cdn.example/hero.png",
		Box:           renderclient.Box{X: 0, Y: 90, Width: 200, Height: 40},
		BlockedReason: "remote-blocked", InViewport: true,
	}
	engine.layout, engine.page = layout, page
	// El motor no puede dar bytes por imagen: el visor recurre al frame del
	// viewport, que es lo que hacía antes de esta rebanada.
	engine.imagesErr = errNoPerImageBytes
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.graphics = GraphicsSixel
	viewer.metrics = cellMetrics{}
	loadFrame(t, viewer)
	if engine.renders != 1 {
		t.Fatalf("renders = %d, want the viewport fallback to paint once", engine.renders)
	}
	if viewer.imageSourcePath != "viewport render" {
		t.Fatalf("drawing path = %q, want the viewport fallback", viewer.imageSourcePath)
	}
	if !strings.Contains(viewer.statusLine(), "viewport render") {
		t.Fatalf("the status line does not announce the fallback: %q", viewer.statusLine())
	}
	if !strings.Contains(viewer.graphicsErr, "per-image bytes unavailable") {
		t.Fatalf("the report does not say why the fallback ran: %q", viewer.graphicsErr)
	}
}

// TestImageSourceBytesNeverFallsBack obedece la elección explícita: con
// -image-source=bytes un motor sin bytes deja los marcadores en vez de pedir un
// render entero.
func TestImageSourceBytesNeverFallsBack(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	engine.layout, engine.page = layout, page
	engine.imagesErr = errNoPerImageBytes
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.graphics = GraphicsSixel
	viewer.ImageSource = ImageSourceBytes
	loadFrame(t, viewer)
	if engine.renders != 0 {
		t.Fatalf("renders = %d, want no viewport render with -image-source=bytes", engine.renders)
	}
	if len(viewer.images) != 0 {
		t.Fatalf("graphics = %d, want none without per-image bytes", len(viewer.images))
	}
	if !strings.Contains(viewer.statusLine(), "no per-image bytes") {
		t.Fatalf("the status line does not explain the missing bytes: %q", viewer.statusLine())
	}
}

// TestAnUndecodablePayloadKeepsTheMarker defiende al visor de un payload que pasó
// la validación del cliente pero que su decodificador rechaza: la caja conserva
// su marcador y la línea de estado dice por qué.
func TestAnUndecodablePayloadKeepsTheMarker(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	engine.layout, engine.page = layout, page
	served := imageBytesFor(layout)
	served[0].Payload = []byte("\x89PNG\r\n\x1a\nnot really a png")
	engine.imageBytes = served
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	viewer.graphics = GraphicsSixel
	viewer.ImageSource = ImageSourceBytes
	loadFrame(t, viewer)
	if len(viewer.images) != 1 {
		t.Fatalf("graphics = %d, want only the image that decoded", len(viewer.images))
	}
	if !strings.Contains(viewer.graphicsErr, "do not decode") {
		t.Fatalf("the status line does not explain the refused payload: %q", viewer.graphicsErr)
	}
	if !strings.Contains(viewer.View(), "▣ 130x50") {
		t.Fatalf("the refused image lost its marker: %q", viewer.View())
	}
}

// TestParseImageSourceRejectsAnUnknownValue deja el camino de dibujo como una
// elección cerrada en la bandera.
func TestParseImageSourceRejectsAnUnknownValue(t *testing.T) {
	for value, want := range map[string]ImageSource{
		"auto":     ImageSourceAuto,
		"bytes":    ImageSourceBytes,
		"viewport": ImageSourceViewport,
	} {
		got, err := ParseImageSource(value)
		if err != nil || got != want {
			t.Fatalf("ParseImageSource(%q) = %v, %v", value, got, err)
		}
	}
	if _, err := ParseImageSource("everything"); err == nil {
		t.Fatal("an unknown image source was accepted")
	}
}

// TestPrepareGraphicsKeepsTheViewportFallbackWorking comprueba que el respaldo
// sigue recortando del frame del viewport, que es el contrato anterior.
func TestPrepareGraphicsKeepsTheViewportFallbackWorking(t *testing.T) {
	engine := &fakeEngine{}
	layout, page := fixtureLayout()
	layout.Images[2] = renderclient.Image{
		Src:           "https://cdn.example/hero.png",
		Box:           renderclient.Box{X: 0, Y: 90, Width: 200, Height: 40},
		BlockedReason: "remote-blocked", InViewport: true,
	}
	engine.layout, engine.page = layout, page
	engine.imagesErr = errNoPerImageBytes
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	plan := prepareGraphics(context.Background(), engine, layout, viewer.viewport(), viewer.width, viewer.contentRows(), GraphicsSixel, ImageSourceViewport, cellMetrics{})
	if plan.path != "viewport render" {
		t.Fatalf("path = %q, want the viewport render", plan.path)
	}
	if len(plan.images) != 2 {
		t.Fatalf("graphics = %d, want the two available images", len(plan.images))
	}
	if !strings.Contains(plan.images[0].seq, sixelIntroducer) {
		t.Fatal("the fallback did not encode a sixel block")
	}
}
