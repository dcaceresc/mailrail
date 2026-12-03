//go:build windows

package renderviewer

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// La consola de Windows no expone un TIOCGWINSZ. El tamaño de celda se obtiene
// dividiendo el área de cliente de la ventana, en píxeles, entre la rejilla de
// celdas que esa misma ventana muestra. Ambas cifras vienen del sistema: no se
// deduce de la tipografía del correo ni de un valor supuesto.

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procGetConsoleWindow           = kernel32.NewProc("GetConsoleWindow")
	procGetClientRect              = user32.NewProc("GetClientRect")
	procGetConsoleScreenBufferInfo = kernel32.NewProc("GetConsoleScreenBufferInfo")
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

// detectCellMetrics mide la celda de la consola actual. Devuelve "no se sabe"
// cuando no hay ventana asociada (por ejemplo si la salida está redirigida) o
// cuando el sistema informa de una rejilla vacía: en ese caso el visor dibuja a
// píxeles CSS 1:1 y lo declara en la línea de estado.
func detectCellMetrics() cellMetrics {
	window, _, _ := procGetConsoleWindow.Call()
	if window == 0 {
		return cellMetrics{}
	}
	var client winRect
	if ok, _, _ := procGetClientRect.Call(window, uintptr(unsafe.Pointer(&client))); ok == 0 {
		return cellMetrics{}
	}
	// CONOUT$ es la consola del proceso, no el descriptor de salida: así la
	// medida sigue siendo válida cuando stdout está redirigido a un archivo.
	name, err := windows.UTF16PtrFromString("CONOUT$")
	if err != nil {
		return cellMetrics{}
	}
	console, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return cellMetrics{}
	}
	defer windows.CloseHandle(console)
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
	return cellMetrics{
		width:  float64(width) / float64(columns),
		height: float64(height) / float64(rows),
		known:  true,
		source: "GetClientRect and GetConsoleScreenBufferInfo",
	}
}
