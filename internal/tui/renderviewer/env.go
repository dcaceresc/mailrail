package renderviewer

import (
	"os"
	"strconv"
	"time"
)

// requestTimeout es el tope de cada solicitud al renderizador.
const requestTimeout = 30 * time.Second

func envInt(name string, fallback int) int {
	value, err := strconv.Atoi(os.Getenv(name))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func formatPX(px float64) string {
	return strconv.FormatFloat(px, 'f', 1, 64) + " px/cell"
}
