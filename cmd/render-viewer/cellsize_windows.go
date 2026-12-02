//go:build windows

package main

// detectCellMetrics no puede leer el tamaño de celda en Windows con las API que
// este visor usa, así que devuelve "no se sabe" en vez de suponer un valor.
//
// Lo que haría falta para medirlo, y que esta rebanada no implementa: obtener la
// ventana de la consola con `GetConsoleWindow`, su área de cliente en píxeles con
// `GetClientRect`, la rejilla de celdas con `GetConsoleScreenBufferInfo`
// (`srWindow`) y, en ventanas con DPI, escalar con `GetDpiForWindow`. El
// cociente área/rejilla es el tamaño de celda. Hasta entonces la ruta Windows
// dibuja a píxeles CSS 1:1 y la línea de estado lo dice.
func detectCellMetrics() cellMetrics {
	return cellMetrics{}
}
