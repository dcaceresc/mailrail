package renderclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeClient arranca una orden que reejecuta este binario de pruebas como
// renderizador falso y devuelve el registro de solicitudes que escribe.
func fakeClient(t *testing.T, mode string) (*Client, string) {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "requests.log")
	client := &Client{
		Binary:         "fake-renderer",
		RequestTimeout: 2 * time.Second,
		ClientName:     "mailrail-render-client-test",
	}
	client.spawn = func(context.Context) (*exec.Cmd, error) {
		binary, err := os.Executable()
		if err != nil {
			return nil, err
		}
		args := append([]string{"-test.run=^$"}, fakeArgs(fakeConfig{mode: mode, logPath: logPath})...)
		return exec.Command(binary, args...), nil
	}
	t.Cleanup(func() { client.Close() })
	return client, logPath
}

func loggedOperations(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read request log: %v", err)
	}
	return strings.Fields(string(raw))
}

func TestClientWalksTheDocumentedSession(t *testing.T) {
	client, logPath := fakeClient(t, "")
	ctx := context.Background()
	viewport := Viewport{Width: 200, Height: 100}

	document, err := client.LoadDocument(ctx, "fixtures/fake.html", viewport, 0)
	if err != nil {
		t.Fatalf("load_document: %v", err)
	}
	if document.ID != 7 || document.Kind != "html" {
		t.Fatalf("document = %+v", document)
	}
	if document.Summary.Page.Height != 300 {
		t.Fatalf("summary = %+v", document.Summary)
	}
	layout, err := client.GetLayout(ctx, document.ID, viewport, 0)
	if err != nil {
		t.Fatalf("get_layout: %v", err)
	}
	if layout.DocumentID != 7 || len(layout.TextRuns) != 2 || layout.TextRuns[0].Text != "Hola" {
		t.Fatalf("layout = %+v", layout)
	}
	// El peso y la cursiva llegan por el mismo frame JSON que el resto de la
	// geometría: la primera tirada es cuerpo normal y la segunda es negrita
	// cursiva.
	if layout.TextRuns[0].Bold() || layout.TextRuns[0].IsItalic() {
		t.Fatalf("body run styled as %+v", layout.TextRuns[0])
	}
	if !layout.TextRuns[1].Bold() || !layout.TextRuns[1].IsItalic() {
		t.Fatalf("bold italic run styled as %+v", layout.TextRuns[1])
	}
	if len(layout.FocusableLinks()) != 1 {
		t.Fatalf("focusable links = %+v", layout.FocusableLinks())
	}
	links, err := client.GetLinks(ctx, document.ID)
	if err != nil {
		t.Fatalf("get_links: %v", err)
	}
	if len(links) != 2 {
		t.Fatalf("links = %+v", links)
	}
	images, err := client.GetImages(ctx, document.ID)
	if err != nil {
		t.Fatalf("get_images: %v", err)
	}
	if len(images) != 2 || images[0].Src != "cid:logo" || images[1].BlockedReason != "remote-blocked" {
		t.Fatalf("images = %+v", images)
	}
	hit, err := client.HitTest(ctx, document.ID, 20, 45)
	if err != nil {
		t.Fatalf("hit_test: %v", err)
	}
	if !hit.InViewport || hit.Link == nil || hit.Link.Href != "https://example.invalid/a" {
		t.Fatalf("hit inside the link = %+v", hit)
	}
	outside, err := client.HitTest(ctx, document.ID, -20, 45)
	if err != nil {
		t.Fatalf("hit_test outside: %v", err)
	}
	if outside.InViewport || outside.Link != nil {
		t.Fatalf("a hit outside the viewport invented a target: %+v", outside)
	}
	if _, err := client.Scroll(ctx, document.ID, 0, viewport); err != nil {
		t.Fatalf("scroll: %v", err)
	}
	if _, err := client.Resize(ctx, document.ID, Viewport{Width: 100, Height: 80}, 0); err != nil {
		t.Fatalf("resize: %v", err)
	}
	render, err := client.Render(ctx, document.ID, Viewport{Width: 120, Height: 60}, 0)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if render.Width != 120 || render.Height != 60 || render.Bytes != len(render.PNG) {
		t.Fatalf("render = %+v", render)
	}
	if len(render.SHA256) != 64 {
		t.Fatalf("render digest = %q", render.SHA256)
	}
	if err := client.ReleaseDocument(ctx, document.ID); err != nil {
		t.Fatalf("release_document: %v", err)
	}
	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	operations := loggedOperations(t, logPath)
	want := []string{"initialize", "load_document", "get_layout", "get_links", "get_images", "hit_test", "hit_test", "scroll", "resize", "render", "release_document", "shutdown"}
	if strings.Join(operations, ",") != strings.Join(want, ",") {
		t.Fatalf("operations = %v, want %v", operations, want)
	}
}

func TestClientRestartsAfterTheRendererDies(t *testing.T) {
	client, logPath := fakeClient(t, "crash_once")
	document, err := client.LoadDocument(context.Background(), "fixtures/fake.html", Viewport{Width: 200, Height: 100}, 0)
	if err != nil {
		t.Fatalf("load_document after a crash: %v", err)
	}
	if document.ID != 7 {
		t.Fatalf("document = %+v", document)
	}
	operations := loggedOperations(t, logPath)
	initialises := 0
	for _, op := range operations {
		if op == "initialize" {
			initialises++
		}
	}
	if initialises != 2 {
		t.Fatalf("initialize ran %d times over %v, want one per process", initialises, operations)
	}
}

func TestClientTimesOutAndIgnoresTheLateAnswer(t *testing.T) {
	client, _ := fakeClient(t, "slow")
	client.RequestTimeout = 50 * time.Millisecond
	ctx := context.Background()
	viewport := Viewport{Width: 200, Height: 100}
	if _, err := client.LoadDocument(ctx, "fixtures/fake.html", viewport, 0); err != nil {
		t.Fatalf("load_document: %v", err)
	}
	_, err := client.Render(ctx, 7, viewport, 0)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("render error = %v, want ErrTimeout", err)
	}
	// La respuesta del render llega después del tiempo límite. Debe descartarse por
	// id, para que la sesión siga funcionando.
	time.Sleep(300 * time.Millisecond)
	if _, err := client.GetLinks(ctx, 7); err != nil {
		t.Fatalf("the session did not survive a late answer: %v", err)
	}
}

func TestClientReportsAMissingBinaryAsUnavailable(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "render-poc")
	for name, client := range map[string]*Client{
		"missing file": {Binary: missing},
		"no binary":    {},
		"directory":    {Binary: t.TempDir()},
	} {
		t.Run(name, func(t *testing.T) {
			if err := client.Available(); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("Available() = %v, want ErrUnavailable", err)
			}
			_, err := client.LoadDocument(context.Background(), "fixtures/fake.html", Viewport{Width: 100, Height: 50}, 0)
			if !errors.Is(err, ErrUnavailable) {
				t.Fatalf("load_document = %v, want ErrUnavailable", err)
			}
		})
	}
}

func TestClientRefusesABrokenFrameAndNamesTheCause(t *testing.T) {
	client, logPath := fakeClient(t, "bad_magic")
	_, err := client.LoadDocument(context.Background(), "fixtures/fake.html", Viewport{Width: 200, Height: 100}, 0)
	if err == nil {
		t.Fatal("a frame with bad magic was accepted")
	}
	if !strings.Contains(err.Error(), "malformed_frame") {
		t.Fatalf("error %q does not name the frame refusal", err)
	}
	// Un flujo roto deja la sesión inservible: se reinició, y las dos sesiones
	// ofrecieron el protocolo.
	initialises := 0
	for _, op := range loggedOperations(t, logPath) {
		if op == "initialize" {
			initialises++
		}
	}
	if initialises != 2 {
		t.Fatalf("initialize ran %d times, want a restart", initialises)
	}
}

func TestClientKeepsTheSessionAfterAStructuredError(t *testing.T) {
	client, logPath := fakeClient(t, "refuse")
	ctx := context.Background()
	viewport := Viewport{Width: 200, Height: 100}
	if _, err := client.LoadDocument(ctx, "fixtures/fake.html", viewport, 0); err != nil {
		t.Fatalf("load_document: %v", err)
	}
	_, err := client.GetLayout(ctx, 7, viewport, 0)
	var api *APIError
	if !errors.As(err, &api) {
		t.Fatalf("get_layout error = %v, want *APIError", err)
	}
	if api.Code != "document_not_found" {
		t.Fatalf("error code = %q", api.Code)
	}
	if _, err := client.GetLinks(ctx, 7); err != nil {
		t.Fatalf("the session did not survive a structured error: %v", err)
	}
	operations := loggedOperations(t, logPath)
	if strings.Count(strings.Join(operations, ","), "initialize") != 1 {
		t.Fatalf("a structured error restarted the renderer: %v", operations)
	}
}

func TestClientRefusesAnAnswerForAnotherRequest(t *testing.T) {
	client, _ := fakeClient(t, "mismatch_id")
	_, err := client.LoadDocument(context.Background(), "fixtures/fake.html", Viewport{Width: 200, Height: 100}, 0)
	if err == nil || !strings.Contains(err.Error(), "answered request") {
		t.Fatalf("error = %v, want a refusal naming the wrong request id", err)
	}
}

func TestClientVerifiesTheRenderedBytesAgainstTheirMetadata(t *testing.T) {
	client, _ := fakeClient(t, "bad_digest")
	ctx := context.Background()
	viewport := Viewport{Width: 200, Height: 100}
	if _, err := client.LoadDocument(ctx, "fixtures/fake.html", viewport, 0); err != nil {
		t.Fatalf("load_document: %v", err)
	}
	_, err := client.Render(ctx, 7, viewport, 0)
	if err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("render error = %v, want a digest mismatch", err)
	}
}

func TestClientRefusesAFrameAboveItsLimit(t *testing.T) {
	client, _ := fakeClient(t, "big_response")
	client.MaxFrameBytes = 4096
	ctx := context.Background()
	viewport := Viewport{Width: 200, Height: 100}
	if _, err := client.LoadDocument(ctx, "fixtures/fake.html", viewport, 0); err != nil {
		t.Fatalf("load_document: %v", err)
	}
	_, err := client.GetLayout(ctx, 7, viewport, 0)
	if err == nil {
		t.Fatal("a frame above the limit was accepted")
	}
	if !strings.Contains(err.Error(), "frame_too_large") {
		t.Fatalf("error %q does not name the size limit", err)
	}
}

func TestClientRequiresTheOperationsItCalls(t *testing.T) {
	client, _ := fakeClient(t, "missing_op")
	_, err := client.LoadDocument(context.Background(), "fixtures/fake.html", Viewport{Width: 200, Height: 100}, 0)
	if err == nil || !strings.Contains(err.Error(), "did not offer") {
		t.Fatalf("error = %v, want a refusal of an incomplete renderer", err)
	}
}

func TestClientRefusesUntrustworthyGeometryFromTheEngine(t *testing.T) {
	for name, mode := range map[string]string{
		"control character":        "bad_geometry",
		"other viewport":           "viewport_mismatch",
		"weight outside the range": "bad_weight",
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := fakeClient(t, mode)
			ctx := context.Background()
			viewport := Viewport{Width: 200, Height: 100}
			if _, err := client.LoadDocument(ctx, "fixtures/fake.html", viewport, 0); err != nil {
				t.Fatalf("load_document: %v", err)
			}
			if _, err := client.GetLayout(ctx, 7, viewport, 0); err == nil {
				t.Fatal("untrustworthy geometry was accepted")
			}
		})
	}
}

// TestEnsureReleasesTheIsolationWhenAPipeFails recorre los tres caminos en que
// la creación de una tubería falla antes de Start: si ensure() retorna sin
// liberar el aislamiento, el trabajo —su handle en Windows— queda abierto para
// siempre. La prueba cuenta las liberaciones del camino temprano y exige una
// exacta (docs/renderer/security-validation.md §5.1).
func TestEnsureReleasesTheIsolationWhenAPipeFails(t *testing.T) {
	for name, setPipe := range map[string]func(*exec.Cmd){
		"stdin":  func(cmd *exec.Cmd) { cmd.Stdin = strings.NewReader("") },
		"stdout": func(cmd *exec.Cmd) { cmd.Stdout = io.Discard },
		"stderr": func(cmd *exec.Cmd) { cmd.Stderr = io.Discard },
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := fakeClient(t, "")
			client.spawn = func(context.Context) (*exec.Cmd, error) {
				binary, err := os.Executable()
				if err != nil {
					return nil, err
				}
				cmd := exec.Command(binary, "-test.run=^$")
				setPipe(cmd)
				return cmd, nil
			}
			releases := 0
			previous := releaseIsolation
			releaseIsolation = func(isolation *processIsolation) {
				releases++
				previous(isolation)
			}
			defer func() { releaseIsolation = previous }()
			_, err := client.LoadDocument(context.Background(), "fixtures/fake.html", Viewport{Width: 200, Height: 100}, 0)
			if err == nil || !errors.Is(err, ErrUnavailable) {
				t.Fatalf("load_document with a broken %s pipe = %v, want ErrUnavailable", name, err)
			}
			if !strings.Contains(err.Error(), "renderer "+name) {
				t.Fatalf("error %q does not name the broken %s pipe", err, name)
			}
			if releases != 1 {
				t.Fatalf("the failed %s pipe released the isolation %d times, want exactly 1: the job handle leaked", name, releases)
			}
		})
	}
}

// TestShutdownStopsWaitingWhenTheCallerCancels prueba que la espera del plazo de
// gracia respeta al llamador: los 2 s son un máximo, y una cancelación anterior
// hace volver de inmediato, matar al hijo y recolectarlo
// (docs/renderer/security-validation.md §5.1).
func TestShutdownStopsWaitingWhenTheCallerCancels(t *testing.T) {
	client, _ := fakeClient(t, "hang_after_shutdown")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := client.LoadDocument(ctx, "fixtures/fake.html", Viewport{Width: 200, Height: 100}, 0); err != nil {
		t.Fatalf("load_document: %v", err)
	}
	cancel()
	start := time.Now()
	err := client.Shutdown(ctx)
	elapsed := time.Since(start)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("shutdown with a cancelled context = %v, want context.Canceled", err)
	}
	if elapsed >= shutdownGrace {
		t.Fatalf("shutdown with a cancelled context took %s, the grace it was supposed to skip", elapsed)
	}
	if pid := client.PID(); pid != 0 {
		t.Fatalf("the client kept process %d after a cancelled shutdown", pid)
	}
}

func TestShutdownWaitsForARendererThatExitsOnItsOwn(t *testing.T) {
	// La salida del renderizador no es instantánea: el protocolo responde y el
	// proceso se retira después. Matarlo en ese hueco convierte un cierre limpio en
	// «exit status 1».
	client, _ := fakeClient(t, "slow_exit")
	ctx := context.Background()
	if _, err := client.LoadDocument(ctx, "fixtures/fake.html", Viewport{Width: 200, Height: 100}, 0); err != nil {
		t.Fatalf("load_document: %v", err)
	}
	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown of a renderer that takes 100 ms to exit: %v", err)
	}
	if pid := client.PID(); pid != 0 {
		t.Fatalf("the client kept process %d after shutdown", pid)
	}
}

func TestPlainTextFallbackWrapsTheMessageWithoutMarkup(t *testing.T) {
	lines, err := PlainText([]byte(`<style>p{color:red}</style><p>Hola <b>mundo</b></p><p>Segunda línea</p>`), 20, 4)
	if err != nil {
		t.Fatalf("PlainText: %v", err)
	}
	if len(lines) != 4 {
		t.Fatalf("fallback returned %d rows, want the viewport height", len(lines))
	}
	if lines[0] != "Hola mundo" {
		t.Fatalf("first row = %q", lines[0])
	}
	if _, err := PlainText([]byte("x"), 0, 4); err == nil {
		t.Fatal("an empty viewport was accepted")
	}
}

func TestRequestParametersSurviveJSONEncoding(t *testing.T) {
	// Los ids de documento y los viewports viajan como JSON; un flotante codificado
	// como no entero lo rechazaría el motor, así que el cliente envía enteros para
	// lo que el protocolo declara como u32.
	payload, err := json.Marshal(Viewport{Width: 200, Height: 100})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(payload) != `{"width":200,"height":100}` {
		t.Fatalf("viewport payload = %s", payload)
	}
}
