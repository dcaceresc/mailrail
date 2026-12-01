package render

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The Rust engine lives in renderer/. This test proves both sides agree on the
// wire format; it stays skipped unless the binary is built and named.
func rustEngine(t *testing.T) string {
	t.Helper()
	path := os.Getenv("MAILRAIL_RUST_ENGINE")
	if path == "" {
		t.Skip("set MAILRAIL_RUST_ENGINE to the built mailrail-renderer binary")
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("engine not built at %s: %v", path, err)
	}
	return path
}

func TestRustEngineSpeaksTheContract(t *testing.T) {
	client := &Client{Command: rustEngine(t), Timeout: 20 * time.Second}
	defer client.Close()
	document := Document{Name: "uno.eml", HTML: []byte(`<p>Hola <b>mundo</b></p><p>Segunda</p>`)}

	started := time.Now()
	result, err := client.Render(context.Background(), document, Viewport{Cols: 40, Rows: 6})
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !result.Capabilities.Text || result.Capabilities.Links || result.Capabilities.Images {
		t.Fatalf("unexpected capabilities: %+v", result.Capabilities)
	}
	canvas := result.Canvas()
	if canvas[0] != "Hola mundo" {
		t.Fatalf("first row = %q", canvas[0])
	}
	if !strings.Contains(strings.Join(canvas, "\n"), "Segunda") {
		t.Fatalf("second paragraph lost: %q", canvas)
	}
	if client.Running() {
		t.Fatal("engine process survived the render")
	}
	t.Logf("rust engine rendered in %s", elapsed)
}

func TestRustEngineRefusesControlCharactersAndBadInput(t *testing.T) {
	engine := rustEngine(t)
	client := &Client{Command: engine, Timeout: 20 * time.Second}
	defer client.Close()
	hostile := Document{HTML: []byte("<p>a\x1b[2Jb&#27;]8;;x&#7;</p>")}
	result, err := client.Render(context.Background(), hostile, Viewport{Cols: 20, Rows: 3})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	for _, block := range result.Text {
		for _, span := range block.Spans {
			if strings.ContainsFunc(span.Text, control) {
				t.Fatalf("engine returned a control character: %q", span.Text)
			}
		}
	}
	corrupt := &Client{Command: engine, Timeout: 20 * time.Second}
	defer corrupt.Close()
	if _, err := corrupt.Render(context.Background(), Document{HTML: []byte("x")}, Viewport{Cols: 0, Rows: 3}); err == nil {
		t.Fatal("engine accepted an invisible viewport")
	}
}

func TestRustEngineRendersTheSharedCorpus(t *testing.T) {
	engine := rustEngine(t)
	html, err := os.ReadFile(filepath.Join("..", "..", "testdata", "renderer", "prueba.html"))
	if err != nil {
		t.Skipf("corpus unavailable: %v", err)
	}
	client := &Client{Command: engine, Timeout: 30 * time.Second}
	defer client.Close()
	started := time.Now()
	result, err := client.Render(context.Background(), Document{Name: "prueba.html", HTML: html}, Viewport{Cols: 78, Rows: 24})
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if len(result.Text) < 5 {
		t.Fatalf("corpus produced only %d rows", len(result.Text))
	}
	joined := strings.Join(result.Canvas(), " ")
	for _, want := range []string{"responsive", "template", "support@ourteam.com"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("corpus text lost %q", want)
		}
	}
	t.Logf("corpus rendered in %s with %d rows", elapsed, len(result.Text))
}
