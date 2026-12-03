//go:build windows

package renderviewer

import "testing"

// La medición depende de que el proceso tenga una consola real. Este entorno de
// pruebas suele lanzarlo con la salida redirigida o sin ventana, así que la
// prueba fija el contrato que sí se puede exigir siempre: o hay una medida
// coherente, o el resultado es "no se sabe" y el visor cae a 1:1.
func TestDetectCellMetricsEitherMeasuresOrReportsUnknown(t *testing.T) {
	metrics := detectCellMetrics()
	if !metrics.known {
		if metrics.note() != "no cell metrics: 1:1 css px" {
			t.Fatalf("an unknown cell must be declared: %q", metrics.note())
		}
		return
	}
	if metrics.width <= 0 || metrics.height <= 0 {
		t.Fatalf("a known cell must be positive: %+v", metrics)
	}
	if metrics.source == "" {
		t.Fatalf("a measured cell must name its source: %+v", metrics)
	}
	// Una celda de terminal razonable mide entre 4 y 40 px de ancho y entre 8 y
	// 80 de alto; fuera de eso la división no describiría una rejilla.
	if metrics.width < 4 || metrics.width > 40 || metrics.height < 8 || metrics.height > 80 {
		t.Fatalf("implausible cell size: %+v", metrics)
	}
}
