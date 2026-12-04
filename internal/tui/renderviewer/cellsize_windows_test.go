//go:build windows

package renderviewer

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// La medición depende de que el proceso tenga una consola real. Este entorno de
// pruebas suele lanzarlo con la salida redirigida o sin ventana, así que la
// prueba fija el contrato que sí se puede exigir siempre: o hay una medida
// coherente que nombra la consulta que la produjo, o el resultado es "no se
// sabe" y el visor cae a 1:1. Qué consulta respondió depende de la máquina, no
// de esta prueba: con una consola de pseudoterminal responde el tamaño de
// fuente, y con una ventana de consola clásica puede responder el área de
// cliente.
func TestDetectCellMetricsEitherMeasuresOrReportsUnknown(t *testing.T) {
	metrics := detectCellMetrics()
	if !metrics.known {
		if metrics.note() != "no cell metrics: 1:1 css px" {
			t.Fatalf("an unknown cell must be declared: %q", metrics.note())
		}
		return
	}
	if metrics.source != sourceClientArea && metrics.source != sourceConsoleFont {
		t.Fatalf("a measured cell must name one of the console queries: %q", metrics.source)
	}
	if metrics.width <= 0 || metrics.height <= 0 {
		t.Fatalf("a known cell must be positive: %+v", metrics)
	}
	// Una celda de terminal razonable mide entre 4 y 40 px de ancho y entre 8 y
	// 80 de alto; fuera de eso la división no describiría una rejilla.
	if metrics.width < 4 || metrics.width > 40 || metrics.height < 8 || metrics.height > 80 {
		t.Fatalf("implausible cell size: %+v", metrics)
	}
}

// El orden es parte del contrato: el área de cliente se pregunta primero, el
// tamaño de fuente después, y en cuanto una responde el visor no sigue
// preguntando. La cifra informada lleva el nombre de la consulta que la dio.
func TestMeasureCellTriesTheQueriesInOrder(t *testing.T) {
	var asked []string
	probe := func(name string, answer cellMetrics) cellMetricProbe {
		return cellMetricProbe{source: name, run: func(windows.Handle) cellMetrics {
			asked = append(asked, name)
			return answer
		}}
	}
	unknown := cellMetrics{}
	clientArea := measuredCell(9, 18, "client-area")
	fontSize := measuredCell(10, 20, "font-size")

	metrics := measureCell(0, []cellMetricProbe{
		probe("client-area", clientArea),
		probe("font-size", fontSize),
	})
	if note := metrics.note(); note != "cell 9.0x18.0 px (client-area)" {
		t.Fatalf("the first answering query must produce the number: %q", note)
	}
	if len(asked) != 1 || asked[0] != "client-area" {
		t.Fatalf("a query that answers must end the search, asked %v", asked)
	}

	asked = nil
	metrics = measureCell(0, []cellMetricProbe{
		probe("client-area", unknown),
		probe("font-size", fontSize),
	})
	if note := metrics.note(); note != "cell 10.0x20.0 px (font-size)" {
		t.Fatalf("when the client area yields nothing the font size must name the number: %q", note)
	}
	if len(asked) != 2 || asked[0] != "client-area" || asked[1] != "font-size" {
		t.Fatalf("the fallback must be asked only after the client area, asked %v", asked)
	}

	asked = nil
	metrics = measureCell(0, []cellMetricProbe{probe("client-area", unknown), probe("font-size", unknown)})
	if note := metrics.note(); note != "no cell metrics: 1:1 css px" {
		t.Fatalf("no answer must stay unknown: %q", note)
	}

	// Un tamaño de fuente imposible no se convierte en una medida: el visor
	// prefiere dibujar 1:1 antes que inventar una rejilla.
	metrics = measureCell(0, []cellMetricProbe{probe("font-size", measuredCell(0, 16, "font-size"))})
	if note := metrics.note(); note != "no cell metrics: 1:1 css px" {
		t.Fatalf("an implausible font size must stay unknown: %q", note)
	}
}

// La sonda de fuente pasa a la API la estructura que Windows declara, con su
// tamaño en cbSize; si el tamaño no coincide la consulta falla siempre.
func TestConsoleFontInfoExMatchesTheWindowsLayout(t *testing.T) {
	if size := unsafe.Sizeof(consoleFontInfoEx{}); size != 84 {
		t.Fatalf("CONSOLE_FONT_INFOEX must be 84 bytes, got %d", size)
	}
}
