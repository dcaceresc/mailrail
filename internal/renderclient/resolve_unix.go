//go:build !windows

package renderclient

import "os"

// executableFile indica si path es un archivo regular con algún bit de
// ejecución: en Unix es lo único que el sistema mira antes de lanzarlo.
func executableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}
