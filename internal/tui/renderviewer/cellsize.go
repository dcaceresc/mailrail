package renderviewer

import "fmt"

// cellMetrics es el tamaño real de una celda de terminal en píxeles de
// dispositivo, medido en la propia terminal y no deducido de la tipografía del
// correo. Con él, una imagen se escala para llenar las columnas y filas que su
// caja reserva; sin él, el visor dibuja a píxeles CSS 1:1 y lo dice.
type cellMetrics struct {
	width, height float64
	// known distingue "la terminal no informó de su tamaño de celda" de "informó
	// de cero", que es el mismo caso para dibujar y nunca se convierte en una
	// suposición.
	known bool
	// source nombra la consulta que produjo el valor, para la línea de estado.
	source string
}

// Una cifra solo describe una celda de terminal si cae en esta banda: entre 4 y
// 40 px de ancho y entre 8 y 80 de alto. Los límites son inclusivos y valen para
// cualquier consulta, porque una división absurda —o un tamaño de fuente que no
// es el de una celda— no se convierte en una medida por el hecho de ser positiva.
const (
	minCellWidthPX  = 4
	maxCellWidthPX  = 40
	minCellHeightPX = 8
	maxCellHeightPX = 80
)

// plausibleCell dice si width×height puede ser el tamaño de una celda. Un NaN o
// un infinito quedan fuera sin caso especial: ninguna comparación los admite.
func plausibleCell(width, height float64) bool {
	return width >= minCellWidthPX && width <= maxCellWidthPX &&
		height >= minCellHeightPX && height <= maxCellHeightPX
}

// measuredCell construye la medida que informa una consulta del terminal, y solo
// la informa si la cifra es plausible y viene con el nombre de esa consulta. En
// cualquier otro caso devuelve "no se sabe", que es lo que el visor dibuja a
// píxeles CSS 1:1 y declara en la línea de estado. Así el visor nunca pinta con
// un número que no describe ninguna rejilla.
func measuredCell(width, height float64, source string) cellMetrics {
	if source == "" || !plausibleCell(width, height) {
		return cellMetrics{}
	}
	return cellMetrics{width: width, height: height, known: true, source: source}
}

// note describe la regla de escalado aplicada. Nunca calla la ausencia de
// medidas: la línea de estado tiene que decir que se está dibujando 1:1.
func (c cellMetrics) note() string {
	if !c.known || c.width <= 0 || c.height <= 0 {
		return "no cell metrics: 1:1 css px"
	}
	return fmt.Sprintf("cell %.1fx%.1f px (%s)", c.width, c.height, c.source)
}

// pxPerColumn y pxPerRow convierten una longitud medida en píxeles CSS a la
// unidad del tamaño de destino: píxeles de dispositivo cuando hay medidas, CSS
// cuando no las hay.
func (c cellMetrics) pxPerColumn(css float64) float64 {
	if c.known {
		return css / cellWidthPX * c.width
	}
	return css
}

func (c cellMetrics) pxPerRow(css float64) float64 {
	if c.known {
		return css / cellHeightPX * c.height
	}
	return css
}

// cellWidth y cellHeight son la unidad de una celda para el tamaño de destino.
func (c cellMetrics) cellWidth() float64 {
	if c.known {
		return c.width
	}
	return cellWidthPX
}

func (c cellMetrics) cellHeight() float64 {
	if c.known {
		return c.height
	}
	return cellHeightPX
}
