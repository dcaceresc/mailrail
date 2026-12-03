package renderviewer

import (
	"context"
	"fmt"
	"image"
	"math"

	tea "github.com/charmbracelet/bubbletea"

	"mailrail/internal/renderclient"
)

// visualPlan es el raster de una maquetación visible y lo que la capa de
// interacción necesita para explicarse. Un plan sin raster trae en `note` el
// motivo: el visor nunca dibuja un cuerpo vacío sin decirlo.
type visualPlan struct {
	// raster es el viewport entero en una sola secuencia SIXEL, colocado en el
	// origen del área de contenido.
	raster *imageGraphic
	// note explica por qué no hay raster (sin SIXEL, render fallido, presupuesto
	// de secuencia) y es lo que la línea de estado y el informe imprimen.
	note string
	// path nombra el camino de dibujo y scale la regla de tamaño aplicada.
	path  string
	scale string
}

// prepareVisualRaster pide el PNG del viewport visible y lo convierte en un único
// bloque SIXEL.
//
// El tamaño del render es siempre el viewport visible: el raster no crece con el
// documento. Un mensaje más alto que el panel se pide por ventanas, una por
// desplazamiento, así que un correo extenso nunca produce una imagen de sus
// dimensiones completas.
func prepareVisualRaster(ctx context.Context, engine Engine, layout renderclient.Layout, viewport renderclient.Viewport, cols, rows int, mode GraphicsMode, metrics cellMetrics) visualPlan {
	if mode == GraphicsPlaceholders {
		return visualPlan{note: "no graphics support detected"}
	}
	if !viewport.Valid() || cols <= 0 || rows <= 0 {
		return visualPlan{note: "no visible viewport to paint"}
	}
	if layout.Viewport != viewport {
		return visualPlan{note: fmt.Sprintf("the layout is %dx%d, the visible viewport is %dx%d",
			layout.Viewport.Width, layout.Viewport.Height, viewport.Width, viewport.Height)}
	}
	rendered, err := engine.Render(ctx, layout.DocumentID, viewport, layout.Scroll.Applied)
	if err != nil {
		return visualPlan{note: statusForError(err)}
	}
	frame, err := decodePNG(rendered.PNG)
	if err != nil {
		return visualPlan{note: err.Error()}
	}
	bounds := frame.Bounds()
	if bounds.Dx() != viewport.Width || bounds.Dy() != viewport.Height {
		return visualPlan{note: fmt.Sprintf("renderer painted %dx%d for a %dx%d viewport",
			bounds.Dx(), bounds.Dy(), viewport.Width, viewport.Height)}
	}
	// El raster no puede salir del área visible: ni más columnas que el terminal
	// ni más filas de las que quedan libres, con el mismo margen inferior que las
	// imágenes para que el terminal no desplace la pantalla al pintarlo.
	maxWidth := int(math.Floor(float64(cols) * metrics.cellWidth()))
	maxHeight := int(math.Floor(float64(rows)*metrics.cellHeight() - metrics.pxPerRow(sixelBottomMarginPX)))
	if maxWidth <= 0 || maxHeight <= 0 {
		return visualPlan{note: "no room for the viewport raster"}
	}
	width, height := viewportTargetSize(viewport, metrics, maxWidth, maxHeight)
	scaled := scaleImage(frame, width, height)
	encoded, ok := encodeGraphic(mode, scaled, metrics)
	if !ok {
		return visualPlan{note: fmt.Sprintf("the viewport raster exceeds the %d KiB sequence budget", sequenceBudget(mode)/1024)}
	}
	return visualPlan{
		raster: &imageGraphic{
			row:           0,
			col:           0,
			width:         encoded.width,
			height:        encoded.height,
			naturalWidth:  bounds.Dx(),
			naturalHeight: bounds.Dy(),
			seq:           encoded.seq,
		},
		path:  "viewport render",
		scale: metrics.note(),
	}
}

// viewportTargetSize es el tamaño del raster en la unidad del terminal: píxeles
// de dispositivo cuando se conoce el tamaño de celda, píxeles CSS cuando no.
//
// El escalado no conserva la proporción a propósito: el viewport se define como
// el área de celdas visible, y una celda de terminal no es cuadrada, así que el
// área de destino es la referencia. Ajustarlo al hueco es lo que hace que el
// raster coincida con las mismas celdas que el resto de la interfaz.
func viewportTargetSize(viewport renderclient.Viewport, metrics cellMetrics, maxWidth, maxHeight int) (int, int) {
	width := int(math.Round(metrics.pxPerColumn(float64(viewport.Width))))
	height := int(math.Round(metrics.pxPerRow(float64(viewport.Height))))
	if maxWidth > 0 && width > maxWidth {
		width = maxWidth
	}
	if maxHeight > 0 && height > maxHeight {
		height = maxHeight
	}
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	return width, height
}

// cellToPoint traduce una celda de terminal a un punto del viewport en píxeles
// CSS. Se usa el centro de la celda para que un clic en el borde de una caja no
// caiga fuera por redondeo; es la misma correspondencia que el dibujo.
func cellToPoint(col, row int) (float64, float64) {
	return (float64(col) + 0.5) * cellWidthPX, (float64(row) + 0.5) * cellHeightPX
}

// hitTestMsg es la respuesta de hit_test a un clic de la capa de interacción.
type hitTestMsg struct {
	hit renderclient.Hit
	err error
}

// hitTestCmd pregunta al motor qué hay en un punto del viewport. La geometría de
// los enlaces ya la tiene el visor, pero hit_test es la operación del protocolo
// que decide el objetivo por coordenadas, así que el clic no reinterpreta cajas.
func (m *Model) hitTestCmd(x, y float64) tea.Cmd {
	documentID, engine := m.document.ID, m.engine
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		hit, err := engine.HitTest(ctx, documentID, x, y)
		return hitTestMsg{hit: hit, err: err}
	}
}

// focusForLink sitúa el foco de teclado en el enlace que el clic encontró. Se
// prefiere la caja exacta y se cae al mismo href: un enlace de varias líneas
// puede tener varios rectángulos y el foco es único.
func (m *Model) focusForLink(href string, box renderclient.Box) int {
	match := -1
	for index, link := range m.links {
		if link.Href != href {
			continue
		}
		if link.Box == box {
			return index
		}
		if match < 0 {
			match = index
		}
	}
	return match
}

// rasterFidelityStats resume lo único que el visor cambia de los píxeles del
// renderizador al dibujarlos: el muestreo y la paleta SIXEL. Se mide sobre los
// píxeles que el codificador escribe, no sobre una estimación.
type rasterFidelityStats struct {
	encodedWidth, encodedHeight int
	// step es el paso de muestreo aplicado; 1 significa que cada píxel del
	// viewport llega a la secuencia.
	step int
	// meanError es el error absoluto medio por canal en la escala 0–255.
	meanError float64
	// within16 es la proporción de píxeles cuyo peor canal se desvía como mucho
	// 16/255 del píxel del PNG del renderizador.
	within16 float64
}

// rasterFidelity recorre la misma cuantización y la misma paleta por banda que
// encodeSixel y compara el color que se va a pintar con el píxel de origen.
// Mide fidelidad de color, no de forma: el paso de muestreo se informa aparte.
func rasterFidelity(source image.Image, rect image.Rectangle) rasterFidelityStats {
	indices, width, height, step := sampleIndices(source, rect)
	stats := rasterFidelityStats{encodedWidth: width, encodedHeight: height, step: step}
	if width <= 0 || height <= 0 {
		return stats
	}
	var totalError float64
	within := 0
	for bandStart := 0; bandStart < height; bandStart += 6 {
		counts := bandCounts(indices, width, height, bandStart)
		present := frequentColors(counts[:], sixelColorsPerBand)
		if len(present) == 0 {
			continue
		}
		translate := nearestTable(present)
		for row := bandStart; row < bandStart+6 && row < height; row++ {
			for col := 0; col < width; col++ {
				red, green, blue := paletteRGB(int(translate[indices[row*width+col]]))
				sourceRed, sourceGreen, sourceBlue, _ := source.At(rect.Min.X+col*step, rect.Min.Y+row*step).RGBA()
				redError := math.Abs(float64(red)*255/100 - float64(sourceRed>>8))
				greenError := math.Abs(float64(green)*255/100 - float64(sourceGreen>>8))
				blueError := math.Abs(float64(blue)*255/100 - float64(sourceBlue>>8))
				totalError += redError + greenError + blueError
				worst := math.Max(redError, math.Max(greenError, blueError))
				if worst <= 16 {
					within++
				}
			}
		}
	}
	pixels := width * height
	stats.meanError = totalError / float64(3*pixels)
	stats.within16 = float64(within) / float64(pixels)
	return stats
}
