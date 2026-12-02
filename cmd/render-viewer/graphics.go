package main

import (
	"context"
	"fmt"
	"math"
	"strings"

	"mailrail/internal/renderclient"
)

// graphicsMode es lo que el visor hace con las cajas de imagen que informa la
// geometría.
type graphicsMode int

const (
	// graphicsPlaceholders dibuja una caja etiquetada con el tamaño, el origen o
	// el motivo de bloqueo. Es el modo de una terminal sin gráficos.
	graphicsPlaceholders graphicsMode = iota
	// graphicsSixel dibuja los píxeles de cada imagen con SIXEL.
	graphicsSixel
)

// Valores de la bandera -graphics.
const (
	graphicsAuto   = "auto"
	graphicsFlagOn = "sixel"
	graphicsFlagOf = "none"
)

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

// detectGraphics decide si se pueden enviar secuencias SIXEL. Sin bandera
// explícita solo se aceptan terminales que anuncian el soporte en el entorno:
// mandar un gráfico a una terminal que no lo consume deja basura o texto.
func detectGraphics(requested string, getenv func(string) string) (graphicsMode, string) {
	switch strings.ToLower(strings.TrimSpace(requested)) {
	case graphicsFlagOn:
		return graphicsSixel, "sixel (forced by -graphics=sixel)"
	case graphicsFlagOf:
		return graphicsPlaceholders, "placeholders (-graphics=none)"
	}
	if reason := sixelEnvironment(getenv); reason != "" {
		return graphicsSixel, "sixel (" + reason + ")"
	}
	return graphicsPlaceholders, "placeholders (no sixel support detected)"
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
	return ""
}

// imageGraphic es una imagen ya convertida en secuencia, colocada en su celda.
type imageGraphic struct {
	// row y col son la celda base cero donde empieza el gráfico.
	row, col int
	// width y height son los píxeles que codifica la secuencia, ya recortados.
	width, height int
	// seq es la secuencia SIXEL completa, de DCS a ST.
	seq string
	// image es la caja de la geometría que originó el gráfico.
	image renderclient.Image
	// reportIndex es la posición de la imagen en layout.ReportableImages().
	reportIndex int
}

// prepareGraphics convierte las cajas de imagen visibles en secuencias SIXEL.
// Los píxeles salen del frame binario que el renderizador devuelve en `render`:
// `get_images` informa cajas, no contenido, así que el visor recorta del frame
// solo la zona de cada caja y no rasteriza el documento entero.
//
// Devuelve las secuencias y, si algo impidió dibujarlas, el motivo para la línea
// de estado. Un fallo aquí nunca deja el mensaje sin dibujar: se vuelve a las
// cajas etiquetadas.
func prepareGraphics(ctx context.Context, engine engine, layout renderclient.Layout, viewport renderclient.Viewport, cols, rows int, mode graphicsMode) ([]imageGraphic, string) {
	if mode != graphicsSixel {
		return nil, ""
	}
	reportable := layout.ReportableImages()
	wanted := false
	for _, image := range reportable {
		if drawableImage(image) {
			wanted = true
			break
		}
	}
	if !wanted {
		return nil, ""
	}
	rendered, err := engine.Render(ctx, layout.DocumentID, viewport, layout.Scroll.Applied)
	if err != nil {
		return nil, "sixel skipped: " + statusForError(err)
	}
	frame, err := decodePNG(rendered.PNG)
	if err != nil {
		return nil, "sixel skipped: " + err.Error()
	}
	bounds := frame.Bounds()
	if bounds.Dx() != viewport.Width || bounds.Dy() != viewport.Height {
		return nil, fmt.Sprintf("sixel skipped: renderer painted %dx%d for a %dx%d viewport", bounds.Dx(), bounds.Dy(), viewport.Width, viewport.Height)
	}
	graphics := make([]imageGraphic, 0, len(reportable))
	refused := 0
	for index, image := range reportable {
		if !drawableImage(image) {
			continue
		}
		row := int(math.Floor(image.Y / cellHeightPX))
		if row < 0 {
			row = 0
		}
		col := int(math.Round(image.X / cellWidthPX))
		if col < 0 {
			col = 0
		}
		if row >= rows || col >= cols {
			continue
		}
		// El alto disponible deja un margen inferior para que el terminal no
		// desplace la pantalla al pintar el bloque.
		available := float64(rows-row)*cellHeightPX - sixelBottomMarginPX
		rect := cropForImage(image.Box, bounds.Dx(), bounds.Dy(), available)
		encoded, ok := encodeSixel(frame, rect)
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
	if refused > 0 {
		return graphics, fmt.Sprintf("sixel skipped: %d image crop(s) exceed the %d KiB sequence budget", refused, sixelMaxBytes/1024)
	}
	return graphics, ""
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
func (m *model) graphicsReport() []string {
	lines := []string{"graphics: " + m.graphicsNote}
	if m.graphicsErr != "" {
		lines = append(lines, "graphics: "+m.graphicsErr)
	}
	for index, graphic := range m.images {
		lines = append(lines, fmt.Sprintf(
			"image %d at row %d column %d (zero-based %d,%d): box %.0fx%.0f css px, crop %dx%d px, sixel %d bytes, prefix %s",
			index+1, graphic.row+1, graphic.col+1, graphic.row, graphic.col,
			graphic.image.Width, graphic.image.Height, graphic.width, graphic.height,
			len(graphic.seq), escapePrefix(graphic.seq, 40),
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
		case m.graphics != graphicsSixel:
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
