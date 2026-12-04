package renderviewer

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"mailrail/internal/renderclient"
)

func environment(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

// TestDetectGraphicsOnlyWhenTheTerminalAdvertisesSixel fija la regla de la
// detección: sin bandera explícita, solo se envían secuencias a un terminal que
// las anuncia. Una terminal desconocida se queda con las cajas etiquetadas.
func TestDetectGraphicsOnlyWhenTheTerminalAdvertisesSixel(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want GraphicsMode
	}{
		{"foot", map[string]string{"TERM": "foot"}, GraphicsSixel},
		{"foot-extra", map[string]string{"TERM": "foot-extra"}, GraphicsSixel},
		{"xterm-sixel", map[string]string{"TERM": "xterm-sixel"}, GraphicsSixel},
		{"mlterm", map[string]string{"TERM": "mlterm"}, GraphicsSixel},
		{"yaft", map[string]string{"TERM": "yaft-256color"}, GraphicsSixel},
		{"wezterm", map[string]string{"TERM": "xterm-256color", "TERM_PROGRAM": "WezTerm"}, GraphicsSixel},
		// Windows Terminal anuncia SIXEL con WT_SESSION, que solo existe dentro de
		// una ventana suya. Es una capacidad declarada, como TERM o TERM_PROGRAM.
		{"windows terminal", map[string]string{"TERM": "xterm-256color", "WT_SESSION": "f8a4c5ce-2a1b-4fc1-9b0e-3e7d2f6b9c11"}, GraphicsSixel},
		{"windows terminal sin TERM", map[string]string{"WT_SESSION": "f8a4c5ce-2a1b-4fc1-9b0e-3e7d2f6b9c11"}, GraphicsSixel},
		// Sin WT_SESSION, Windows Terminal es una terminal muda: WT_PROFILE_ID y
		// TERM_PROGRAM son contexto, no una declaración de gráficos.
		{"windows terminal sin WT_SESSION", map[string]string{"TERM": "xterm-256color", "WT_PROFILE_ID": "{574e775e-4f2a-5b96-ac1e-a2962a402336}", "TERM_PROGRAM": "herdr"}, GraphicsPlaceholders},
		{"WT_SESSION vacío", map[string]string{"TERM": "xterm-256color", "WT_SESSION": "   "}, GraphicsPlaceholders},
		{"plain xterm", map[string]string{"TERM": "xterm-256color"}, GraphicsPlaceholders},
		{"kitty", map[string]string{"TERM": "xterm-kitty"}, GraphicsKitty},
		{"no environment", map[string]string{}, GraphicsPlaceholders},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			mode, note := DetectGraphics("auto", environment(test.env))
			if mode != test.want {
				t.Fatalf("mode = %v, want %v (note %q)", mode, test.want, note)
			}
			if note == "" {
				t.Fatal("the detection did not explain itself")
			}
		})
	}
}

// TestDetectGraphicsHonoursTheExplicitFlag comprueba que la bandera manda sobre
// la detección en los dos sentidos.
func TestDetectGraphicsHonoursTheExplicitFlag(t *testing.T) {
	if mode, _ := DetectGraphics("none", environment(map[string]string{"TERM": "foot"})); mode != GraphicsPlaceholders {
		t.Fatalf("mode = %v, want placeholders with -graphics=none", mode)
	}
	mode, note := DetectGraphics("sixel", environment(map[string]string{"TERM": "xterm-256color"}))
	if mode != GraphicsSixel {
		t.Fatalf("mode = %v, want sixel with -graphics=sixel", mode)
	}
	if !strings.Contains(note, "sixel") {
		t.Fatalf("note = %q, want the explicit flag named", note)
	}
}

// TestCropForImageClampsToTheFrameAndTheAvailableRows fija el recorte: solo el
// trozo visible de la caja, nunca fuera del PNG del frame.
func TestCropForImageClampsToTheFrameAndTheAvailableRows(t *testing.T) {
	// Una caja más ancha que el viewport se recorta en el borde del frame.
	box := renderclient.Box{X: 120, Y: 0, Width: 130, Height: 50}
	if got, want := cropForImage(box, 220, 220, 220), image.Rect(120, 0, 220, 50); got != want {
		t.Fatalf("crop = %v, want %v", got, want)
	}
	// Una caja desplazada por encima del viewport se recorta a su parte visible.
	above := renderclient.Box{X: 10, Y: -30, Width: 40, Height: 60}
	if got, want := cropForImage(above, 220, 220, 220), image.Rect(10, 0, 50, 30); got != want {
		t.Fatalf("crop = %v, want %v", got, want)
	}
	// Las filas disponibles acotan el alto para que el terminal no desplace la
	// pantalla al pintar el gráfico.
	tall := renderclient.Box{X: 0, Y: 0, Width: 10, Height: 100}
	if got, want := cropForImage(tall, 220, 220, 22), image.Rect(0, 0, 10, 22); got != want {
		t.Fatalf("crop = %v, want %v", got, want)
	}
	// Una caja sin área no se recorta ni se dibuja.
	if got := cropForImage(renderclient.Box{X: 0, Y: 0, Width: 0, Height: 0}, 220, 220, 220); !got.Empty() {
		t.Fatalf("crop = %v, want an empty rectangle", got)
	}
}

// TestEncodeSixelEmitsDCSRasterAttributesAndPalette comprueba las secuencias
// exactas: introducción DCS, atributos de trama, paleta RGB y ST final.
func TestEncodeSixelEmitsDCSRasterAttributesAndPalette(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	source.Set(0, 0, color.NRGBA{R: 255, A: 255})
	source.Set(1, 0, color.NRGBA{B: 255, A: 255})
	source.Set(0, 1, color.NRGBA{R: 255, A: 255})
	source.Set(1, 1, color.NRGBA{B: 255, A: 255})

	encoded, ok := encodeSixel(source, source.Bounds())
	if !ok {
		t.Fatal("encodeSixel refused a 2x2 image")
	}
	if !strings.HasPrefix(encoded.seq, "\x1bP0;1;0q") {
		t.Fatalf("sequence = %q, want the DCS introducer", encoded.seq)
	}
	if !strings.Contains(encoded.seq, `"1;1;2;2`) {
		t.Fatalf("sequence = %q, want the raster attributes", encoded.seq)
	}
	if !strings.Contains(encoded.seq, "#180;2;100;0;0") {
		t.Fatalf("sequence = %q, want the red register", encoded.seq)
	}
	if !strings.Contains(encoded.seq, "#5;2;0;0;100") {
		t.Fatalf("sequence = %q, want the blue register", encoded.seq)
	}
	if !strings.HasSuffix(encoded.seq, "\x1b\\") {
		t.Fatalf("sequence = %q, want ST at the end", encoded.seq)
	}
	if encoded.width != 2 || encoded.height != 2 {
		t.Fatalf("encoded %dx%d, want 2x2", encoded.width, encoded.height)
	}
}

// TestEncodeSixelKeepsThePayloadInsideTheSixelAlphabet evita que un píxel
// inesperado se cuele como carácter de control en la secuencia.
func TestEncodeSixelKeepsThePayloadInsideTheSixelAlphabet(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 12, 12))
	for y := 0; y < 12; y++ {
		for x := 0; x < 12; x++ {
			source.Set(x, y, color.NRGBA{R: uint8(x * 20), G: uint8(y * 20), B: 90, A: 255})
		}
	}
	encoded, ok := encodeSixel(source, source.Bounds())
	if !ok {
		t.Fatal("encodeSixel refused a 12x12 image")
	}
	body := strings.TrimSuffix(strings.TrimPrefix(encoded.seq, "\x1bP0;1;0q"), "\x1b\\")
	for _, r := range body {
		switch {
		case r >= '?' && r <= '~':
		case r >= '0' && r <= '9':
		case r == '#', r == '$', r == '-', r == '!', r == ';', r == '"':
		default:
			t.Fatalf("payload carries %q, outside the sixel alphabet: %q", r, encoded.seq)
		}
	}
	if !strings.Contains(body, "-") {
		t.Fatalf("a 12-row image has no band separator: %q", encoded.seq)
	}
}

// TestEncodeSixelRefusesAnEmptyRectangle deja el marcador en su sitio cuando no
// hay nada que pintar.
func TestEncodeSixelRefusesAnEmptyRectangle(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	if _, ok := encodeSixel(source, image.Rect(2, 2, 2, 2)); ok {
		t.Fatal("encodeSixel accepted an empty rectangle")
	}
}

// TestEncodeSixelCapsTheColorsOfEachBand acota el payload de una imagen con
// muchos tonos: como mucho, dieciséis pasos por banda de seis filas.
func TestEncodeSixelCapsTheColorsOfEachBand(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 120, 60))
	for y := 0; y < 60; y++ {
		for x := 0; x < 120; x++ {
			source.Set(x, y, color.NRGBA{R: uint8(x * 2), G: uint8(y * 4), B: uint8(x * y), A: 255})
		}
	}
	encoded, ok := encodeSixel(source, source.Bounds())
	if !ok {
		t.Fatal("a noisy 120x60 crop was refused")
	}
	bands := (60 + 5) / 6
	if got := strings.Count(encoded.seq, ";2;"); got > bands*sixelColorsPerBand {
		t.Fatalf("palette definitions = %d, want at most %d", got, bands*sixelColorsPerBand)
	}
	if len(encoded.seq) > sixelMaxBytes {
		t.Fatalf("sequence is %d bytes, over the %d budget", len(encoded.seq), sixelMaxBytes)
	}
}
