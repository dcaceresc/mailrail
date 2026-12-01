//go:build unix

package render

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// isolate starts the engine in its own process group so a cancellation reaches
// the whole tree. A shell wrapper otherwise dies while its children keep the
// pipe open and the reader waits for them.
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
