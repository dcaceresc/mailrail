package main

import (
	"fmt"
	"strings"
)

// representationMode es cómo el visor representa el mensaje. Los dos modos leen
// la misma geometría del motor; solo cambia qué se escribe en el terminal.
type representationMode int

const (
	// modeHybrid dibuja tiradas de texto nativas, color ANSI y una secuencia
	// SIXEL por imagen. Es el modo por defecto y el de siempre.
	modeHybrid representationMode = iota
	// modeVisual dibuja el viewport entero como un único raster y deja encima una
	// capa de interacción en las filas de estado.
	modeVisual
)

// Valores de la bandera -mode.
const (
	modeHybridFlag = "hybrid"
	modeVisualFlag = "visual"
)

// parseMode lee la bandera y rechaza cualquier otro valor: el modo es una
// elección cerrada, no una cadena libre. La cadena vacía es el valor por defecto.
func parseMode(value string) (representationMode, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", modeHybridFlag:
		return modeHybrid, nil
	case modeVisualFlag:
		return modeVisual, nil
	}
	return modeHybrid, fmt.Errorf("mode %q: use %s or %s", value, modeHybridFlag, modeVisualFlag)
}

// String nombra el modo en la línea de estado y en el informe de -snapshot.
func (m representationMode) String() string {
	if m == modeVisual {
		return modeVisualFlag
	}
	return modeHybridFlag
}
