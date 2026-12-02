package renderclient

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// isolatedClient arranca el doble de pruebas por la ruta del renderizador real:
// command() construye la línea de órdenes y el entorno, y ensure() crea el
// trabajo antes de Start y se lo asigna después. No sustituye spawn, así que lo
// que observe el hijo es lo que el cliente aplica de verdad.
func isolatedClient(t *testing.T, config fakeConfig) *Client {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatalf("test binary path: %v", err)
	}
	client := &Client{
		Binary:         binary,
		Root:           t.TempDir(),
		ExtraArgs:      append([]string{"-test.run=^$"}, fakeArgs(config)...),
		ClientName:     "mailrail-render-client-isolation-test",
		RequestTimeout: 10 * time.Second,
	}
	t.Cleanup(func() { client.Close() })
	return client
}

func readFakeObservation(t *testing.T, logPath string) fakeObservation {
	t.Helper()
	raw, err := os.ReadFile(fakeObservationPath(logPath))
	if err != nil {
		t.Fatalf("read the child's observation: %v", err)
	}
	var observation fakeObservation
	if err := json.Unmarshal(raw, &observation); err != nil {
		t.Fatalf("decode the child's observation %q: %v", raw, err)
	}
	return observation
}

func loadIsolated(t *testing.T, client *Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := client.LoadDocument(ctx, "fixtures/fake.html", Viewport{Width: 200, Height: 100}, 0); err != nil {
		t.Fatalf("load_document on the isolated child: %v", err)
	}
}

// TestSpawnedRendererGetsOnlyTheAllowlistedEnvironment prueba que el hijo no
// hereda el entorno del cliente: la centinela existe en el proceso de pruebas y
// no aparece en el entorno que el hijo informa de sí mismo
// (docs/renderer/security-validation.md §5.1).
func TestSpawnedRendererGetsOnlyTheAllowlistedEnvironment(t *testing.T) {
	const sentinel = "MAILRAIL_D10_SENTINEL"
	t.Setenv(sentinel, "d10-sentinel-value")
	logPath := filepath.Join(t.TempDir(), "child.log")
	client := isolatedClient(t, fakeConfig{mode: "observe", logPath: logPath})
	loadIsolated(t, client)
	observation := readFakeObservation(t, logPath)

	// La centinela tiene que estar en el padre, o la prueba pasaría en el vacío.
	if os.Getenv(sentinel) != "d10-sentinel-value" {
		t.Fatalf("the test process does not export %s", sentinel)
	}
	allowed := make(map[string]bool, len(rendererEnvironmentKeys))
	for _, key := range rendererEnvironmentKeys {
		allowed[key] = true
	}
	for _, entry := range observation.Environment {
		name, value, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("the child reported a malformed environment entry %q", entry)
		}
		if name == sentinel {
			t.Fatalf("the child inherited %s=%s from the client", name, value)
		}
		if !allowed[name] {
			t.Fatalf("the child inherited %q, which is not on the allowlist %v", entry, rendererEnvironmentKeys)
		}
	}
	// Y recibe exactamente las variables de la lista que el cliente tiene, ni una
	// más ni una de menos.
	wanted := 0
	for _, key := range rendererEnvironmentKeys {
		if _, ok := os.LookupEnv(key); ok {
			wanted++
		}
	}
	if len(observation.Environment) != wanted {
		t.Fatalf("the child got %v, want the %d allowlisted variables the client has", observation.Environment, wanted)
	}
	if parent := len(os.Environ()); parent <= len(observation.Environment) {
		t.Fatalf("the client has %d variables and the child %d: the environment was not reduced", parent, len(observation.Environment))
	}
	t.Logf("child environment: %d variables out of the client's %d: %v", len(observation.Environment), len(os.Environ()), observation.Environment)
}

// TestTheChildReadsAFileOutsideTheConfiguredRoot fija el límite que D.10 todavía
// no tiene: el cliente Go no confina el sistema de archivos, así que el hijo lee
// un archivo que no está bajo el --root configurado, igual que el renderizador
// de Rust (docs/renderer/security-validation.md §5.2). Si algún día hay
// AppContainer o Landlock, esta prueba tiene que pasar a esperar un fallo.
func TestTheChildReadsAFileOutsideTheConfiguredRoot(t *testing.T) {
	const marker = "mailrail-d10-outside-the-configured-root"
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside.txt")
	if err := os.WriteFile(outside, []byte(marker+"\n"), 0o600); err != nil {
		t.Fatalf("write the file outside the root: %v", err)
	}
	logPath := filepath.Join(t.TempDir(), "child.log")
	client := isolatedClient(t, fakeConfig{mode: "observe", logPath: logPath, path: outside})
	if filepath.Clean(client.Root) == filepath.Clean(outsideDir) {
		t.Fatalf("the configured root %q is the file's own directory, so the test proves nothing", client.Root)
	}
	loadIsolated(t, client)
	observation := readFakeObservation(t, logPath)
	if observation.ReadPath != outside {
		t.Fatalf("the child read %q, want %q", observation.ReadPath, outside)
	}
	if observation.ReadError != "" {
		t.Fatalf("the child could not read %s: %s", outside, observation.ReadError)
	}
	if !strings.Contains(observation.ReadContent, marker) {
		t.Fatalf("the child read %q, which does not contain the marker", observation.ReadContent)
	}
}

const probeClientMarker = "mailrail-fake-client-probe"

func parseProbeConfig(args []string) (fakeConfig, bool) {
	return parseMarkedArgs(args, probeClientMarker)
}

// fakeClientProbe es un cliente simulado: arranca un renderizador que deja de
// leer su entrada tras initialize, escribe el pid del hijo donde el test lo lea y
// muere sin cerrar el cliente. Nada de lo que hace mata al hijo por sí solo, así
// que si sobrevive al proceso es porque ningún trabajo lo ata al cliente.
func fakeClientProbe(config fakeConfig) int {
	binary, err := os.Executable()
	if err != nil {
		return 2
	}
	client := &Client{
		Binary:         binary,
		ExtraArgs:      append([]string{"-test.run=^$"}, fakeArgs(fakeConfig{mode: "hold", logPath: config.logPath})...),
		RequestTimeout: 10 * time.Second,
		ClientName:     "mailrail-render-client-probe",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.ensure(ctx); err != nil {
		return 3
	}
	pid := client.PID()
	if pid == 0 {
		return 4
	}
	if err := os.WriteFile(config.path, []byte(strconv.Itoa(pid)), 0o600); err != nil {
		return 5
	}
	// Espera la señal del test: ya abrió un handle sobre el hijo y puede observar
	// lo que pasa cuando este proceso desaparece sin cerrar el cliente.
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, statErr := os.Stat(config.path + ".go"); statErr == nil {
			return 0
		}
		if time.Now().After(deadline) {
			return 6
		}
		time.Sleep(10 * time.Millisecond)
	}
}
