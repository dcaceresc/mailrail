// Command render-viewer es el visor híbrido experimental de la fase 2, etapa C:
// un programa Bubble Tea que dibuja la geometría del renderizador de Rust con
// texto nativo de terminal y color ANSI.
//
//	go run ./cmd/render-viewer -renderer mailrail-renderer-poc/target/release/render-poc \
//	  mailrail-renderer-poc/fixtures/password-reset.html
//
// El binario del renderizador viene de -renderer o de MAILRAIL_RENDERER, nunca de
// una ruta absoluta escrita en el código. Sin binario utilizable el visor lo dice
// y muestra el texto plano, el mismo respaldo que usa la aplicación.
//
// Fuera del alcance de esta rebanada a propósito: gráficos Kitty y Sixel, imágenes
// más allá de informar sus cajas, ratón, selección de texto e hipervínculos OSC 8.
// Ver docs/renderer/interactive-viewer.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mailrail/internal/renderclient"
)

const requestTimeout = 30 * time.Second

func main() {
	renderer := flag.String("renderer", os.Getenv("MAILRAIL_RENDERER"), "path to the render-poc binary; defaults to $MAILRAIL_RENDERER")
	root := flag.String("root", "", "only directory the renderer may read; defaults to the fixture's own directory")
	cols := flag.Int("cols", 0, "columns for -snapshot; 0 uses $COLUMNS or 100")
	rows := flag.Int("rows", 0, "rows for -snapshot; 0 uses $LINES or 40")
	snapshot := flag.Bool("snapshot", false, "draw one frame to stdout and exit instead of opening the terminal UI")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: render-viewer [-renderer path] [-root dir] [-snapshot] <file.html|file.eml>\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	path, err := filepath.Abs(flag.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolve fixture: %v\n", err)
		os.Exit(1)
	}
	allowedRoot := *root
	if allowedRoot == "" {
		allowedRoot, err = renderclient.RootFor(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "resolve root: %v\n", err)
			os.Exit(1)
		}
	} else if allowedRoot, err = filepath.Abs(allowedRoot); err != nil {
		fmt.Fprintf(os.Stderr, "resolve root: %v\n", err)
		os.Exit(1)
	}

	client := &renderclient.Client{
		Binary:     *renderer,
		Root:       allowedRoot,
		ClientName: "mailrail-render-viewer",
		// El visor pinta frames pequeños; una salida por inactividad más larga
		// mantiene el proceso vivo durante una pausa sin dejarlo toda la sesión.
		IdleTimeout:    10 * time.Minute,
		RequestTimeout: requestTimeout,
	}
	engine := &serialEngine{client: client}
	defer engine.Close()

	viewer := newModel(engine, path, opener())
	if *snapshot {
		if err := runSnapshot(viewer, *cols, *rows); err != nil {
			fmt.Fprintf(os.Stderr, "snapshot: %v\n", err)
			os.Exit(1)
		}
		return
	}
	program := tea.NewProgram(viewer, tea.WithAltScreen())
	if _, err := program.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "viewer: %v\n", err)
		os.Exit(1)
	}
}

// serialEngine hace seguro el cliente de un solo llamador desde los comandos de
// Bubble Tea, que corren en sus propias goroutines.
type serialEngine struct {
	mu     sync.Mutex
	client *renderclient.Client
}

func (e *serialEngine) Load(ctx context.Context, path string, viewport renderclient.Viewport, offsetY float64) (renderclient.Document, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.LoadDocument(ctx, path, viewport, offsetY)
}

func (e *serialEngine) Layout(ctx context.Context, documentID uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Layout, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.GetLayout(ctx, documentID, viewport, offsetY)
}

func (e *serialEngine) Scroll(ctx context.Context, documentID uint64, offsetY float64, viewport renderclient.Viewport) (renderclient.Summary, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.Scroll(ctx, documentID, offsetY, viewport)
}

func (e *serialEngine) Resize(ctx context.Context, documentID uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Summary, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.Resize(ctx, documentID, viewport, offsetY)
}

func (e *serialEngine) Describe() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if pid := e.client.PID(); pid != 0 {
		return fmt.Sprintf("blitz · pid %d", pid)
	}
	return "blitz"
}

func (e *serialEngine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := e.client.Shutdown(ctx)
	closeErr := e.client.Close()
	if err != nil && !errors.Is(err, renderclient.ErrUnavailable) {
		return err
	}
	return closeErr
}

// runSnapshot dibuja un frame sin interfaz de terminal. Es la forma reproducible
// de capturar la salida del visor y la latencia de su primer frame.
func runSnapshot(viewer *model, cols, rows int) error {
	if cols <= 0 {
		cols = envInt("COLUMNS", 100)
	}
	if rows <= 0 {
		rows = envInt("LINES", 40)
	}
	viewer.width, viewer.height = cols, rows
	if msg := viewer.loadCmd()(); msg != nil {
		viewer.Update(msg)
	}
	fmt.Println(viewer.View())
	fmt.Fprintf(os.Stderr, "first visible frame: %s\n", viewer.firstFrame.Round(time.Millisecond))
	rendererName := viewer.renderer
	if !viewer.loaded {
		rendererName = "plain text fallback (the Rust renderer did not answer)"
	}
	fmt.Fprintf(os.Stderr, "renderer: %s\n", rendererName)
	fmt.Fprintf(os.Stderr, "viewport: %dx%d css px for %dx%d cells (%s, %s)\n",
		viewer.viewport().Width, viewer.viewport().Height, viewer.width, viewer.contentRows(),
		formatPX(cellWidthPX), formatPX(cellHeightPX))
	return nil
}

func envInt(name string, fallback int) int {
	value, err := strconv.Atoi(os.Getenv(name))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func formatPX(px float64) string {
	return strconv.FormatFloat(px, 'f', 1, 64) + " px/cell"
}
