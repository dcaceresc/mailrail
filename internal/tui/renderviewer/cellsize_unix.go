//go:build unix

package renderviewer

import (
	"os"

	"golang.org/x/sys/unix"
)

// detectCellMetrics pregunta a la terminal por el tamaño de su celda con
// TIOCGWINSZ, que devuelve columnas y filas junto a los píxeles de la ventana.
// La consulta va al descriptor de la salida y, si esa no es una terminal, al de
// la entrada: en ambos casos el valor es del terminal, no una estimación.
//
// Una terminal que responde con `ws_xpixel`/`ws_ypixel` a cero no está
// informando de píxeles (muchos emuladores no lo hacen), así que el resultado es
// "no se sabe" y el visor cae al dibujo 1:1.
func detectCellMetrics() cellMetrics {
	for _, descriptor := range []*os.File{os.Stdout, os.Stdin} {
		if descriptor == nil {
			continue
		}
		size, err := unix.IoctlGetWinsize(int(descriptor.Fd()), uint(unix.TIOCGWINSZ))
		if err != nil || size == nil {
			continue
		}
		if size.Col == 0 || size.Row == 0 || size.Xpixel == 0 || size.Ypixel == 0 {
			continue
		}
		return cellMetrics{
			width:  float64(size.Xpixel) / float64(size.Col),
			height: float64(size.Ypixel) / float64(size.Row),
			known:  true,
			source: "TIOCGWINSZ",
		}
	}
	return cellMetrics{}
}
