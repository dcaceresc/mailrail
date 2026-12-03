//go:build unix

package renderviewer

import (
	"fmt"
	"os/exec"
	"runtime"
)

// Opener entrega al navegador del sistema una URL ya validada. La URL pasó por
// renderclient.OpenableURL, así que ningún shell ve contenido del mensaje.
func Opener() func(string) error {
	return func(target string) error {
		command := "xdg-open"
		if runtime.GOOS == "darwin" {
			command = "open"
		}
		path, err := exec.LookPath(command)
		if err != nil {
			return fmt.Errorf("%s is not installed: %w", command, err)
		}
		return exec.Command(path, target).Start()
	}
}
