package renderviewer

import (
	"context"
	"fmt"
	"image"
	"math"
	"strings"

	"mailrail/internal/renderclient"
)

// GraphicsMode es lo que el visor hace con las cajas de imagen que informa la
// geometría.
type GraphicsMode int

const (
	// GraphicsPlaceholders dibuja una caja etiquetada con el tamaño, el origen o
	// el motivo de bloqueo. Es el modo de una terminal sin gráficos.
	GraphicsPlaceholders GraphicsMode = iota
	// GraphicsSixel dibuja los píxeles de cada imagen con SIXEL.
	GraphicsSixel
	// GraphicsKitty dibuja los píxeles de cada imagen con el protocolo de
	// gráficos de Kitty: bytes PNG por APC y colocación por rejilla de celdas.
	GraphicsKitty
)

// Valores de la bandera -graphics.
const (
	GraphicsAuto      = "auto"
	GraphicsFlagSixel = "sixel"
	GraphicsFlagKitty = "kitty"
	GraphicsFlagNone  = "none"
)

// graphicsName nombra el protocolo en la línea de estado y en el informe de
// -snapshot. Un modo sin píxeles no recibe nombre: no se dibujó nada.
func graphicsName(mode GraphicsMode) string {
	switch mode {
	case GraphicsSixel:
		return "sixel"
	case GraphicsKitty:
		return "kitty"
	}
	return ""
}

// sequenceBudget es el tope de bytes de una secuencia del protocolo elegido.
func sequenceBudget(mode GraphicsMode) int {
	if mode == GraphicsKitty {
		return kittyMaxBytes
	}
	return sixelMaxBytes
}

// encodedGraphic es la secuencia y el tamaño en píxeles de dispositivo que
// declara, en el protocolo que la produjo.
type encodedGraphic struct {
	seq           string
	width, height int
}

// encodeGraphic convierte la imagen ya escalada en la secuencia del protocolo
// elegido. Para SIXEL las dimensiones salen del muestreo; para Kitty el PNG
// lleva el tamaño completo del destino y la colocación c,r las celdas.
func encodeGraphic(mode GraphicsMode, scaled image.Image, metrics cellMetrics) (encodedGraphic, bool) {
	bounds := scaled.Bounds()
	switch mode {
	case GraphicsSixel:
		encoded, ok := encodeSixel(scaled, bounds)
		return encodedGraphic{seq: encoded.seq, width: encoded.width, height: encoded.height}, ok
	case GraphicsKitty:
		cols := int(math.Round(float64(bounds.Dx()) / metrics.cellWidth()))
		rows := int(math.Round(float64(bounds.Dy()) / metrics.cellHeight()))
		if cols < 1 {
			cols = 1
		}
		if rows < 1 {
			rows = 1
		}
		encoded, ok := encodeKitty(scaled, cols, rows)
		return encodedGraphic{seq: encoded.seq, width: bounds.Dx(), height: bounds.Dy()}, ok
	}
	return encodedGraphic{}, false
}

// cropImage copia la zona indicada del frame a una imagen nueva. El recorte del
// viewport es el camino de respaldo; Kitty necesita los píxeles sueltos para
// reencodearlos como PNG.
func cropImage(source image.Image, rect image.Rectangle) image.Image {
	target := image.NewNRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	for row := 0; row < rect.Dy(); row++ {
		for col := 0; col < rect.Dx(); col++ {
			target.Set(col, row, source.At(rect.Min.X+col, rect.Min.Y+row))
		}
	}
	return target
}

// ImageSource es de dónde salen los píxeles de cada imagen.
type ImageSource int

const (
	// ImageSourceAuto pide los bytes por imagen y, si el motor no los da, recurre
	// al frame del viewport. Es el valor por defecto.
	ImageSourceAuto ImageSource = iota
	// ImageSourceBytes solo usa los bytes por imagen: si no llegan, la imagen
	// conserva su marcador en vez de pedir un render entero.
	ImageSourceBytes
	// ImageSourceViewport fuerza el camino anterior: render del viewport y
	// recorte de cada caja.
	ImageSourceViewport
)

// Valores de la bandera -image-source.
const (
	ImageSourceAutoFlag     = "auto"
	ImageSourceBytesFlag    = "bytes"
	ImageSourceViewportFlag = "viewport"
)

// ParseImageSource lee la bandera y rechaza cualquier otro valor: el camino de
// dibujo es una elección explícita, no una cadena libre.
func ParseImageSource(value string) (ImageSource, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case ImageSourceAutoFlag:
		return ImageSourceAuto, nil
	case ImageSourceBytesFlag:
		return ImageSourceBytes, nil
	case ImageSourceViewportFlag:
		return ImageSourceViewport, nil
	}
	return ImageSourceAuto, fmt.Errorf("image source %q: use auto, bytes or viewport", value)
}

// Secuencias que el visor escribe alrededor de los gráficos. Son las únicas que
// no salen de la geometría del mensaje.
const (
	// clearScreen borra la pantalla y deja el cursor en el origen. Se escribe al
	// principio de cada frame: es lo que impide que queden píxeles de un frame
	// anterior al desplazar, redimensionar o cambiar de mensaje.
	clearScreen = "\x1b[2J"
	// cursorHome coloca el cursor en la celda superior izquierda. El cursor de la
	// terminal lo oculta y lo restaura el renderizador de Bubble Tea.
	cursorHome = "\x1b[H"
)

// cursorTo coloca el cursor en una celda, con filas y columnas base cero.
func cursorTo(row, col int) string {
	if row < 0 {
		row = 0
	}
	if col < 0 {
		col = 0
	}
	return fmt.Sprintf("\x1b[%d;%dH", row+1, col+1)
}

// DetectGraphics decide qué protocolo de gráficos se puede usar. Sin bandera
// explícita solo se aceptan terminales que anuncian el soporte en el entorno:
// mandar un gráfico a una terminal que no lo consume deja basura o texto. La
// orden explícita de SIXEL se obedece sin entorno; la de Kitty exige que el
// entorno la declare y retrocede a SIXEL cuando lo anuncian, y a marcadores
// cuando no.
func DetectGraphics(requested string, getenv func(string) string) (GraphicsMode, string) {
	switch strings.ToLower(strings.TrimSpace(requested)) {
	case GraphicsFlagSixel:
		return GraphicsSixel, "sixel (forced by -graphics=sixel)"
	case GraphicsFlagKitty:
		if reason := kittyEnvironment(getenv); reason != "" {
			return GraphicsKitty, "kitty (forced by -graphics=kitty)"
		}
		if reason := sixelEnvironment(getenv); reason != "" {
			return GraphicsSixel, "sixel (-graphics=kitty refused: the terminal does not declare kitty; " + reason + ")"
		}
		return GraphicsPlaceholders, "placeholders (-graphics=kitty refused: no graphics support detected)"
	case GraphicsFlagNone:
		return GraphicsPlaceholders, "placeholders (-graphics=none)"
	}
	if reason := kittyEnvironment(getenv); reason != "" {
		return GraphicsKitty, "kitty (" + reason + ")"
	}
	if reason := sixelEnvironment(getenv); reason != "" {
		return GraphicsSixel, "sixel (" + reason + ")"
	}
	return GraphicsPlaceholders, "placeholders (no graphics support detected)"
}

// kittyEnvironment devuelve el motivo por el que el entorno anuncia el protocolo
// de Kitty, o la cadena vacía. Como sixelEnvironment, es detección por
// capacidad declarada, no una prueba de la terminal.
func kittyEnvironment(getenv func(string) string) string {
	term := strings.ToLower(strings.TrimSpace(getenv("TERM")))
	if term != "" && strings.Contains(term, "kitty") {
		return "TERM=" + term
	}
	if strings.EqualFold(strings.TrimSpace(getenv("TERM_PROGRAM")), "kitty") {
		return "TERM_PROGRAM=" + getenv("TERM_PROGRAM")
	}
	if strings.TrimSpace(getenv("KITTY_WINDOW_ID")) != "" {
		return "KITTY_WINDOW_ID=" + strings.TrimSpace(getenv("KITTY_WINDOW_ID"))
	}
	return ""
}

// sixelEnvironment devuelve el motivo por el que el entorno anuncia SIXEL, o la
// cadena vacía. La lista es deliberadamente corta y conocida: es una detección
// por capacidad declarada, no una prueba de la terminal.
func sixelEnvironment(getenv func(string) string) string {
	term := strings.ToLower(strings.TrimSpace(getenv("TERM")))
	if term != "" {
		if strings.Contains(term, "sixel") {
			return "TERM=" + term
		}
		for _, name := range []string{"foot", "mlterm", "yaft", "mintty"} {
			if term == name || strings.HasPrefix(term, name+"-") {
				return "TERM=" + term
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(getenv("TERM_PROGRAM"))) {
	case "wezterm":
		return "TERM_PROGRAM=" + getenv("TERM_PROGRAM")
	}
	// Windows Terminal declara SIXEL con WT_SESSION, que solo pone una ventana
	// suya. WT_PROFILE_ID o TERM_PROGRAM son contexto y no bastan: una variable
	// desconocida nunca enciende los gráficos.
	if session := strings.TrimSpace(getenv("WT_SESSION")); session != "" {
		return "WT_SESSION=" + session
	}
	return ""
}

// imageGraphic es una imagen ya convertida en secuencia, colocada en su celda.
type imageGraphic struct {
	// row y col son la celda base cero donde empieza el gráfico.
	row, col int
	// width y height son los píxeles que codifica la secuencia.
	width, height int
	// naturalWidth y naturalHeight son los píxeles del payload antes de
	// escalarlo. Cero cuando los píxeles vienen de un recorte del viewport, que no
	// se escala.
	naturalWidth, naturalHeight int
	// seq es la secuencia SIXEL completa, de DCS a ST.
	seq string
	// image es la caja de la geometría que originó el gráfico.
	image renderclient.Image
	// reportIndex es la posición de la imagen en layout.ReportableImages().
	reportIndex int
}

// graphicsPlan es el resultado de preparar los gráficos de una maquetación: las
// secuencias, de dónde salieron los píxeles y qué regla de tamaño se aplicó.
type graphicsPlan struct {
	images []imageGraphic
	// note explica por qué faltan gráficos o por qué se usó el respaldo.
	note string
	// path nombra el camino de dibujo: "per-image bytes" o "viewport render".
	path string
	// scale describe el tamaño de celda aplicado o su ausencia.
	scale string
}

// prepareGraphics convierte las cajas de imagen visibles en secuencias SIXEL.
//
// Camino normal: `get_images` envía los bytes codificados de cada imagen, el
// cliente ya validó firma, cabecera, tipo, tamaño y digest, y el visor los
// decodifica y los escala a la caja con el tamaño real de celda del terminal. No
// se vuelve a pintar el viewport para recortar cada imagen.
//
// Respaldo explícito: un render del viewport del que se recorta cada caja. Es el
// comportamiento anterior y solo se usa cuando el motor no puede dar los bytes (o
// cuando -image-source=viewport lo pide). El plan dice cuál se usó.
//
// Un fallo aquí nunca deja el mensaje sin dibujar: se vuelve a las cajas
// etiquetadas.
func prepareGraphics(ctx context.Context, engine Engine, layout renderclient.Layout, viewport renderclient.Viewport, cols, rows int, mode GraphicsMode, source ImageSource, metrics cellMetrics) graphicsPlan {
	if mode == GraphicsPlaceholders {
		return graphicsPlan{}
	}
	wanted := 0
	for _, image := range layout.ReportableImages() {
		if drawableImage(image) {
			wanted++
		}
	}
	if wanted == 0 {
		return graphicsPlan{}
	}
	scale := metrics.note()
	switch source {
	case ImageSourceViewport:
		plan := prepareFromViewport(ctx, engine, layout, viewport, cols, rows, mode)
		plan.scale = scale
		return plan
	case ImageSourceBytes:
		plan := prepareFromBytes(ctx, engine, layout, cols, rows, mode, metrics)
		plan.scale = scale
		return plan
	default:
		plan := prepareFromBytes(ctx, engine, layout, cols, rows, mode, metrics)
		if len(plan.images) > 0 {
			plan.scale = scale
			return plan
		}
		reason := plan.note
		plan = prepareFromViewport(ctx, engine, layout, viewport, cols, rows, mode)
		plan.scale = scale
		if reason != "" {
			if plan.note != "" {
				plan.note += "; "
			}
			plan.note += "per-image bytes unavailable: " + reason
		}
		return plan
	}
}

// prepareFromBytes dibuja desde los bytes que `get_images` envía por imagen.
func prepareFromBytes(ctx context.Context, engine Engine, layout renderclient.Layout, cols, rows int, mode GraphicsMode, metrics cellMetrics) graphicsPlan {
	plan := graphicsPlan{path: "per-image bytes"}
	served, err := engine.Images(ctx, layout.DocumentID)
	if err != nil {
		plan.path = ""
		plan.note = statusForError(err)
		return plan
	}
	payloads := make(map[string][]byte, len(served))
	for _, image := range served {
		if len(image.Payload) == 0 {
			continue
		}
		payloads[imageKey(image)] = image.Payload
	}
	if len(payloads) == 0 {
		plan.path = ""
		plan.note = "the renderer reported no per-image bytes"
		return plan
	}
	reportable := layout.ReportableImages()
	graphics := make([]imageGraphic, 0, len(reportable))
	refused := 0
	for index, image := range reportable {
		if !drawableImage(image) {
			continue
		}
		payload, ok := payloads[imageKey(image)]
		if !ok {
			continue
		}
		row, col, ok := graphicCell(image, cols, rows)
		if !ok {
			continue
		}
		decoded, err := decodeImage(payload)
		if err != nil {
			plan.note = err.Error()
			continue
		}
		bounds := decoded.Bounds()
		maxWidth := int(math.Floor(float64(cols-col) * metrics.cellWidth()))
		maxHeight := int(math.Floor(float64(rows-row)*metrics.cellHeight() - metrics.pxPerRow(sixelBottomMarginPX)))
		if maxWidth <= 0 || maxHeight <= 0 {
			// Sin espacio visible no se dibuja: un gráfico fuera de la pantalla
			// desplazaría el terminal.
			continue
		}
		width, height := imageTargetSize(image.Box, metrics, maxWidth, maxHeight)
		scaled := scaleImage(decoded, width, height)
		encoded, ok := encodeGraphic(mode, scaled, metrics)
		if !ok {
			refused++
			continue
		}
		graphics = append(graphics, imageGraphic{
			row:           row,
			col:           col,
			width:         encoded.width,
			height:        encoded.height,
			naturalWidth:  bounds.Dx(),
			naturalHeight: bounds.Dy(),
			seq:           encoded.seq,
			image:         image,
			reportIndex:   index,
		})
	}
	plan.images = graphics
	if refused > 0 {
		plan.note = fmt.Sprintf("%d image(s) exceed the %d KiB sequence budget", refused, sequenceBudget(mode)/1024)
	}
	return plan
}

// prepareFromViewport es el camino anterior: pinta el viewport y recorta de ese
// PNG la zona de cada caja. Se conserva como respaldo explícito.
func prepareFromViewport(ctx context.Context, engine Engine, layout renderclient.Layout, viewport renderclient.Viewport, cols, rows int, mode GraphicsMode) graphicsPlan {
	plan := graphicsPlan{path: "viewport render"}
	reportable := layout.ReportableImages()
	rendered, err := engine.Render(ctx, layout.DocumentID, viewport, layout.Scroll.Applied)
	if err != nil {
		plan.path = ""
		plan.note = statusForError(err)
		return plan
	}
	frame, err := decodePNG(rendered.PNG)
	if err != nil {
		plan.path = ""
		plan.note = err.Error()
		return plan
	}
	bounds := frame.Bounds()
	if bounds.Dx() != viewport.Width || bounds.Dy() != viewport.Height {
		plan.path = ""
		plan.note = fmt.Sprintf("renderer painted %dx%d for a %dx%d viewport", bounds.Dx(), bounds.Dy(), viewport.Width, viewport.Height)
		return plan
	}
	graphics := make([]imageGraphic, 0, len(reportable))
	refused := 0
	for index, image := range reportable {
		if !drawableImage(image) {
			continue
		}
		row, col, inCell := graphicCell(image, cols, rows)
		if !inCell {
			continue
		}
		// El alto disponible deja un margen inferior para que el terminal no
		// desplace la pantalla al pintar el bloque.
		available := float64(rows-row)*cellHeightPX - sixelBottomMarginPX
		rect := cropForImage(image.Box, bounds.Dx(), bounds.Dy(), available)
		var encoded encodedGraphic
		var ok bool
		if mode == GraphicsKitty {
			// El recorte del viewport es el camino 1:1: el recorte va en píxeles
			// CSS, así que la colocación sale de las mismas constantes de celda.
			encoded, ok = encodeGraphic(mode, cropImage(frame, rect), cellMetrics{})
		} else {
			sixelEncoded, sixelOK := encodeSixel(frame, rect)
			encoded = encodedGraphic{seq: sixelEncoded.seq, width: sixelEncoded.width, height: sixelEncoded.height}
			ok = sixelOK
		}
		if !ok {
			refused++
			continue
		}
		graphics = append(graphics, imageGraphic{
			row:         row,
			col:         col,
			width:       encoded.width,
			height:      encoded.height,
			seq:         encoded.seq,
			image:       image,
			reportIndex: index,
		})
	}
	plan.images = graphics
	if refused > 0 {
		plan.note = fmt.Sprintf("%d image crop(s) exceed the %d KiB sequence budget", refused, sequenceBudget(mode)/1024)
	}
	return plan
}

// graphicCell es la celda donde empieza una caja. La fila sale del origen y la
// columna del origen en columnas de CSS; una caja que empieza fuera del terminal
// no se dibuja.
func graphicCell(image renderclient.Image, cols, rows int) (int, int, bool) {
	row := int(math.Floor(image.Y / cellHeightPX))
	if row < 0 {
		row = 0
	}
	col := int(math.Round(image.X / cellWidthPX))
	if col < 0 {
		col = 0
	}
	if row >= rows || col >= cols {
		return 0, 0, false
	}
	return row, col, true
}

// imageTargetSize es el tamaño en píxeles de dispositivo que ocupa una imagen
// cuando llena su caja.
//
// La caja reserva `round(width/5.5)` columnas y `round(height/22)` filas con la
// conversión de esta rebanada. Con el tamaño real de celda, la imagen se escala a
// esas celdas por sus píxeles: llena su hueco en vez de quedarse estrecha. Sin
// medidas de la terminal no hay nada que escalar y el tamaño es el de la caja en
// píxeles CSS, que es el dibujo 1:1 anterior.
func imageTargetSize(box renderclient.Box, metrics cellMetrics, maxWidth, maxHeight int) (int, int) {
	columns := int(math.Round(box.Width / cellWidthPX))
	if columns < 1 {
		columns = 1
	}
	rows := int(math.Round(box.Height / cellHeightPX))
	if rows < 1 {
		rows = 1
	}
	width := float64(columns) * metrics.cellWidth()
	height := float64(rows) * metrics.cellHeight()
	if maxWidth > 0 && width > float64(maxWidth) {
		height = height * float64(maxWidth) / width
		width = float64(maxWidth)
	}
	if maxHeight > 0 && height > float64(maxHeight) {
		width = width * float64(maxHeight) / height
		height = float64(maxHeight)
	}
	scaledWidth := int(math.Round(width))
	if scaledWidth < 1 {
		scaledWidth = 1
	}
	scaledHeight := int(math.Round(height))
	if scaledHeight < 1 {
		scaledHeight = 1
	}
	return scaledWidth, scaledHeight
}

// imageKey empareja la caja de get_layout con la de get_images. Las dos salen de
// la misma geometría, así que origen, caja y `src` bastan para no depender del
// orden de llegada.
func imageKey(image renderclient.Image) string {
	return fmt.Sprintf("%s|%.2f|%.2f|%.2f|%.2f", image.Src, image.X, image.Y, image.Width, image.Height)
}

// drawableImage indica qué cajas se convierten en píxeles. Una imagen bloqueada o
// sin bytes conserva su marcador: no hay nada que dibujar y no se inventa un
// contenido ni se pide a la red.
func drawableImage(image renderclient.Image) bool {
	return image.Available && image.InViewport && image.Box.Drawable()
}

// graphicsReport describe, para -snapshot y para la revisión manual, qué celdas
// reciben gráficos y con qué secuencia empiezan. Se escribe en stderr para no
// mezclarse con el frame de stdout.
func (m *Model) graphicsReport() []string {
	lines := make([]string, 0, 4)
	if m.mode == ModeVisual {
		lines = append(lines, "mode: "+m.mode.String())
	}
	lines = append(lines, "graphics: "+m.graphicsNote)
	if m.mode == ModeVisual {
		if m.raster != nil {
			lines = append(lines, fmt.Sprintf(
				"visual: viewport render %dx%d px scaled to %dx%d px, %s %d bytes, prefix %s",
				m.raster.naturalWidth, m.raster.naturalHeight, m.raster.width, m.raster.height,
				graphicsName(m.graphics), len(m.raster.seq), escapePrefix(m.raster.seq, 40),
			))
		} else {
			reason := m.visualNote
			if reason == "" {
				reason = "no viewport raster"
			}
			lines = append(lines, "visual mode unavailable: "+reason+" · showing hybrid")
		}
		return lines
	}
	if m.imageSourcePath != "" {
		lines = append(lines, "images: drawn from "+m.imageSourcePath+" · "+m.imageScaleNote)
	}
	if m.graphicsErr != "" {
		lines = append(lines, "graphics: "+m.graphicsErr)
	}
	for index, graphic := range m.images {
		if graphic.naturalWidth > 0 && graphic.naturalHeight > 0 {
			lines = append(lines, fmt.Sprintf(
				"image %d at row %d column %d (zero-based %d,%d): box %.0fx%.0f css px, payload %dx%d px scaled to %dx%d px, %s %d bytes, prefix %s",
				index+1, graphic.row+1, graphic.col+1, graphic.row, graphic.col,
				graphic.image.Width, graphic.image.Height,
				graphic.naturalWidth, graphic.naturalHeight, graphic.width, graphic.height,
				graphicsName(m.graphics), len(graphic.seq), escapePrefix(graphic.seq, 40),
			))
			continue
		}
		lines = append(lines, fmt.Sprintf(
			"image %d at row %d column %d (zero-based %d,%d): box %.0fx%.0f css px, crop %dx%d px, %s %d bytes, prefix %s",
			index+1, graphic.row+1, graphic.col+1, graphic.row, graphic.col,
			graphic.image.Width, graphic.image.Height, graphic.width, graphic.height,
			graphicsName(m.graphics), len(graphic.seq), escapePrefix(graphic.seq, 40),
		))
	}
	drawn := make(map[int]bool, len(m.images))
	for _, graphic := range m.images {
		drawn[graphic.reportIndex] = true
	}
	for index, image := range m.layout.ReportableImages() {
		if drawn[index] {
			continue
		}
		reason := image.BlockedReason
		switch {
		case reason != "":
		case m.graphics == GraphicsPlaceholders:
			reason = "graphics disabled"
		case !image.Available:
			reason = "no pixels"
		default:
			reason = "not encoded"
		}
		lines = append(lines, fmt.Sprintf("marker only: %.0fx%.0f css px at %.0f,%.0f (%s)", image.Width, image.Height, image.X, image.Y, reason))
	}
	if len(m.images) == 0 {
		lines = append(lines, "graphics: no image box was drawn")
	}
	return lines
}

// escapePrefix recorta una secuencia a sus primeros bytes imprimibles, para que
// el informe se pueda leer y comparar sin volcar el payload entero.
func escapePrefix(sequence string, limit int) string {
	runes := []rune(sequence)
	if len(runes) <= limit {
		return fmt.Sprintf("%q", sequence)
	}
	return fmt.Sprintf("%q", string(runes[:limit])) + "…"
}
