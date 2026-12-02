//go:build unix

package renderclient

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// rendererEnvironmentKeys son las únicas variables que recibe el renderizador. El
// camino de `ipc` no lee ninguna para hablar el protocolo; PATH lo necesita un
// envoltorio con shebang y TMPDIR el directorio temporal de un decodificador.
// Todo lo demás —en particular cualquier credencial del usuario— se queda en el
// cliente.
var rendererEnvironmentKeys = []string{"PATH", "TMPDIR"}

// processIsolation declara que esta plataforma no aplica el aislamiento de
// Windows. No se simula: no hay Job Object, así que el hijo no tiene techo de
// memoria ni queda atado a la vida del cliente. Mientras no exista
// Landlock/seccomp (docs/renderer/security-validation.md §5.3) el cliente lo
// escribe en Isolation.Unavailable en vez de callarlo.
type processIsolation struct {
	unavailable string
}

func newProcessIsolation(int64) *processIsolation {
	return &processIsolation{unavailable: "this platform has no Job Objects: the renderer has no memory cap and does not die with the client"}
}

func (p *processIsolation) attach(*os.Process) error { return nil }

func (p *processIsolation) describe(report Isolation) Isolation {
	report.Unavailable = p.unavailable
	return report
}

func (p *processIsolation) release() {}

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
	// El grupo alcanza a los descendientes que un envoltorio dejó vivos. Si el
	// proceso no tiene grupo propio —una orden entregada por spawn no lo
	// crea— o el grupo ya desapareció, matar al proceso directamente; sobre
	// uno muerto, Kill no hace nada. El recurso directo solo se usa con el
	// proceso sin recolectar: después de Wait, ese pid puede pertenecer a otro
	// proceso y ahí no se toca.
	err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if err != nil && !errors.Is(err, os.ErrProcessDone) && cmd.ProcessState == nil {
		cmd.Process.Kill()
	}
}
