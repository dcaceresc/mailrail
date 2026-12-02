package renderclient

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLiveRendererSequence recorre el renderizador real de Rust por todo el
// protocolo: initialize, load_document, get_layout, render, get_links,
// get_images, hit_test, scroll, resize, release_document y shutdown. Se omite si
// MAILRAIL_RENDERER no apunta al binario render-poc compilado, para que
// `go test ./...` siga siendo ejecutable sin Rust.
//
//	MAILRAIL_RENDERER=mailrail-renderer-poc/target/release/render-poc \
//	  go test ./internal/renderclient -run Live -v
//
// MAILRAIL_RENDERER_ROOT y MAILRAIL_RENDERER_FIXTURE cambian el fixture de la
// sesión; por defecto se usa el fixture password-reset del repositorio.
func TestLiveRendererSequence(t *testing.T) {
	binary := os.Getenv("MAILRAIL_RENDERER")
	if binary == "" {
		t.Skip("set MAILRAIL_RENDERER to the render-poc binary to run the live session")
	}
	binary = fromModuleRoot(t, binary)
	if _, err := os.Stat(binary); err != nil {
		t.Skipf("renderer binary is not usable: %v", err)
	}
	root := os.Getenv("MAILRAIL_RENDERER_ROOT")
	fixture := os.Getenv("MAILRAIL_RENDERER_FIXTURE")
	if root == "" || fixture == "" {
		// Relativo a la raíz del módulo, no al directorio del paquete.
		root = "mailrail-renderer-poc"
		fixture = filepath.Join(root, "fixtures", "password-reset.html")
	}
	absoluteRoot, err := filepath.Abs(fromModuleRoot(t, root))
	if err != nil {
		t.Fatalf("root: %v", err)
	}
	absoluteFixture, err := filepath.Abs(fromModuleRoot(t, fixture))
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}

	client := &Client{Binary: binary, Root: absoluteRoot, ClientName: "mailrail-render-client-live"}
	t.Cleanup(func() { client.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	viewport := Viewport{Width: 525, Height: 400}
	started := time.Now()
	document, err := client.LoadDocument(ctx, absoluteFixture, viewport, 0)
	if err != nil {
		t.Fatalf("load_document: %v", err)
	}
	loadElapsed := time.Since(started)
	layout, err := client.GetLayout(ctx, document.ID, viewport, 0)
	if err != nil {
		t.Fatalf("get_layout: %v", err)
	}
	firstFrame := time.Since(started)
	t.Logf("first visible frame (initialize+load_document+get_layout): %s (load_document alone %s)", firstFrame.Round(time.Millisecond), loadElapsed.Round(time.Millisecond))
	t.Logf("document %d: %s, page %dx%d css, %d text runs, %d links, %d image boxes",
		document.ID, document.Kind, document.Summary.Page.Width, document.Summary.Page.Height,
		len(layout.TextRuns), len(layout.Links), len(layout.Images))
	if len(layout.TextRuns) == 0 {
		t.Fatal("the real renderer reported no text runs for this fixture")
	}

	// El peso y la cursiva vienen resueltos por Blitz para cada tirada: todas
	// dicen si los tienen, y en estos fixtures la cabecera es negrita mientras el
	// cuerpo no lo es. Un peso inventado por el cliente no pasaría esta prueba.
	boldRuns, plainRuns := 0, 0
	for _, run := range layout.TextRuns {
		if !run.FontWeight.Available || run.FontWeight.Value == nil {
			t.Fatalf("run %q does not report its weight", run.Text)
		}
		if !run.Italic.Available || run.Italic.Value == nil {
			t.Fatalf("run %q does not report whether it is italic", run.Text)
		}
		if run.Bold() {
			boldRuns++
		} else {
			plainRuns++
		}
	}
	t.Logf("styles: %d bold runs and %d plain runs of %d", boldRuns, plainRuns, len(layout.TextRuns))
	if strings.Contains(fixture, "password-reset") || strings.Contains(fixture, "newsletter") {
		heading := findRun(layout.TextRuns, "Restablecer la contraseña", "Get this responsive email template")
		if heading == nil {
			t.Fatalf("the fixture's heading was not laid out as its own run")
		}
		if !heading.Bold() {
			t.Fatalf("the heading run %+v is not bold", heading.FontWeight)
		}
		body := findRun(layout.TextRuns, "Recibimos una solicitud", "More than 50%")
		if body == nil {
			t.Fatalf("the fixture's body paragraph was not laid out as its own run")
		}
		if body.Bold() {
			t.Fatalf("the body run %+v is bold", body.FontWeight)
		}
		t.Logf("heading weight %v bold, body weight %v plain", *heading.FontWeight.Value, *body.FontWeight.Value)
	}

	if len(layout.FocusableLinks()) == 0 {
		t.Fatalf("no focusable link to hit-test: %+v", layout.Links)
	}

	step := func(name string, run func() error) {
		t.Helper()
		started := time.Now()
		if err := run(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		t.Logf("%-16s %s", name, time.Since(started).Round(time.Millisecond))
	}

	var render Render
	step("render", func() error {
		var renderErr error
		render, renderErr = client.Render(ctx, document.ID, viewport, 0)
		return renderErr
	})
	if render.Width != viewport.Width || render.Height != viewport.Height {
		t.Fatalf("render painted %dx%d for a %dx%d viewport", render.Width, render.Height, viewport.Width, viewport.Height)
	}
	if len(render.SHA256) != 64 || render.Bytes != len(render.PNG) {
		t.Fatalf("render metadata = %s / %d bytes", render.SHA256, render.Bytes)
	}
	t.Logf("render: %d png bytes, sha256 %s…", render.Bytes, render.SHA256[:12])

	step("get_links", func() error {
		links, linkErr := client.GetLinks(ctx, document.ID)
		if linkErr == nil && len(links) == 0 {
			linkErr = errNoLinks
		}
		return linkErr
	})
	step("get_images", func() error {
		images, imageErr := client.GetImages(ctx, document.ID)
		if imageErr != nil {
			return imageErr
		}
		t.Logf("images: %d boxes, %d with local bytes", len(images), countAvailable(images))
		return nil
	})
	link := layout.FocusableLinks()[0]
	step("hit_test", func() error {
		hit, hitErr := client.HitTest(ctx, document.ID, link.X+link.Width/2, link.Y+link.Height/2)
		if hitErr != nil {
			return hitErr
		}
		if !hit.InViewport || hit.Link == nil {
			t.Fatalf("hit test inside %+v found no link", link)
		}
		t.Logf("hit_test at %+.0f,%+.0f found %q", link.X+link.Width/2, link.Y+link.Height/2, hit.Link.Href)
		return nil
	})
	step("scroll", func() error {
		summary, scrollErr := client.Scroll(ctx, document.ID, 220, viewport)
		if scrollErr != nil {
			return scrollErr
		}
		t.Logf("scroll applied %v of %v", summary.Scroll.Applied, summary.Scroll.Requested)
		return nil
	})
	scrolled := Viewport{Width: 320, Height: 300}
	step("resize", func() error {
		summary, resizeErr := client.Resize(ctx, document.ID, scrolled, 0)
		if resizeErr != nil {
			return resizeErr
		}
		if summary.Viewport != scrolled {
			t.Fatalf("resize reported %+v", summary.Viewport)
		}
		return nil
	})
	step("get_layout 320", func() error {
		narrow, layoutErr := client.GetLayout(ctx, document.ID, scrolled, 0)
		if layoutErr != nil {
			return layoutErr
		}
		if narrow.Viewport != scrolled {
			t.Fatalf("narrow layout viewport = %+v", narrow.Viewport)
		}
		return nil
	})
	step("release_document", func() error { return client.ReleaseDocument(ctx, document.ID) })
	step("shutdown", func() error { return client.Shutdown(ctx) })
	if client.PID() != 0 {
		t.Fatalf("shutdown left process %d running", client.PID())
	}
}

// fromModuleRoot resuelve una ruta relativa contra la raíz del módulo, para que un
// MAILRAIL_RENDERER relativo a go.mod funcione desde cualquier paquete.
func fromModuleRoot(t *testing.T, path string) string {
	t.Helper()
	if filepath.IsAbs(path) {
		return path
	}
	dir, err := os.Getwd()
	if err != nil {
		return path
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, path)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return path
		}
		dir = parent
	}
}

func countAvailable(images []Image) int {
	available := 0
	for _, image := range images {
		if image.Available {
			available++
		}
	}
	return available
}

// findRun devuelve la primera tirada que contiene alguno de los textos, para que
// la prueba viva siga sirviendo con los dos fixtures del repositorio.
func findRun(runs []TextRun, texts ...string) *TextRun {
	for index := range runs {
		for _, text := range texts {
			if strings.Contains(runs[index].Text, text) {
				return &runs[index]
			}
		}
	}
	return nil
}

var errNoLinks = errorString("the fixture reported no links")

type errorString string

func (e errorString) Error() string { return string(e) }
