package renderviewer

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"mailrail/internal/renderclient"
)

// clipboardMaxBytes es el tope del texto copiado, en bytes UTF‑8 antes de
// codificar. Un terminal aplica sus propios topes al parámetro base64 de
// OSC 52; 64 KiB deja margen holgado por debajo de los que se conocen y es lo
// bastante grande para cualquier selección de panel. El guardia existe para el
// texto que llegue por geometría o por una selección futura de ratón: hoy una
// selección de celdas del panel no puede alcanzarlo.
const clipboardMaxBytes = 64 << 10

// cellPos es una celda del panel, en columnas y filas base cero del terminal.
type cellPos struct {
	col, row int
}

// floatPoint es un punto en píxeles CSS.
type floatPoint struct {
	x, y float64
}

// selectionState es el estado de la selección de texto. El ancla y la cabeza
// viven en coordenadas del documento: capturan el punto que muestra cada celda
// en el momento de fijarse, así que un scroll no las mueve ni las borra.
type selectionState struct {
	active bool
	// anchor y cursor son las celdas del panel que fijaron cada extremo.
	anchor, cursor cellPos
	// anchorPt y headPt son esos extremos en coordenadas del documento, en
	// píxeles CSS, tomados con el desplazamiento del momento.
	anchorPt, headPt floatPoint
}

// docBox es el rectángulo de la selección en coordenadas del documento. Una
// selección de una sola celda tiene área cero y sigue siendo seleccionable: el
// centro de la celda cae en el borde, que el test de dentro es inclusivo.
func (s selectionState) docBox() renderclient.Box {
	x0, x1 := s.anchorPt.x, s.headPt.x
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	y0, y1 := s.anchorPt.y, s.headPt.y
	if y1 < y0 {
		y0, y1 = y1, y0
	}
	return renderclient.Box{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

// viewBox traduce la caja del documento a coordenadas del viewport para el
// desplazamiento actual y la recorta al viewport. Devuelve nil cuando la
// selección queda entera fuera de lo dibujado.
func (s selectionState) viewBox(offsetY float64, viewport renderclient.Viewport) *renderclient.Box {
	box := s.docBox()
	box.Y -= offsetY
	left, top := box.X, box.Y
	right, bottom := box.X+box.Width, box.Y+box.Height
	if left < 0 {
		left = 0
	}
	if top < 0 {
		top = 0
	}
	if right > float64(viewport.Width) {
		right = float64(viewport.Width)
	}
	if bottom > float64(viewport.Height) {
		bottom = float64(viewport.Height)
	}
	// Una selección de una sola celda tiene área cero y no está vacía: el
	// centro de la celda cae en el borde, que es inclusivo. Solo se descarta
	// cuando la caja queda entera fuera del viewport.
	if right < left || bottom < top {
		return nil
	}
	return &renderclient.Box{X: left, Y: top, Width: right - left, Height: bottom - top}
}

// buildClipboardPayload construye la secuencia OSC 52 del portapapeles del
// terminal: `ESC ] 52 ; c ; base64 ST`. El texto se sanea con la misma regla
// que ya aplica el visor al dibujar (C0, DEL y C1 se vuelven espacio), así que
// la secuencia nunca lleva un byte de control. Una selección vacía o por
// encima del tope se rechaza: el llamador muestra el motivo.
func buildClipboardPayload(text string) (string, error) {
	text = plainText(text)
	if text == "" {
		return "", errors.New("the selection is empty")
	}
	if len(text) > clipboardMaxBytes {
		return "", fmt.Errorf("the selection is %d bytes, above the %d-byte clipboard cap", len(text), clipboardMaxBytes)
	}
	return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x1b\\", nil
}

// ParseSelect lee la especificación de -select: dos celdas del panel separadas
// por dos puntos, «col,row:col,row», con columnas y filas base cero.
func ParseSelect(spec string) (cellPos, cellPos, error) {
	parts := strings.Split(spec, ":")
	if len(parts) != 2 {
		return cellPos{}, cellPos{}, fmt.Errorf("selection %q: use \"col,row:col,row\"", spec)
	}
	anchor, err := parseCell(parts[0], spec)
	if err != nil {
		return cellPos{}, cellPos{}, err
	}
	head, err := parseCell(parts[1], spec)
	if err != nil {
		return cellPos{}, cellPos{}, err
	}
	return anchor, head, nil
}

func parseCell(value, spec string) (cellPos, error) {
	xy := strings.Split(value, ",")
	if len(xy) != 2 {
		return cellPos{}, fmt.Errorf("selection %q: each cell is \"col,row\"", spec)
	}
	col, errCol := strconv.Atoi(xy[0])
	row, errRow := strconv.Atoi(xy[1])
	if errCol != nil || errRow != nil || col < 0 || row < 0 {
		return cellPos{}, fmt.Errorf("selection %q: cells are non-negative integers", spec)
	}
	return cellPos{col: col, row: row}, nil
}
