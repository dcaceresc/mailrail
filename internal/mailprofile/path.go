package mailprofile

import (
	"path/filepath"
	"strings"
)

// RuntimePath usa la carpeta del binario instalado. La compilación temporal
// de go run usa, en cambio, la carpeta de trabajo para conservar el perfil.
func RuntimePath(executable, temp, cwd string) string {
	if rel, err := filepath.Rel(temp, executable); err == nil {
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) == 4 && strings.HasPrefix(parts[0], "go-build") && strings.HasPrefix(parts[1], "b") && parts[2] == "exe" {
			suffix := strings.TrimPrefix(parts[0], "go-build")
			if suffix != "" && strings.IndexFunc(suffix, func(r rune) bool { return r < '0' || r > '9' }) < 0 {
				return filepath.Join(cwd, "profile")
			}
		}
	}
	return filepath.Join(filepath.Dir(executable), "profile")
}
