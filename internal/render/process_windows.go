//go:build windows

package render

import "os/exec"

// isolate is a no-op on Windows: the engine is killed directly.
func isolate(*exec.Cmd) {}

func terminate(cmd *exec.Cmd) {
	if cmd.Process != nil {
		cmd.Process.Kill()
	}
}
