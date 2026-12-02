//go:build windows

package renderclient

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// stillActive es STILL_ACTIVE: el código de salida de un proceso que sigue vivo.
const stillActive = 259

var (
	kernel32Handle     = windows.NewLazySystemDLL("kernel32.dll")
	isProcessInJobProc = kernel32Handle.NewProc("IsProcessInJob")
)

// TestTheChildIsAssignedToAJobObject prueba que el proceso renderizador vive en un
// Job Object con techo de memoria y kill-on-close, y que el sistema lo confirma:
// los límites y el censo se consultan al trabajo, y además se pregunta por el pid
// del hijo sin pasar por el informe del cliente
// (docs/renderer/security-validation.md §5.1).
func TestTheChildIsAssignedToAJobObject(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "child.log")
	client := isolatedClient(t, fakeConfig{mode: "observe", logPath: logPath})
	loadIsolated(t, client)

	report := client.Isolation()
	if report.Unavailable != "" {
		t.Fatalf("the job object is unavailable: %s", report.Unavailable)
	}
	if !report.JobObject {
		t.Fatal("the child is not in a job object")
	}
	if !report.KillOnClose {
		t.Fatal("the job does not have kill-on-close")
	}
	if report.MemoryLimitBytes != DefaultMemoryLimitBytes {
		t.Fatalf("the job caps memory at %d bytes, want %d", report.MemoryLimitBytes, DefaultMemoryLimitBytes)
	}
	if report.Processes != 1 {
		t.Fatalf("the job holds %d processes, want the one child", report.Processes)
	}
	if !processInAJob(t, client.PID()) {
		t.Fatalf("the system does not report pid %d inside any job object", client.PID())
	}
	t.Logf("pid %d in a job: %+v", client.PID(), report)
}

func processInAJob(t *testing.T, pid int) bool {
	t.Helper()
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatalf("open pid %d: %v", pid, err)
	}
	defer windows.CloseHandle(handle)
	var inJob int32
	// Un handle de trabajo nulo pregunta si el proceso está en cualquier trabajo.
	result, _, err := isProcessInJobProc.Call(uintptr(handle), 0, uintptr(unsafe.Pointer(&inJob)))
	if result == 0 {
		t.Fatalf("IsProcessInJob for pid %d: %v", pid, err)
	}
	return inJob != 0
}

// TestTheMemoryCapKillsARendererThatExceedsIt prueba que el techo es real, no un
// número guardado: el mismo doble que responde bajo el techo por defecto muere
// antes de responder con 64 MiB, porque reserva 256 MiB
// (docs/renderer/security-validation.md §5.1).
func TestTheMemoryCapKillsARendererThatExceedsIt(t *testing.T) {
	const cap = 64 << 20
	logPath := filepath.Join(t.TempDir(), "limited.log")
	limited := isolatedClient(t, fakeConfig{mode: "greedy", logPath: logPath})
	limited.MemoryLimitBytes = cap
	if report := limited.Isolation(); report.MemoryLimitBytes != cap {
		t.Fatalf("the job caps memory at %d bytes, want %d", report.MemoryLimitBytes, cap)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, err := limited.LoadDocument(ctx, "fixtures/fake.html", Viewport{Width: 200, Height: 100}, 0)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("load_document with a %d MiB cap on a child that commits 256 MiB = %v, want ErrUnavailable", cap>>20, err)
	}

	// El control: el mismo doble, con el techo por defecto, contesta. Sin él esta
	// prueba pasaría aunque el doble fallara por otra razón.
	control := isolatedClient(t, fakeConfig{mode: "greedy", logPath: filepath.Join(t.TempDir(), "control.log")})
	loadIsolated(t, control)
}

// TestTheChildDoesNotSurviveTheClientProcess prueba el kill-on-close desde fuera:
// un cliente simulado arranca un hijo que deja de leer su entrada y muere sin
// cerrar la sesión. Nada de lo que hace mata al hijo por sí solo, así que si
// sobrevive al proceso es porque ningún trabajo lo ata al cliente.
func TestTheChildDoesNotSurviveTheClientProcess(t *testing.T) {
	directory := t.TempDir()
	pidPath := filepath.Join(directory, "child.pid")
	logPath := filepath.Join(directory, "child.log")
	binary, err := os.Executable()
	if err != nil {
		t.Fatalf("test binary path: %v", err)
	}
	probe := exec.Command(binary, "-test.run=^$", probeClientMarker, "", logPath, pidPath)
	if err := probe.Start(); err != nil {
		t.Fatalf("start the simulated client: %v", err)
	}
	t.Cleanup(func() {
		if probe.Process != nil {
			probe.Process.Kill()
			probe.Wait()
		}
	})
	rawPID := waitForFile(t, pidPath, 60*time.Second)
	pid, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if err != nil || pid <= 0 {
		t.Fatalf("the simulated client reported pid %q: %v", rawPID, err)
	}
	// El handle se abre mientras el cliente sigue vivo y se mantiene abierto: es
	// lo que se espera, y mientras vive Windows no reutiliza el pid, así que
	// ningún otro proceso puede simular que el hijo sigue en pie.
	child, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatalf("open the child %d while the client is alive: %v", pid, err)
	}
	defer windows.CloseHandle(child)
	var code uint32
	if err := windows.GetExitCodeProcess(child, &code); err != nil {
		t.Fatalf("exit code of the child %d: %v", pid, err)
	}
	if code != stillActive {
		t.Fatalf("the child %d already exited with %d before the client died: the test would prove nothing", pid, code)
	}
	// El test ya tiene el handle: el cliente puede morir.
	if err := os.WriteFile(pidPath+".go", nil, 0o600); err != nil {
		t.Fatalf("release the simulated client: %v", err)
	}
	if err := probe.Wait(); err != nil {
		t.Fatalf("the simulated client failed: %v", err)
	}
	started := time.Now()
	event, err := windows.WaitForSingleObject(child, 5000)
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("wait for the child %d: %v", pid, err)
	}
	if event != windows.WAIT_OBJECT_0 {
		windows.TerminateProcess(child, 1)
		t.Fatalf("the child %d survived the client process for %s (wait event %#x)", pid, elapsed.Round(time.Millisecond), event)
	}
	t.Logf("the child %d died %s after the client process exited without closing the session", pid, elapsed.Round(time.Millisecond))
}

// TestReleaseClosesTheJobHandle fija lo que libera el aislamiento: release()
// cierra el handle del trabajo, y es lo que los caminos tempranos de ensure()
// deben llamar para no dejarlo abierto
// (docs/renderer/security-validation.md §5.1).
func TestReleaseClosesTheJobHandle(t *testing.T) {
	isolation := newProcessIsolation(DefaultMemoryLimitBytes)
	if isolation.unavailable != "" {
		t.Fatalf("the test system refused a job: %s", isolation.unavailable)
	}
	if isolation.job == 0 {
		t.Fatal("no job handle was created")
	}
	isolation.release()
	if isolation.job != 0 {
		t.Fatal("the job handle was not closed")
	}
}

// TestANegativeMemoryLimitLeavesTheCapOffButKeepsTheJob fija la semántica
// prevista de un límite negativo: desactiva el techo de memoria y conserva el
// trabajo con kill-on-close. El informe lo dice: MemoryLimitBytes cero con
// Unavailable vacío.
func TestANegativeMemoryLimitLeavesTheCapOffButKeepsTheJob(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "child.log")
	client := isolatedClient(t, fakeConfig{mode: "observe", logPath: logPath})
	client.MemoryLimitBytes = -1
	loadIsolated(t, client)
	report := client.Isolation()
	if report.Unavailable != "" {
		t.Fatalf("the job object is unavailable: %s", report.Unavailable)
	}
	if !report.JobObject {
		t.Fatal("a negative limit dropped the job object")
	}
	if !report.KillOnClose {
		t.Fatal("a negative limit dropped kill-on-close")
	}
	if report.MemoryLimitBytes != 0 {
		t.Fatalf("a negative limit produced a cap of %d bytes, want no cap", report.MemoryLimitBytes)
	}
}

func waitForFile(t *testing.T, path string, timeout time.Duration) []byte {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		content, err := os.ReadFile(path)
		if err == nil && len(content) > 0 {
			return content
		}
		if time.Now().After(deadline) {
			t.Fatalf("nothing wrote %s within %s: %v", path, timeout, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
