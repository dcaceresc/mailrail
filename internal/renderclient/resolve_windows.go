//go:build windows

package renderclient

import (
	"os"
	"path/filepath"
	"strings"
)

// rendererExecutableExtensions son los sufijos que Windows lanza desde una
// orden o desde una ruta, en minúsculas. Un .txt no es un renderizador.
var rendererExecutableExtensions = []string{".exe", ".cmd", ".bat", ".com"}

// executableFile indica si path es un archivo regular con un sufijo que Windows
// ejecuta. No hay permisos de ejecución que consultar, así que el sufijo es la
// única prueba disponible.
func executableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	extension := strings.ToLower(filepath.Ext(path))
	for _, want := range rendererExecutableExtensions {
		if extension == want {
			return true
		}
	}
	return false
}
