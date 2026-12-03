package renderclient

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestTheClientPassesTheSandboxFlagWhenTheRendererAdvertisesIt prueba el camino
// completo del opt-in (docs/renderer/security-validation.md §5.3): el cliente
// sondea sin la bandera, ve `features.sandbox.supported` en initialize, la
// vuelve a arrancar con --sandbox-root y solo entonces sirve un documento. El
// registro del doble prueba que la bandera viajó en la línea de órdenes de un
// proceso, no en un campo que nadie envía.
func TestTheClientPassesTheSandboxFlagWhenTheRendererAdvertisesIt(t *testing.T) {
	sandboxRoot := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "child.log")
	client := isolatedClient(t, fakeConfig{mode: "sandbox", logPath: logPath})
	client.SandboxRoot = sandboxRoot
	loadIsolated(t, client)

	report := client.Sandbox()
	if !report.Requested || !report.Supported || !report.Active {
		t.Fatalf("the client did not surface the confirmed sandbox: %+v", report)
	}
	if report.Mechanism != "landlock" {
		t.Fatalf("Mechanism = %q, want landlock", report.Mechanism)
	}
	if !report.NetworkActive || report.NetworkMechanism != "seccomp" {
		t.Fatalf("the report does not surface the network half: %+v", report)
	}
	if report.ABIVersion == 0 {
		t.Fatalf("the report has no kernel ABI version: %+v", report)
	}
	if filepath.Clean(report.Root) != filepath.Clean(sandboxRoot) {
		t.Fatalf("Root = %q, want %q", report.Root, sandboxRoot)
	}

	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read the child log: %v", err)
	}
	sentinel := "sandbox-root=" + sandboxRoot
	if !strings.Contains(string(log), sentinel) {
		t.Fatalf("the child log %q does not record the flag %q", string(log), sentinel)
	}
	initializes := strings.Count(string(log), "initialize")
	if initializes < 2 {
		t.Fatalf("the client sent %d initialize requests, want at least the probe and the sandboxed session", initializes)
	}
}

// TestTheClientRefusesToRenderUnsandboxedWhenTheRendererCannotSandbox: un
// renderizador que no declara el mecanismo no es servible cuando se pidió un
// sandbox. El cliente no sirve un render sin confinamiento fingiendo que hay
// sandbox: devuelve el error, y el llamador cae a su fallback documentado.
func TestTheClientRefusesToRenderUnsandboxedWhenTheRendererCannotSandbox(t *testing.T) {
	client := isolatedClient(t, fakeConfig{mode: "nosandbox", logPath: filepath.Join(t.TempDir(), "child.log")})
	client.SandboxRoot = t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	_, err := client.LoadDocument(ctx, "fixtures/fake.html", Viewport{Width: 200, Height: 100}, 0)
	if err == nil {
		t.Fatal("the client served a document without the requested sandbox")
	}
	if !strings.Contains(err.Error(), "cannot apply the requested sandbox") {
		t.Fatalf("the error does not name the missing sandbox: %v", err)
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("the error is not an ErrUnavailable, so the caller cannot fall back: %v", err)
	}
	report := client.Sandbox()
	if !report.Requested || report.Supported || report.Active {
		t.Fatalf("the report must not claim an enforced sandbox: %+v", report)
	}
	if !strings.Contains(report.Unavailable, "landlock") {
		t.Fatalf("the report does not say why the sandbox is missing: %+v", report)
	}
}

// TestTheClientRefusesToRenderWhenTheNetworkHalfIsNotConfirmed: el sandbox es
// archivos y red. Un renderizador que confirma el confinamiento de archivos
// (Landlock) pero no declara ni confirma la mitad de red (seccomp) no es
// servible cuando se pidió un sandbox: el cliente lo descarta y devuelve el
// mismo ErrUnavailable de siempre, con el motivo nombrado.
func TestTheClientRefusesToRenderWhenTheNetworkHalfIsNotConfirmed(t *testing.T) {
	client := isolatedClient(t, fakeConfig{mode: "nonetwork", logPath: filepath.Join(t.TempDir(), "child.log")})
	client.SandboxRoot = t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	_, err := client.LoadDocument(ctx, "fixtures/fake.html", Viewport{Width: 200, Height: 100}, 0)
	if err == nil {
		t.Fatal("the client served a document without the network half of the sandbox")
	}
	if !strings.Contains(err.Error(), "network part of the sandbox") {
		t.Fatalf("the error does not name the missing network half: %v", err)
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("the error is not an ErrUnavailable, so the caller cannot fall back: %v", err)
	}
	report := client.Sandbox()
	if !report.Requested || !report.Supported || report.Active || report.NetworkActive {
		t.Fatalf("the report must not claim an enforced sandbox: %+v", report)
	}
	if report.Mechanism != "landlock" {
		t.Fatalf("the file mechanism was declared: %+v", report)
	}
	if !strings.Contains(report.Unavailable, "network part") {
		t.Fatalf("the report does not say why the sandbox is missing: %+v", report)
	}
}

// TestTheSandboxStaysOffUnlessRequested fija el opt-in: sin SandboxRoot el
// cliente habla con el renderizador como siempre, en una sola sesión, y el
// informe dice que el confinamiento no se pidió.
func TestTheSandboxStaysOffUnlessRequested(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "child.log")
	client := isolatedClient(t, fakeConfig{mode: "sandbox", logPath: logPath})
	loadIsolated(t, client)

	report := client.Sandbox()
	if report.Requested || report.Active {
		t.Fatalf("the client requested nothing, so nothing can be active: %+v", report)
	}
	if !strings.Contains(report.Unavailable, "was not requested") {
		t.Fatalf("the report does not say the sandbox was not requested: %+v", report)
	}
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read the child log: %v", err)
	}
	if strings.Contains(string(log), "sandbox-root=") {
		t.Fatalf("the flag traveled without being requested: %q", string(log))
	}
	if strings.Count(string(log), "initialize") != 1 {
		t.Fatalf("the probe phase ran without a sandbox request: %q", string(log))
	}
}
