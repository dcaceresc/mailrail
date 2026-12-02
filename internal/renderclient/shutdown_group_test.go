//go:build unix

package renderclient

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// processAlive pregunta al sistema si el proceso sigue vivo: Signal(0) falla con
// ESRCH cuando ya no existe y con EPERM cuando vive pero no es nuestro.
func processAlive(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = process.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, syscall.EPERM)
}

// TestShutdownKillsADescendantOfAWrapperThatExitsOnItsOwn cubre la fuga de
// descendientes del cierre: un envoltorio que lanza un ayudante y sale dentro
// del plazo de gracia no debe dejarlo vivo. El grupo de procesos es lo que
// alcanza al ayudante, así que la prueba mira si el proceso sigue vivo en el
// sistema y no una llamada interna. En Windows el Job Object cubre a los
// descendientes y lo cubren las pruebas de trabajo del paquete.
func TestShutdownKillsADescendantOfAWrapperThatExitsOnItsOwn(t *testing.T) {
	testBinary, err := os.Executable()
	if err != nil {
		t.Fatalf("resolve test binary: %v", err)
	}
	temp := t.TempDir()
	logPath := filepath.Join(temp, "requests.log")
	pidPath := filepath.Join(temp, "descendant.pid")
	scriptPath := filepath.Join(temp, "wrapper-renderer.sh")
	script := "#!/bin/sh\n" +
		"sleep 60 >/dev/null 2>&1 &\n" +
		"echo \"$!\" > " + strconv.Quote(pidPath) + "\n" +
		"exec " + strconv.Quote(testBinary) + " '-test.run=^$' " + fakeRendererMarker + " '' " + strconv.Quote(logPath) + "\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write wrapper renderer: %v", err)
	}
	client := &Client{
		Binary:         scriptPath,
		RequestTimeout: 10 * time.Second,
	}
	t.Cleanup(func() { client.Close() })

	ctx := context.Background()
	if _, err := client.LoadDocument(ctx, "fixtures/fake.html", Viewport{Width: 200, Height: 100}, 0); err != nil {
		t.Fatalf("load_document: %v", err)
	}
	raw, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatalf("read descendant pid: %v", err)
	}
	descendantPID, err := strconv.Atoi(string(raw[:len(raw)-1]))
	if err != nil {
		t.Fatalf("parse descendant pid %q: %v", raw, err)
	}
	if !processAlive(descendantPID) {
		t.Fatalf("fixture: the descendant %d was not alive before shutdown", descendantPID)
	}

	start := time.Now()
	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown of a wrapper that exits on its own: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for processAlive(descendantPID) {
		if time.Now().After(deadline) {
			t.Fatalf("the descendant %d of the wrapper renderer survived shutdown by %v", descendantPID, time.Since(start))
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("the descendant %d was gone %v after Shutdown", descendantPID, time.Since(start))
}
