//go:build windows

package renderclient

import "os/exec"

// isolate no hace nada en Windows: el renderizador se mata directamente.
func isolate(*exec.Cmd) {}

func terminate(cmd *exec.Cmd) {
	if cmd.Process != nil {
		cmd.Process.Kill()
	}
}
