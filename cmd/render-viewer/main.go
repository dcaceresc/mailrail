// Command render-viewer es el visor experimental de la fase 2, etapa C: un
// programa Bubble Tea que dibuja la geometría del renderizador de Rust con texto
// nativo de terminal, color ANSI e imágenes SIXEL (modo híbrido), o el viewport
// entero como un raster con una capa de interacción encima (modo visual).
//
//	go run ./cmd/render-viewer -renderer mailrail-renderer-poc/target/release/render-poc \
//	  mailrail-renderer-poc/fixtures/password-reset.html
//
// El binario del renderizador viene de -renderer o de MAILRAIL_RENDERER, nunca de
// una ruta absoluta escrita en el código. Sin binario utilizable el visor lo dice
// y muestra el texto plano, el mismo respaldo que usa la aplicación.
//
// El protocolo de gráficos se elige con -graphics=auto (detección por entorno,
// Kitty antes que SIXEL), -graphics=sixel (orden explícita), -graphics=kitty
// (orden explícita que exige soporte declarado y retrocede a SIXEL o a
// marcadores) o -graphics=none. Sin soporte, cada imagen conserva su caja
// etiquetada. Los píxeles de cada imagen salen de get_images (un frame binario
// por imagen) y el tamaño real de celda se consulta al terminal con
// TIOCGWINSZ; -image-source elige la fuente y deja el render del viewport como
// respaldo anunciado. -mode elige la representación: hybrid (por defecto, sin
// cambios) o visual (un render del viewport visible por frame, sin get_images).
// -measure N recorre N pasos de scroll sin interfaz y escribe a stderr las
// mediciones de la comparación de modos. La selección de texto se copia con
// OSC 52 y el ratón resuelve clics y rueda en los dos modos; -select y -copy
// reproducen ambos caminos en -snapshot. Fuera del alcance de esta rebanada a
// propósito: la verificación en Windows Terminal y la selección por ratón. Ver
// docs/renderer/interactive-viewer.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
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
	graphics := flag.String("graphics", graphicsAuto, "image drawing: auto, sixel, kitty or none")
	imageFrom := flag.String("image-source", imageSourceAutoFlag, "image pixels: auto (per-image bytes, viewport render as fallback), bytes or viewport")
	modeValue := flag.String("mode", modeHybridFlag, "representation: hybrid (native text and per-image sixels) or visual (one viewport raster with an interaction layer)")
	measure := flag.Int("measure", 0, "run this many scroll steps without the UI, print timings, process-tree memory and raster fidelity to stderr, then exit")
	selectSpec := flag.String("select", "", `selection for -snapshot as "col,row:col,row", content cells, zero-based: the frame renders it reversed`)
	copyFlag := flag.Bool("copy", false, "with -snapshot: copy the -select selection to the clipboard with OSC 52 and report it; without -select it refuses")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: render-viewer [-renderer path] [-root dir] [-mode hybrid|visual] [-graphics auto|sixel|none] [-image-source auto|bytes|viewport] [-snapshot] [-select col,row:col,row] [-copy] [-measure N] <file.html|file.eml>\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	if *graphics != graphicsAuto && *graphics != graphicsFlagOn && *graphics != graphicsFlagKitty && *graphics != graphicsFlagOf {
		fmt.Fprintf(os.Stderr, "graphics: unknown mode %q; use auto, sixel, kitty or none\n", *graphics)
		flag.Usage()
		os.Exit(2)
	}
	source, err := parseImageSource(*imageFrom)
	if err != nil {
		fmt.Fprintf(os.Stderr, "image-source: %v\n", err)
		flag.Usage()
		os.Exit(2)
	}
	representation, err := parseMode(*modeValue)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mode: %v\n", err)
		flag.Usage()
		os.Exit(2)
	}
	if *measure < 0 {
		fmt.Fprintf(os.Stderr, "measure: the number of scroll steps cannot be negative\n")
		flag.Usage()
		os.Exit(2)
	}
	measureSet := false
	flag.Visit(func(current *flag.Flag) {
		if current.Name == "measure" {
			measureSet = true
		}
	})
	// La selección invertida y la copia son caminos de un frame sin interfaz:
	// en el terminal interactivo las maneja el teclado.
	if (*selectSpec != "" || *copyFlag) && !*snapshot {
		fmt.Fprintf(os.Stderr, "select/copy: only supported with -snapshot\n")
		flag.Usage()
		os.Exit(2)
	}
	if *selectSpec != "" {
		if _, _, err := parseSelect(*selectSpec); err != nil {
			fmt.Fprintf(os.Stderr, "select: %v\n", err)
			flag.Usage()
			os.Exit(2)
		}
	}
	// El modo visual pinta el viewport entero: pedir píxeles por imagen no
	// tiene efecto ahí, así que se rechaza en vez de ignorarlo en silencio.
	if err := checkOptionConflict(representation, source); err != nil {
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
	viewer.mode = representation
	measureRun, snapshotAfter := runPlan(measureSet, *snapshot)
	if measureRun {
		if err := runMeasure(viewer, engine.PID, *cols, *rows, *measure); err != nil {
			fmt.Fprintf(os.Stderr, "measure: %v\n", err)
			os.Exit(1)
		}
		if !snapshotAfter {
			return
		}
	}
	if *snapshot {
		if err := runSnapshot(viewer, *cols, *rows, os.Stdout, *selectSpec, *copyFlag); err != nil {
			fmt.Fprintf(os.Stderr, "snapshot: %v\n", err)
			os.Exit(1)
		}
		return
	}
	// El modelo escribe cada frame por su cuenta; el renderizador de Bubble Tea
	// solo aporta el modo crudo, los eventos de tamaño y la pantalla alternativa.
	// Su View está vacío para que no intercale su propio repintado con los gráficos.
	viewer.out = os.Stdout
	// El clic y la rueda son la capa de interacción en los dos modos: el modo
	// híbrido resuelve el clic con hit_test igual que el visual, y siempre con
	// la confirmación explícita antes de abrir.
	options := []tea.ProgramOption{tea.WithAltScreen(), tea.WithMouseCellMotion()}
	program := tea.NewProgram(programModel{viewer}, options...)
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

func (e *serialEngine) HitTest(ctx context.Context, documentID uint64, x, y float64) (renderclient.Hit, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.HitTest(ctx, documentID, x, y)
}

// PID es el proceso renderizador vivo, para medir la memoria del árbol. Cero
// cuando la sesión aún no arrancó.
func (e *serialEngine) PID() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.PID()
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
func runSnapshot(viewer *model, cols, rows int, out io.Writer, selectSpec string, copySelection bool) error {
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
	if selectSpec != "" {
		anchor, head, err := parseSelect(selectSpec)
		if err != nil {
			return err
		}
		viewer.applySelectionCells(anchor, head)
		fmt.Fprintf(os.Stderr, "selection: cells %d,%d → %d,%d · %d bytes of text\n",
			viewer.sel.anchor.col, viewer.sel.anchor.row, viewer.sel.cursor.col, viewer.sel.cursor.row, len(viewer.selectionText()))
	}
	fmt.Fprintln(out, viewer.frame())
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
	if copySelection {
		payload, copied, err := viewer.copySelection()
		if err != nil {
			return fmt.Errorf("copy: %v", err)
		}
		_, _ = io.WriteString(out, payload)
		fmt.Fprintf(os.Stderr, "clipboard: OSC 52 · %d bytes of text · %d bytes of base64 payload\n", copied, len(payload))
	}
	return nil
}

// imagePathSummary resume, para -snapshot, qué camino dibujó las imágenes y con
// qué regla de tamaño: es la misma información que lleva la línea de estado.
func imagePathSummary(viewer *model) string {
	if viewer.mode == modeVisual {
		if viewer.raster != nil {
			return fmt.Sprintf("one viewport raster, %d bytes of %s, no per-image payload requested", len(viewer.raster.seq), graphicsName(viewer.graphics))
		}
		return "no raster; the message is drawn with the hybrid layer"
	}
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

// runPlan decide si hay que medir y si además hay que escribir el frame pedido.
// La presencia de -measure se rastrea aparte porque 0 es un valor válido.
func runPlan(measureSet, snapshot bool) (measure, snapshotAfter bool) {
	return measureSet, measureSet && snapshot
}

// checkOptionConflict rechaza combinaciones que se ignorarían en silencio. El
// modo visual pinta el viewport entero, así que pedir píxeles por imagen no
// tendría efecto.
func checkOptionConflict(representation representationMode, source imageSource) error {
	if representation == modeVisual && source == imageSourceBytes {
		return errors.New("the visual mode always draws the viewport raster")
	}
	return nil
}
