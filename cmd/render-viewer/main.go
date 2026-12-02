// Command render-viewer es el visor híbrido experimental de la fase 2, etapa C:
// un programa Bubble Tea que dibuja la geometría del renderizador de Rust con
// texto nativo de terminal, color ANSI e imágenes SIXEL.
//
//	go run ./cmd/render-viewer -renderer mailrail-renderer-poc/target/release/render-poc \
//	  mailrail-renderer-poc/fixtures/password-reset.html
//
// El binario del renderizador viene de -renderer o de MAILRAIL_RENDERER, nunca de
// una ruta absoluta escrita en el código. Sin binario utilizable el visor lo dice
// y muestra el texto plano, el mismo respaldo que usa la aplicación.
//
// SIXEL se elige con -graphics=auto (detección por entorno), -graphics=sixel (orden
// explícita) o -graphics=none. Sin soporte, cada imagen conserva su caja
// etiquetada. Los píxeles de cada imagen salen de get_images (un frame binario por
// imagen) y el tamaño real de celda se consulta al terminal con TIOCGWINSZ;
// -image-source elige la fuente y deja el render del viewport como respaldo
// anunciado. Fuera del alcance de esta rebanada a propósito: gráficos Kitty, ratón
// y selección de texto. Ver docs/renderer/interactive-viewer.md.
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
	graphics := flag.String("graphics", graphicsAuto, "image drawing: auto, sixel or none")
	imageFrom := flag.String("image-source", imageSourceAutoFlag, "image pixels: auto (per-image bytes, viewport render as fallback), bytes or viewport")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: render-viewer [-renderer path] [-root dir] [-graphics auto|sixel|none] [-image-source auto|bytes|viewport] [-snapshot] <file.html|file.eml>\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	if *graphics != graphicsAuto && *graphics != graphicsFlagOn && *graphics != graphicsFlagOf {
		fmt.Fprintf(os.Stderr, "graphics: unknown mode %q; use auto, sixel or none\n", *graphics)
		flag.Usage()
		os.Exit(2)
	}
	source, err := parseImageSource(*imageFrom)
	if err != nil {
		fmt.Fprintf(os.Stderr, "image-source: %v\n", err)
		flag.Usage()
		os.Exit(2)
	}
	mode, modeNote := detectGraphics(*graphics, os.Getenv)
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
	viewer.graphics, viewer.graphicsNote = mode, modeNote
	viewer.imageSource = source
	if *snapshot {
		if err := runSnapshot(viewer, *cols, *rows); err != nil {
			fmt.Fprintf(os.Stderr, "snapshot: %v\n", err)
			os.Exit(1)
		}
		return
	}
	// El modelo escribe cada frame por su cuenta; el renderizador de Bubble Tea
	// solo aporta el modo crudo, los eventos de tamaño y la pantalla alternativa.
	// Su View está vacío para que no intercale su propio repintado con los gráficos.
	viewer.out = os.Stdout
	program := tea.NewProgram(programModel{viewer}, tea.WithAltScreen())
	if _, err := program.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "viewer: %v\n", err)
		os.Exit(1)
	}
}

// programModel es lo que ve Bubble Tea: el modelo real con una vista vacía. El
// visor no deja que el renderizador de la biblioteca repinte texto o secuencias
// entre sus propios frames.
type programModel struct{ *model }

func (p programModel) View() string { return "" }

func (p programModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	_, cmd := p.model.Update(msg)
	return p, cmd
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

func (e *serialEngine) Render(ctx context.Context, documentID uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Render, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.Render(ctx, documentID, viewport, offsetY)
}

func (e *serialEngine) Images(ctx context.Context, documentID uint64) ([]renderclient.Image, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.GetImagesWithBytes(ctx, documentID, renderclient.ImageBytesOptions{Scope: renderclient.ImageBytesViewport})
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
// de capturar la salida del visor y la latencia de su primer frame. El frame va a
// stdout, con las secuencias de borrado y de posición incluidas; el informe de
// gráficos va a stderr para no mezclarse con él.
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
	fmt.Println(viewer.frame())
	for _, line := range viewer.graphicsReport() {
		fmt.Fprintln(os.Stderr, line)
	}
	fmt.Fprintf(os.Stderr, "first visible frame: %s\n", viewer.firstFrame.Round(time.Millisecond))
	rendererName := viewer.renderer
	if !viewer.loaded {
		rendererName = "plain text fallback (the Rust renderer did not answer)"
	}
	fmt.Fprintf(os.Stderr, "renderer: %s\n", rendererName)
	fmt.Fprintf(os.Stderr, "viewport: %dx%d css px for %dx%d cells (layout %s, %s)\n",
		viewer.viewport().Width, viewer.viewport().Height, viewer.width, viewer.contentRows(),
		formatPX(cellWidthPX)+" x "+formatPX(cellHeightPX), viewer.metrics.note())
	fmt.Fprintf(os.Stderr, "images: %s\n", imagePathSummary(viewer))
	return nil
}

// imagePathSummary resume, para -snapshot, qué camino dibujó las imágenes y con
// qué regla de tamaño: es la misma información que lleva la línea de estado.
func imagePathSummary(viewer *model) string {
	switch {
	case viewer.imageSourcePath == "":
		if viewer.graphics != graphicsSixel {
			return "placeholders only, no image pixels requested"
		}
		if viewer.graphicsErr != "" {
			return "no pixels drawn: " + viewer.graphicsErr
		}
		return "no image box to draw"
	default:
		return fmt.Sprintf("%d image(s) from %s, %s", len(viewer.images), viewer.imageSourcePath, viewer.imageScaleNote)
	}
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
