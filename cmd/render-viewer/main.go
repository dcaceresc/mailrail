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
//
// El modelo del visor vive en internal/tui/renderviewer: es el mismo visor que
// la aplicación muestra a pantalla completa, y esta orden sigue siendo la forma
// de inspeccionar un archivo con sus banderas de siempre.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mailrail/internal/renderclient"
	"mailrail/internal/tui/renderviewer"
)

func main() {
	renderer := flag.String("renderer", os.Getenv("MAILRAIL_RENDERER"), "path to the render-poc binary; defaults to $MAILRAIL_RENDERER")
	root := flag.String("root", "", "only directory the renderer may read; defaults to the fixture's own directory")
	cols := flag.Int("cols", 0, "columns for -snapshot; 0 uses $COLUMNS or 100")
	rows := flag.Int("rows", 0, "rows for -snapshot; 0 uses $LINES or 40")
	snapshot := flag.Bool("snapshot", false, "draw one frame to stdout and exit instead of opening the terminal UI")
	graphics := flag.String("graphics", renderviewer.GraphicsAuto, "image drawing: auto, sixel, kitty or none")
	imageFrom := flag.String("image-source", renderviewer.ImageSourceAutoFlag, "image pixels: auto (per-image bytes, viewport render as fallback), bytes or viewport")
	modeValue := flag.String("mode", renderviewer.ModeHybridFlag, "representation: hybrid (native text and per-image sixels) or visual (one viewport raster with an interaction layer)")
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
	if *graphics != renderviewer.GraphicsAuto && *graphics != renderviewer.GraphicsFlagSixel && *graphics != renderviewer.GraphicsFlagKitty && *graphics != renderviewer.GraphicsFlagNone {
		fmt.Fprintf(os.Stderr, "graphics: unknown mode %q; use auto, sixel, kitty or none\n", *graphics)
		flag.Usage()
		os.Exit(2)
	}
	source, err := renderviewer.ParseImageSource(*imageFrom)
	if err != nil {
		fmt.Fprintf(os.Stderr, "image-source: %v\n", err)
		flag.Usage()
		os.Exit(2)
	}
	representation, err := renderviewer.ParseMode(*modeValue)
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
		if _, _, err := renderviewer.ParseSelect(*selectSpec); err != nil {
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
	mode, modeNote := renderviewer.DetectGraphics(*graphics, os.Getenv)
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
		RequestTimeout: 30 * time.Second,
	}
	engine := renderviewer.NewSerialEngine(client)
	defer engine.Close()

	viewer := renderviewer.New(engine, path, renderviewer.Opener())
	viewer.SetGraphics(mode, modeNote)
	viewer.SetImageSource(source)
	viewer.SetMode(representation)
	measureRun, snapshotAfter := runPlan(measureSet, *snapshot)
	if measureRun {
		if err := renderviewer.RunMeasure(viewer, engine.PID, *cols, *rows, *measure); err != nil {
			fmt.Fprintf(os.Stderr, "measure: %v\n", err)
			os.Exit(1)
		}
		if !snapshotAfter {
			return
		}
	}
	if *snapshot {
		if err := renderviewer.RunSnapshot(viewer, *cols, *rows, os.Stdout, *selectSpec, *copyFlag); err != nil {
			fmt.Fprintf(os.Stderr, "snapshot: %v\n", err)
			os.Exit(1)
		}
		return
	}
	// El modelo escribe cada frame por su cuenta y también la copia OSC 52, así
	// que su único escritor es el stdout del programa; -snapshot y -measure
	// siguen escribiendo por su cuenta, así que el escritor solo se fija aquí.
	viewer.SetOut(os.Stdout)
	// El renderizador de Bubble Tea solo aporta el modo crudo, los eventos de
	// tamaño y la pantalla alternativa. Su View está vacío para que no
	// intercale su propio repintado con los gráficos.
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
type programModel struct{ *renderviewer.Model }

func (p programModel) View() string { return "" }

func (p programModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	_, cmd := p.Model.Update(msg)
	return p, cmd
}

// runPlan decide si hay que medir y si además hay que escribir el frame pedido.
// La presencia de -measure se rastrea aparte porque 0 es un valor válido.
func runPlan(measureSet, snapshot bool) (measure, snapshotAfter bool) {
	return measureSet, measureSet && snapshot
}

// checkOptionConflict rechaza combinaciones que se ignorarían en silencio. El
// modo visual pinta el viewport entero, así que pedir píxeles por imagen no
// tendría efecto.
func checkOptionConflict(representation renderviewer.RepresentationMode, source renderviewer.ImageSource) error {
	if representation == renderviewer.ModeVisual && source == renderviewer.ImageSourceBytes {
		return fmt.Errorf("the visual mode always draws the viewport raster")
	}
	return nil
}
