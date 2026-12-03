package renderviewer

import (
	"fmt"
	"strings"
)

// RepresentationMode es cómo el visor representa el mensaje. Los dos modos leen
// la misma geometría del motor; solo cambia qué se escribe en el terminal.
type RepresentationMode int

const (
	// ModeHybrid dibuja tiradas de texto nativas, color ANSI y una secuencia
	// SIXEL por imagen. Es el modo por defecto y el de siempre.
	ModeHybrid RepresentationMode = iota
	// ModeVisual dibuja el viewport entero como un único raster y deja encima una
	// capa de interacción en las filas de estado.
	ModeVisual
)

// Valores de la bandera -mode.
const (
	ModeHybridFlag = "hybrid"
	ModeVisualFlag = "visual"
)

// ParseMode lee la bandera y rechaza cualquier otro valor: el modo es una
// elección cerrada, no una cadena libre. La cadena vacía es el valor por defecto.
func ParseMode(value string) (RepresentationMode, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", ModeHybridFlag:
		return ModeHybrid, nil
	case ModeVisualFlag:
		return ModeVisual, nil
	}
	return ModeHybrid, fmt.Errorf("mode %q: use %s or %s", value, ModeHybridFlag, ModeVisualFlag)
}

// String nombra el modo en la línea de estado y en el informe de -snapshot.
func (m RepresentationMode) String() string {
	if m == ModeVisual {
		return ModeVisualFlag
	}
	return ModeHybridFlag
}
