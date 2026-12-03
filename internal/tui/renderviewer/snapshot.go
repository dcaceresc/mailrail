package renderviewer

import (
	"fmt"
	"io"
	"os"
	"time"
)

// RunSnapshot dibuja un frame sin interfaz de terminal. Es la forma reproducible
// de capturar la salida del visor y la latencia de su primer frame. El frame va a
// stdout, con las secuencias de borrado y de posición incluidas; el informe de
// gráficos va a stderr para no mezclarse con él.
func RunSnapshot(viewer *Model, cols, rows int, out io.Writer, selectSpec string, copySelection bool) error {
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
		anchor, head, err := ParseSelect(selectSpec)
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
func imagePathSummary(viewer *Model) string {
	if viewer.mode == ModeVisual {
		if viewer.raster != nil {
			return fmt.Sprintf("one viewport raster, %d bytes of %s, no per-image payload requested", len(viewer.raster.seq), graphicsName(viewer.graphics))
		}
		return "no raster; the message is drawn with the hybrid layer"
	}
	switch {
	case viewer.imageSourcePath == "":
		if viewer.graphics != GraphicsSixel {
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
