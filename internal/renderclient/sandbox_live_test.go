package renderclient

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Las pruebas en vivo contra el renderizador de Rust, con el confinamiento de
// Landlock aplicado por el propio hijo. Se omiten sin MAILRAIL_RENDERER para
// que `go test ./...` siga siendo ejecutable sin Rust:
//
//	MAILRAIL_RENDERER=mailrail-renderer-poc/target/debug/render-poc \
//	  go test ./internal/renderclient -run LiveSandboxed -count=1 -v
//
// El hijo real aplica el ruleset antes de leer el documento, así que el rechazo
// de un archivo fuera de la raíz lo emite el kernel y no una comparación de
// rutas de la aplicación (docs/renderer/security-validation.md §5.3).
func liveRendererBinary(t *testing.T) string {
	t.Helper()
	binary := os.Getenv("MAILRAIL_RENDERER")
	if binary == "" {
		t.Skip("set MAILRAIL_RENDERER to the render-poc binary to run the live sandbox tests")
	}
	binary = fromModuleRoot(t, binary)
	if _, err := os.Stat(binary); err != nil {
		t.Skipf("renderer binary is not usable: %v", err)
	}
	return binary
}

// sandboxedLiveClient devuelve un cliente con --root en todo el directorio
// temporal de la prueba y --sandbox-root en un subdirectorio. Esa separación
// es la que permite ver al kernel decir no donde la política de la aplicación
// (--root) dice sí.
func sandboxedLiveClient(t *testing.T) (*Client, string) {
	t.Helper()
	binary := liveRendererBinary(t)
	root := t.TempDir()
	client := &Client{
		Binary:      binary,
		Root:        root,
		SandboxRoot: filepath.Join(root, "doc"),
		ClientName:  "mailrail-render-client-sandbox-live",
	}
	t.Cleanup(func() { client.Close() })
	return client, root
}

func writeSandboxDocument(t *testing.T, root, sandbox, name, body string) string {
	t.Helper()
	if err := os.MkdirAll(sandbox, 0o700); err != nil {
		t.Fatalf("create the sandbox root: %v", err)
	}
	document := filepath.Join(sandbox, name)
	if err := os.WriteFile(document, []byte("<!doctype html><html><body>"+body+"</body></html>"), 0o600); err != nil {
		t.Fatalf("write the document: %v", err)
	}
	return document
}

func liveContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// TestLiveSandboxedRendererRendersADocumentInsideTheRoot: el documento dentro
// de la raíz se renderiza, con texto de verdad —las reglas del sandbox cubren
// también lo que el motor necesita para maquetar—.
func TestLiveSandboxedRendererRendersADocumentInsideTheRoot(t *testing.T) {
	client, root := sandboxedLiveClient(t)
	sandbox := filepath.Join(root, "doc")
	document := writeSandboxDocument(t, root, sandbox, "inside.html", `<p style="font-size:20px">mailrail-d10-sandbox-live-inside</p>`)
	ctx := liveContext(t)

	d, err := client.LoadDocument(ctx, document, Viewport{Width: 420, Height: 300}, 0)
	if err != nil {
		t.Fatalf("load_document inside the sandbox: %v", err)
	}
	layout, err := client.GetLayout(ctx, d.ID, Viewport{Width: 420, Height: 300}, 0)
	if err != nil {
		t.Fatalf("get_layout: %v", err)
	}
	if len(layout.TextRuns) == 0 {
		t.Fatal("the sandboxed renderer produced no text runs")
	}
	var text strings.Builder
	for _, run := range layout.TextRuns {
		text.WriteString(run.Text)
	}
	if !strings.Contains(text.String(), "mailrail-d10-sandbox-live-inside") {
		t.Fatalf("the sandboxed renderer did not compose the document: %q", text.String())
	}
	report := client.Sandbox()
	if !report.Active {
		t.Fatalf("the live session did not confirm the sandbox: %+v", report)
	}
	if report.Mechanism != "landlock" {
		t.Fatalf("Mechanism = %q, want landlock", report.Mechanism)
	}
	// La mitad de red también viaja con la bandera: el hijo real instaló el
	// filtro seccomp y el cliente lo declara en el informe.
	if !report.NetworkActive {
		t.Fatalf("the live session did not confirm the network half: %+v", report)
	}
	if report.NetworkMechanism != "seccomp" {
		t.Fatalf("NetworkMechanism = %q, want seccomp", report.NetworkMechanism)
	}
}

// TestLiveSandboxedRendererRefusesADocumentOutsideTheSandboxRoot: el documento
// está dentro del --root pero fuera del sandbox, y el rechazo lleva el error
// del kernel. Con el renderizador sin confinamiento el mismo archivo se lee
// (eso lo fija TestLiveSandboxedRendererRendersTheSameDocumentWithoutTheFlag).
func TestLiveSandboxedRendererRefusesADocumentOutsideTheSandboxRoot(t *testing.T) {
	client, root := sandboxedLiveClient(t)
	sandbox := filepath.Join(root, "doc")
	if err := os.MkdirAll(sandbox, 0o700); err != nil {
		t.Fatalf("create the sandbox root: %v", err)
	}
	document := filepath.Join(root, "outside.html")
	if err := os.WriteFile(document, []byte("<!doctype html><html><body><p>fuera</p></body></html>"), 0o600); err != nil {
		t.Fatalf("write the outside document: %v", err)
	}
	ctx := liveContext(t)

	_, err := client.LoadDocument(ctx, document, Viewport{Width: 420, Height: 300}, 0)
	if err == nil {
		t.Fatal("the kernel allowed a document outside the sandbox root")
	}
	api, ok := err.(*APIError)
	if !ok {
		t.Fatalf("the refusal is not a protocol error: %v", err)
	}
	if api.Code != "document_not_found" {
		t.Fatalf("the refusal names %q, want document_not_found", api.Code)
	}
	if !strings.Contains(api.Message, "Permission denied (os error 13)") {
		t.Fatalf("the refusal does not carry the kernel error: %q", api.Message)
	}
	if !strings.Contains(api.Message, "outside.html") {
		t.Fatalf("the refusal does not name the refused path: %q", api.Message)
	}
}

// TestLiveSandboxedRendererRefusesTheFileTheDocumentAsksForOutsideTheRoot: el
// documento pide una imagen que el mapa resuelve fuera de la raíz, junto a
// otra que el mapa resuelve dentro. La de dentro se entrega; la de fuera no
// llega con ni un byte, porque la denegación la emite el kernel: el camino de
// aplicación no se interponía —el mapa no conoce raíces—.
func TestLiveSandboxedRendererRefusesTheFileTheDocumentAsksForOutsideTheRoot(t *testing.T) {
	client, root := sandboxedLiveClient(t)
	sandbox := filepath.Join(root, "doc")
	if err := os.MkdirAll(sandbox, 0o700); err != nil {
		t.Fatalf("create the sandbox root: %v", err)
	}
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatalf("create the outside directory: %v", err)
	}
	inside := fakeImagePNG(8, 5)
	if err := os.WriteFile(filepath.Join(sandbox, "inside.png"), inside, 0o600); err != nil {
		t.Fatalf("write the inside image: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.png"), []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, 0o600); err != nil {
		t.Fatalf("write the secret: %v", err)
	}
	mapPath := filepath.Join(sandbox, "map.tsv")
	if err := os.WriteFile(mapPath, []byte("/inside.png\tinside.png\n/secret.png\t../outside/secret.png\n"), 0o600); err != nil {
		t.Fatalf("write the map: %v", err)
	}
	document := writeSandboxDocument(t, root, sandbox, "with-image.html", `<img src="/inside.png"><img src="/secret.png"><p>x</p>`)

	// La bandera del mapa no es una opción del cliente, así que la prueba la
	// añade a la línea de órdenes construida por el propio cliente: el hijo
	// real sigue siendo el que arranca el cliente, con su pid y su sandbox.
	base := client.buildCommand
	client.spawn = func(ctx context.Context) (*exec.Cmd, error) {
		cmd, err := base(ctx, true)
		if err != nil {
			return nil, err
		}
		cmd.Args = append(cmd.Args, "--map", mapPath)
		return cmd, nil
	}
	ctx := liveContext(t)

	d, err := client.LoadDocument(ctx, document, Viewport{Width: 420, Height: 300}, 0)
	if err != nil {
		t.Fatalf("load_document: %v", err)
	}
	layout, err := client.GetLayout(ctx, d.ID, Viewport{Width: 420, Height: 300}, 0)
	if err != nil {
		t.Fatalf("get_layout: %v", err)
	}
	delivered, refused := false, false
	for _, image := range layout.Images {
		switch {
		case strings.Contains(image.Src, "/inside.png"):
			if !image.Available {
				t.Fatalf("the image inside the root was not delivered: %+v", image)
			}
			delivered = true
		case strings.Contains(image.Src, "/secret.png"):
			if image.Available || image.Bytes != nil {
				t.Fatalf("the image outside the root was delivered: %+v", image)
			}
			refused = true
		}
	}
	if !delivered || !refused {
		t.Fatalf("the document did not ask for both images: %+v", layout.Images)
	}
}

// TestLiveSandboxedRendererRendersTheSameDocumentWithoutTheFlag fija que el
// cambio es opt-in: sin SandboxRoot el mismo hijo lee lo que el --root le
// deja, exactamente como hoy.
func TestLiveSandboxedRendererRendersTheSameDocumentWithoutTheFlag(t *testing.T) {
	binary := liveRendererBinary(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "doc"), 0o700); err != nil {
		t.Fatalf("create the would-be sandbox root: %v", err)
	}
	document := filepath.Join(root, "outside.html")
	if err := os.WriteFile(document, []byte("<!doctype html><html><body><p style=\"font-size:20px\">mailrail-d10-sandbox-live-without-flag</p></body></html>"), 0o600); err != nil {
		t.Fatalf("write the document: %v", err)
	}
	client := &Client{Binary: binary, Root: root, ClientName: "mailrail-render-client-sandbox-live"}
	t.Cleanup(func() { client.Close() })
	ctx := liveContext(t)

	d, err := client.LoadDocument(ctx, document, Viewport{Width: 420, Height: 300}, 0)
	if err != nil {
		t.Fatalf("load_document without the sandbox flag: %v", err)
	}
	layout, err := client.GetLayout(ctx, d.ID, Viewport{Width: 420, Height: 300}, 0)
	if err != nil {
		t.Fatalf("get_layout: %v", err)
	}
	var text strings.Builder
	for _, run := range layout.TextRuns {
		text.WriteString(run.Text)
	}
	if !strings.Contains(text.String(), "mailrail-d10-sandbox-live-without-flag") {
		t.Fatalf("the unsandboxed renderer did not read the file: %q", text.String())
	}
	report := client.Sandbox()
	if report.Requested || report.Active {
		t.Fatalf("the report claims a sandbox nobody requested: %+v", report)
	}
}
