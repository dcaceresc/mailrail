package renderviewer

import (
	"math"
	"strings"
	"testing"
)

// La medida de celda se informa como conocida solo si la cifra describe una
// rejilla de terminal. Esta prueba fija el contrato sin depender de la consola
// de la máquina: los límites de la banda son inclusivos y cualquier cosa fuera
// de ella —cero, negativo, NaN o una cifra absurda— queda como "no se sabe".
func TestMeasuredCellAcceptsOnlyPlausibleSizes(t *testing.T) {
	plausible := []struct{ width, height float64 }{
		{minCellWidthPX, minCellHeightPX},
		{maxCellWidthPX, maxCellHeightPX},
		{9, 18},
		{9.5, 22.25},
		{7, 15},
	}
	for _, size := range plausible {
		metrics := measuredCell(size.width, size.height, "test-source")
		if !metrics.known {
			t.Fatalf("a plausible %gx%g cell must be reported as known: %q", size.width, size.height, metrics.note())
		}
		if metrics.width != size.width || metrics.height != size.height {
			t.Fatalf("a measured cell must keep its own size, got %gx%g for %gx%g", metrics.width, metrics.height, size.width, size.height)
		}
		if !strings.Contains(metrics.note(), "test-source") {
			t.Fatalf("a known cell must name the query that produced it: %q", metrics.note())
		}
	}

	implausible := []struct {
		name          string
		width, height float64
	}{
		{"zero width", 0, 18},
		{"zero height", 9, 0},
		{"negative width", -9, 18},
		{"negative height", 9, -18},
		{"width below the band", minCellWidthPX - 0.1, 18},
		{"width above the band", maxCellWidthPX + 0.1, 18},
		{"height below the band", 9, minCellHeightPX - 0.1},
		{"height above the band", 9, maxCellHeightPX + 0.1},
		{"NaN width", math.NaN(), 18},
		{"NaN height", 9, math.NaN()},
		{"infinite width", math.Inf(1), 18},
		{"infinite height", 9, math.Inf(-1)},
	}
	for _, size := range implausible {
		metrics := measuredCell(size.width, size.height, "test-source")
		if metrics.known {
			t.Fatalf("%s (%gx%g) must stay unknown, got %q", size.name, size.width, size.height, metrics.note())
		}
		if note := metrics.note(); note != "no cell metrics: 1:1 css px" {
			t.Fatalf("%s must be declared as unknown, got %q", size.name, note)
		}
	}

	// Una cifra sin procedencia no sirve: la línea de estado no podría decir de
	// dónde salió, así que tampoco se informa como conocida.
	if metrics := measuredCell(9, 18, ""); metrics.known {
		t.Fatalf("a measurement without a named source must stay unknown, got %q", metrics.note())
	}
}
