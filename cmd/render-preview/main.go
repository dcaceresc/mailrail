// Command render-preview shows how a message body looks through the render
// contract, inside Mailrail's stacked reader layout.
//
//	go run ./cmd/render-preview -engine renderer/target/release/mailrail-renderer testdata/renderer/prueba.html
//
// It is a developer view: it reads one local file, draws no graphics and talks to
// no provider.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"mailrail/internal/render"
)

func main() {
	engine := flag.String("engine", "", "path to the renderer binary; empty uses the built-in plain text engine")
	cols := flag.Int("cols", 0, "viewport columns; 0 detects the terminal")
	rows := flag.Int("rows", 0, "viewport rows; 0 detects the terminal")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: render-preview [-engine path] [-cols N] [-rows N] <file.html|file.eml>")
		os.Exit(2)
	}
	width, height := *cols, *rows
	if width == 0 {
		width = envInt("COLUMNS", 100)
	}
	if height == 0 {
		height = envInt("LINES", 40)
	}
	html, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "read message: %v\n", err)
		os.Exit(1)
	}
	result, elapsed, engineName, err := draw(*engine, html, width, height)
	if err != nil {
		fmt.Fprintf(os.Stderr, "render: %v\n", err)
		os.Exit(1)
	}

	bodyRows := height - 8
	if bodyRows < 1 {
		bodyRows = 1
	}
	lines := []string{
		style(36, "Mailrail") + style(90, "    |    reader preview") + style(90, fmt.Sprintf("    %s · %s", engineName, elapsed.Round(time.Millisecond))),
		"",
		style(90, "Account") + "              " + style(90, "Inbox"),
		"Local preview             " + style(36, "> ") + flag.Arg(0),
		"                          " + style(90, "  (only one message)"),
		"",
		strings.Repeat("─", width),
		style(90, "Subject  ") + flag.Arg(0),
		style(90, "Engine   ") + engineName,
		strings.Repeat("─", width),
	}
	body := result.Canvas()
	for row := 0; row < bodyRows; row++ {
		line := ""
		if row < len(body) {
			line = body[row]
		}
		lines = append(lines, line)
	}
	lines = append(lines, strings.Repeat("─", width), style(90, fmt.Sprintf("capabilities: text=%v links=%v images=%v  ·  %dx%d cells", result.Capabilities.Text, result.Capabilities.Links, result.Capabilities.Images, result.Width, result.Height)))
	fmt.Println(strings.Join(lines, "\n"))
	_ = context.Background()
}

func draw(engine string, html []byte, width, height int) (render.Result, time.Duration, string, error) {
	viewport := render.Viewport{Cols: width, Rows: height - 8}
	document := render.Document{Name: "preview", HTML: html}
	started := time.Now()
	if engine == "" {
		result, err := (&render.PlainText{}).Render(context.Background(), document, viewport)
		return result, time.Since(started), "plain text (Go)", err
	}
	client := &render.Client{Command: engine, Timeout: 30 * time.Second}
	defer client.Close()
	result, err := client.Render(context.Background(), document, viewport)
	return result, time.Since(started), "rust engine", err
}

func envInt(name string, fallback int) int {
	value, err := strconv.Atoi(os.Getenv(name))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func style(code int, text string) string {
	return fmt.Sprintf("\x1b[%dm%s\x1b[0m", code, text)
}
