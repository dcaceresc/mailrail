package renderviewer

import (
	"context"
	"fmt"
	"math"
	"os"
	"sort"
	"time"
)

// RunMeasure ejecuta la misma secuencia de carga y scroll que la interfaz, sin
// terminal, y escribe a stderr lo que la comparación de modos necesita: el primer
// frame visible, la latencia de cada paso de scroll con su mediana y su p95, la
// memoria del árbol de procesos y, en el modo visual, la fidelidad del raster
// frente al PNG del renderizador. Nada de esto es una estimación: cada línea sale
// de una ejecución real.
func RunMeasure(viewer *Model, rendererPID func() int, cols, rows, steps int) error {
	if cols <= 0 {
		cols = envInt("COLUMNS", 100)
	}
	if rows <= 0 {
		rows = envInt("LINES", 40)
	}
	viewer.width, viewer.height = cols, rows
	report := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	}
	report("mode: %s", viewer.mode)
	report("graphics: %s", viewer.graphicsNote)

	first := viewer.loadCmd()()
	loaded, ok := first.(loadedMsg)
	if !ok {
		return fmt.Errorf("the first frame did not answer with a layout")
	}
	viewer.Update(first)
	if loaded.err != nil {
		return fmt.Errorf("load: %v", loaded.err)
	}
	report("renderer: %s", viewer.renderer)
	report("viewport: %dx%d css px for %dx%d cells (layout %s, %s)",
		viewer.viewport().Width, viewer.viewport().Height, viewer.width, viewer.contentRows(),
		formatPX(cellWidthPX)+" x "+formatPX(cellHeightPX), viewer.metrics.note())
	report("first visible frame: %s", viewer.firstFrame.Round(time.Millisecond))
	if viewer.mode == ModeVisual && viewer.raster != nil {
		report("raster: %dx%d px from the %dx%d px viewport, %s %d bytes",
			viewer.raster.width, viewer.raster.height, viewer.raster.naturalWidth, viewer.raster.naturalHeight, graphicsName(viewer.graphics), len(viewer.raster.seq))
	}

	selfBefore, treeBefore, memErr := processTreeBytes(rendererPID())
	if memErr != nil {
		report("memory before scrolls: unavailable: %v", memErr)
	} else {
		report("memory before scrolls: process tree %.1f MiB (viewer %.1f MiB, renderer %.1f MiB)",
			mib(treeBefore), mib(selfBefore), mib(treeBefore-selfBefore))
	}

	samples := make([]time.Duration, 0, steps)
	for step := 0; step < steps; step++ {
		target := viewer.offsetY + float64(scrollRows)*cellHeightPX
		if target > viewer.maxOffset() {
			// Volver al principio mantiene todos los pasos efectivos: un scroll
			// más allá del final no mediría nada.
			target = 0
		}
		answer, ok := viewer.scrollCmd(target)().(relayoutMsg)
		if !ok {
			return fmt.Errorf("scroll %d did not answer with a layout", step+1)
		}
		if answer.err != nil {
			return fmt.Errorf("scroll %d: %v", step+1, answer.err)
		}
		samples = append(samples, answer.elapsed)
		viewer.Update(answer)
	}
	reportLatency(report, samples)

	selfAfter, treeAfter, memErr := processTreeBytes(rendererPID())
	if memErr != nil {
		report("memory after scrolls: unavailable: %v", memErr)
	} else {
		report("memory after scrolls: process tree %.1f MiB (viewer %.1f MiB, renderer %.1f MiB)",
			mib(treeAfter), mib(selfAfter), mib(treeAfter-selfAfter))
	}

	switch viewer.mode {
	case ModeVisual:
		if viewer.raster == nil {
			report("fidelity: not measured: %s", viewer.visualNote)
			return nil
		}
		stats, err := measureFidelity(viewer)
		if err != nil {
			return fmt.Errorf("fidelity: %w", err)
		}
		report("fidelity: %dx%d px encoded from a %dx%d px raster (sample step %d), mean colour error %.2f/255, %.2f%% of pixels within 16/255 of the renderer PNG",
			stats.encodedWidth, stats.encodedHeight, viewer.raster.width, viewer.raster.height,
			stats.step, stats.meanError, stats.within16*100)
	default:
		report("fidelity: not measured (hybrid draws terminal cells, not a raster)")
	}
	return nil
}

// measureFidelity vuelve a pedir el PNG del viewport en el desplazamiento inicial
// y mide el raster que el visor habría codificado. El render extra queda fuera de
// las latencias, que ya se midieron antes.
func measureFidelity(viewer *Model) (rasterFidelityStats, error) {
	viewport := viewer.viewport()
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	rendered, err := viewer.engine.Render(ctx, viewer.document.ID, viewport, 0)
	if err != nil {
		return rasterFidelityStats{}, err
	}
	frame, err := decodePNG(rendered.PNG)
	if err != nil {
		return rasterFidelityStats{}, err
	}
	maxWidth := int(math.Floor(float64(viewer.width) * viewer.metrics.cellWidth()))
	maxHeight := int(math.Floor(float64(viewer.contentRows())*viewer.metrics.cellHeight() - viewer.metrics.pxPerRow(sixelBottomMarginPX)))
	width, height := viewportTargetSize(viewport, viewer.metrics, maxWidth, maxHeight)
	scaled := scaleImage(frame, width, height)
	return rasterFidelity(scaled, scaled.Bounds()), nil
}

// reportLatency escribe mediana, p95 y máximo de una muestra. Con una sola
// muestra las tres cifras coinciden; no se extrapola nada.
func reportLatency(report func(string, ...any), samples []time.Duration) {
	if len(samples) == 0 {
		report("scroll: no steps measured")
		return
	}
	sorted := append([]time.Duration(nil), samples...)
	sort.Slice(sorted, func(left, right int) bool { return sorted[left] < sorted[right] })
	median := sorted[len(sorted)/2]
	p95Index := int(math.Ceil(0.95*float64(len(sorted)))) - 1
	if p95Index < 0 {
		p95Index = 0
	}
	if p95Index >= len(sorted) {
		p95Index = len(sorted) - 1
	}
	report("scroll: %d steps, median %s, p95 %s, max %s",
		len(sorted), median.Round(100*time.Microsecond), sorted[p95Index].Round(100*time.Microsecond), sorted[len(sorted)-1].Round(100*time.Microsecond))
}

// processTreeBytes mide el conjunto de trabajo del visor y del renderizador que
// lanzó. En esta rebanada el árbol es exactamente esa pareja: el visor no abre
// otros procesos.
func processTreeBytes(rendererPID int) (self, tree uint64, err error) {
	self, err = residentBytes(os.Getpid())
	if err != nil {
		return 0, 0, err
	}
	tree = self
	if rendererPID > 0 {
		child, err := residentBytes(rendererPID)
		if err != nil {
			return self, self, fmt.Errorf("renderer %d: %w", rendererPID, err)
		}
		tree += child
	}
	return self, tree, nil
}

func mib(bytes uint64) float64 { return float64(bytes) / (1 << 20) }
