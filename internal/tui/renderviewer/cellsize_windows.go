//go:build windows

package renderviewer

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// La consola de Windows no expone un TIOCGWINSZ. Hay dos consultas honestas y se
// prueban en este orden, dejando dicho cuál respondió:
//
//  1. El área de cliente de la ventana de la consola, en píxeles, dividida entre
//     la rejilla de celdas que esa misma ventana muestra.
//  2. El tamaño de fuente que la consola declara para su salida
//     (GetCurrentConsoleFontEx dwFontSize), que es la celda en píxeles.
//
// Ninguna cifra se deduce de la tipografía del correo ni de un valor supuesto, y
// cuando las dos callan el visor escribe "no cell metrics: 1:1 css px". Bajo una
// pseudoconsola (ConPTY) la primera puede informar 0×0 en vez de una ventana
// clásica, así que la segunda no es un adorno.
const (
	sourceClientArea  = "GetClientRect and GetConsoleScreenBufferInfo"
	sourceConsoleFont = "GetCurrentConsoleFontEx dwFontSize"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procGetConsoleWindow           = kernel32.NewProc("GetConsoleWindow")
	procGetClientRect              = user32.NewProc("GetClientRect")
	procGetConsoleScreenBufferInfo = kernel32.NewProc("GetConsoleScreenBufferInfo")
	procGetCurrentConsoleFontEx    = kernel32.NewProc("GetCurrentConsoleFontEx")
)

type winRect struct {
	left, top, right, bottom int32
}

type winCoord struct {
	x, y int16
}

type winSmallRect struct {
	left, top, right, bottom int16
}

type consoleScreenBufferInfo struct {
	size              winCoord
	cursorPosition    winCoord
	attributes        uint16
	window            winSmallRect
	maximumWindowSize winCoord
}

// consoleFontInfoEx es CONSOLE_FONT_INFOEX, con el tamaño que Windows espera en
// cbSize (84 bytes) y el nombre de la cara en UTF-16.
type consoleFontInfoEx struct {
	size       uint32
	font       uint32
	fontSize   winCoord
	fontFamily uint32
	fontWeight uint32
	faceName   [32]uint16
}

// cellMetricProbe es una consulta a la consola: source nombra la API en la línea
// de estado y run devuelve "no se sabe" cuando esa consulta no puede responder.
type cellMetricProbe struct {
	source string
	run    func(windows.Handle) cellMetrics
}

// detectCellMetrics mide la celda de la consola actual. Devuelve "no se sabe"
// cuando no hay consola asociada (por ejemplo si la salida está redirigida y el
// proceso no tiene ninguna) o cuando ninguna consulta informa de una cifra
// plausible: en ese caso el visor dibuja a píxeles CSS 1:1 y lo declara.
func detectCellMetrics() cellMetrics {
	// CONOUT$ es la consola del proceso, no el descriptor de salida: así la
	// medida sigue siendo válida cuando stdout está redirigido a un archivo.
	console, err := openConsole()
	if err != nil {
		return cellMetrics{}
	}
	defer windows.CloseHandle(console)
	return measureCell(console, []cellMetricProbe{
		{source: sourceClientArea, run: cellMetricsFromClientArea},
		{source: sourceConsoleFont, run: cellMetricsFromConsoleFont},
	})
}

// measureCell recorre las consultas en orden y se queda con la primera que
// responde con una cifra plausible. El nombre de esa consulta viaja en el
// resultado, así que la línea de estado distingue una medida de la otra.
func measureCell(console windows.Handle, probes []cellMetricProbe) cellMetrics {
	for _, probe := range probes {
		if metrics := probe.run(console); metrics.known {
			return metrics
		}
	}
	return cellMetrics{}
}

func openConsole() (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString("CONOUT$")
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
}

// cellMetricsFromClientArea divide el área de cliente de la ventana entre la
// rejilla que la consola muestra. Es la medida preferida porque son píxeles de
// la ventana real; bajo ConPTY no hay ventana clásica y devuelve "no se sabe".
func cellMetricsFromClientArea(console windows.Handle) cellMetrics {
	window, _, _ := procGetConsoleWindow.Call()
	if window == 0 {
		return cellMetrics{}
	}
	var client winRect
	if ok, _, _ := procGetClientRect.Call(window, uintptr(unsafe.Pointer(&client))); ok == 0 {
		return cellMetrics{}
	}
	var info consoleScreenBufferInfo
	if ok, _, _ := procGetConsoleScreenBufferInfo.Call(uintptr(console), uintptr(unsafe.Pointer(&info))); ok == 0 {
		return cellMetrics{}
	}
	columns := int(info.window.right) - int(info.window.left) + 1
	rows := int(info.window.bottom) - int(info.window.top) + 1
	width := int(client.right) - int(client.left)
	height := int(client.bottom) - int(client.top)
	if columns <= 0 || rows <= 0 || width <= 0 || height <= 0 {
		return cellMetrics{}
	}
	return measuredCell(float64(width)/float64(columns), float64(height)/float64(rows), sourceClientArea)
}

// cellMetricsFromConsoleFont pregunta por la fuente con la que la consola dibuja
// su salida y toma dwFontSize como tamaño de celda. La consulta puede fallar o
// informar de ceros según el terminal que hospeda la consola; measuredCell deja
// el resultado en "no se sabe" cuando la cifra no describe una celda.
//
// Medido en esta máquina, con Windows Terminal 1.25.3131.0 y con una consola
// propia (CREATE_NEW_CONSOLE), las dos pseudoconsolas: la consulta responde
// ok=1 con dwFontSize=0×22 y la cara "Consolas", es decir, ancho cero. Un ancho
// de cero no es una celda, así que el visor informa "no cell metrics" en vez de
// inventar la mitad que falta.
func cellMetricsFromConsoleFont(console windows.Handle) cellMetrics {
	info := consoleFontInfoEx{size: uint32(unsafe.Sizeof(consoleFontInfoEx{}))}
	ok, _, _ := procGetCurrentConsoleFontEx.Call(uintptr(console), 0, uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return cellMetrics{}
	}
	return measuredCell(float64(info.fontSize.x), float64(info.fontSize.y), sourceConsoleFont)
}
