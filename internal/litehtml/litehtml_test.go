package litehtml

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
)

// pruebaHTML is the shared renderer corpus document; see
// testdata/renderer/README.md for what it exercises and the 525x958 viewport.
const pruebaHTML = "../../testdata/renderer/prueba.html"

// requireEngine skips instead of failing where the native renderer cannot be
// built, so the suite stays green on platforms without litehtml.
func requireEngine(t *testing.T) {
	t.Helper()
	if !Available() {
		t.Skip("litehtml renderer is not built for this platform")
	}
}

// pngSize reads the width and height of the first IHDR chunk of a PNG image.
func pngSize(t *testing.T, png []byte) (int, int) {
	t.Helper()
	signature := []byte("\x89PNG\r\n\x1a\n")
	if len(png) < 24 || !bytes.HasPrefix(png, signature) {
		t.Fatalf("Render returned %d bytes without a PNG signature", len(png))
	}
	if chunk := string(png[12:16]); chunk != "IHDR" {
		t.Fatalf("first PNG chunk = %q, want %q", chunk, "IHDR")
	}
	return int(binary.BigEndian.Uint32(png[16:20])), int(binary.BigEndian.Uint32(png[20:24]))
}

func TestRenderPruebaDocument(t *testing.T) {
	requireEngine(t)

	html, err := os.ReadFile(pruebaHTML)
	if err != nil {
		t.Fatalf("read %s: %v", pruebaHTML, err)
	}

	png, err := Render(html, 525, 958)
	if err != nil {
		t.Fatalf("Render(%s, 525, 958): %v", pruebaHTML, err)
	}

	width, height := pngSize(t, png)
	if width != 525 || height != 958 {
		t.Fatalf("rendered image is %dx%d, want 525x958", width, height)
	}
}

func TestRenderRejectsInvalidViewport(t *testing.T) {
	requireEngine(t)

	for _, tc := range []struct {
		name          string
		width, height int
	}{
		{name: "zero width", width: 0, height: 400},
		{name: "zero height", width: 400, height: 0},
		{name: "negative width", width: -1, height: 400},
		{name: "negative height", width: 400, height: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			png, err := Render([]byte("<p>hola</p>"), tc.width, tc.height)
			if err == nil {
				t.Fatalf("Render(%d, %d) returned no error", tc.width, tc.height)
			}
			if png != nil {
				t.Fatalf("Render(%d, %d) returned %d bytes with an error", tc.width, tc.height, len(png))
			}
		})
	}
}

func TestRenderRejectsInvalidHTML(t *testing.T) {
	requireEngine(t)

	for _, tc := range []struct {
		name string
		html []byte
	}{
		{name: "empty", html: nil},
		{name: "NUL byte", html: []byte("<p>ho\x00la</p>")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			png, err := Render(tc.html, 100, 100)
			if err == nil {
				t.Fatal("Render returned no error")
			}
			if png != nil {
				t.Fatalf("Render returned %d bytes with an error", len(png))
			}
		})
	}
}

func TestRenderIsRepeatable(t *testing.T) {
	requireEngine(t)

	for range 2 {
		png, err := Render([]byte("<p>hola</p>"), 120, 60)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		width, height := pngSize(t, png)
		if width != 120 || height != 60 {
			t.Fatalf("rendered image is %dx%d, want 120x60", width, height)
		}
	}
}
