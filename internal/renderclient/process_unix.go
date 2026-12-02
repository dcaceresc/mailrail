//go:build unix

package renderclient

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// isolate arranca el renderizador en su propio grupo de procesos para que cerrar
// la sesión alcance a todo el árbol. Si no, un script envoltorio muere mientras
// sus hijos mantienen abierta la tubería del protocolo y el lector los espera.
func isolate(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func terminate(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if err != nil && !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, syscall.ESRCH) {
		cmd.Process.Kill()
	}
}
