//go:build windows

package renderclient

import (
	"os"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

// rendererEnvironmentKeys son las únicas variables que recibe el renderizador. El
// camino de `ipc` no lee ninguna para hablar el protocolo; estas son las que el
// cargador de Windows y un decodificador de imágenes pueden necesitar. Todo lo
// demás —en particular cualquier credencial del usuario— se queda en el cliente.
var rendererEnvironmentKeys = []string{"SystemRoot", "windir", "TEMP", "TMP"}

// jobObjectBasicAccountingInformation refleja JOBOBJECT_BASIC_ACCOUNTING_INFORMATION,
// que x/sys/windows no declara.
type jobObjectBasicAccountingInformation struct {
	TotalUserTime             int64
	TotalKernelTime           int64
	ThisPeriodTotalUserTime   int64
	ThisPeriodTotalKernelTime int64
	TotalPageFaultCount       uint32
	TotalProcesses            uint32
	ActiveProcesses           uint32
	TotalTerminatedProcesses  uint32
}

// processIsolation es el Job Object del hijo: techo de memoria comprometida y
// kill-on-close. Si el sistema no acepta el trabajo, `unavailable` dice por qué y
// el cliente sigue sin él: lo declara en Isolation en vez de callarlo.
type processIsolation struct {
	job         windows.Handle
	unavailable string
}

// newProcessIsolation crea el trabajo antes de que el proceso exista: los límites
// se fijan sobre un trabajo vacío, así que el hijo nace ya acotado en cuanto se
// asigna.
func newProcessIsolation(memoryLimit int64) *processIsolation {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return &processIsolation{unavailable: "CreateJobObject: " + err.Error()}
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if memoryLimit > 0 {
		info.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY
		info.ProcessMemoryLimit = uintptr(memoryLimit)
	}
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err != nil {
		windows.CloseHandle(job)
		return &processIsolation{unavailable: "SetInformationJobObject: " + err.Error()}
	}
	return &processIsolation{job: job}
}

// attach mete el proceso recién arrancado en el trabajo. Se llama justo después
// de Start: entre uno y otro el hijo corre sin techo, una ventana de
// microsegundos que os/exec no permite cerrar porque no expone CREATE_SUSPENDED.
func (p *processIsolation) attach(process *os.Process) error {
	if p == nil || p.job == 0 || process == nil {
		return nil
	}
	handle, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(process.Pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	return windows.AssignProcessToJobObject(p.job, handle)
}

// describe consulta los límites y el censo del trabajo al sistema operativo, no
// los devuelve de la petición: si la asignación no ocurrió, Processes es cero.
func (p *processIsolation) describe(report Isolation) Isolation {
	if p == nil || p.job == 0 {
		if p != nil {
			report.Unavailable = p.unavailable
		}
		return report
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	err := windows.QueryInformationJobObject(p.job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil)
	if err != nil {
		report.Unavailable = "QueryInformationJobObject: " + err.Error()
		return report
	}
	flags := info.BasicLimitInformation.LimitFlags
	report.JobObject = true
	report.KillOnClose = flags&windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE != 0
	if flags&windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY != 0 {
		report.MemoryLimitBytes = int64(info.ProcessMemoryLimit)
	}
	var accounting jobObjectBasicAccountingInformation
	err = windows.QueryInformationJobObject(p.job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil)
	if err != nil {
		report.Unavailable = "QueryInformationJobObject: " + err.Error()
		return report
	}
	report.Processes = accounting.ActiveProcesses
	return report
}

// release cierra el handle del trabajo. Con kill-on-close, cerrarlo mata a
// cualquier hijo que siguiera dentro.
func (p *processIsolation) release() {
	if p == nil || p.job == 0 {
		return
	}
	windows.CloseHandle(p.job)
	p.job = 0
}

// isolate no hace nada en Windows: la contención la hace el Job Object.
func isolate(*exec.Cmd) {}

func terminate(cmd *exec.Cmd) {
	if cmd.Process != nil {
		cmd.Process.Kill()
	}
}
