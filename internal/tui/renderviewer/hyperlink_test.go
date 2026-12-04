package renderviewer

import (
	"bytes"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"mailrail/internal/renderclient"
)

// testLinkHref es el href que usan las pruebas de OSC 8: un https simple, de
// forma que la URL emitida sea exactamente la del mensaje.
const testLinkHref = "https://example.invalid/a"

// linkLayout es una fila con una sola tirada y el href que se le pase. El mismo
// texto con href vacío da el dibujo anterior al cambio, que es la referencia de
// anchura.
func linkLayout(href string) renderclient.Layout {
	return renderclient.Layout{
		Viewport: renderclient.Viewport{Width: 260, Height: 220},
		TextRuns: []renderclient.TextRun{{
			Text: "Enlace", Box: renderclient.Box{X: 0, Y: 0, Width: 60, Height: 18},
			FontSize: 15, Color: "#1155cc", Href: href,
		}},
	}
}

// hyperlinkOpenFor es la secuencia exacta que el visor debe emitir antes del
// texto de un enlace: OSC 8 con el href y ST de cierre.
func hyperlinkOpenFor(href string) string { return "\x1b]8;;" + href + "\x1b\\" }

// TestLinkEmitsOSC8AroundItsText fija los bytes exactos de una fila con un
// enlace: OSC 8 antes del color y de los atributos, el texto y el cierre de
// OSC 8 antes del reinicio de atributos.
func TestLinkEmitsOSC8AroundItsText(t *testing.T) {
	line := drawLayout(linkLayout(testLinkHref), 40, 1, "", nil, nil)[0]
	want := hyperlinkOpenFor(testLinkHref) +
		"\x1b[38;2;17;85;204m\x1b[4m" + "Enlace" +
		hyperlinkClose + "\x1b[0m"
	if line != want {
		t.Fatalf("link row = %q, want %q", line, want)
	}
}

// TestFocusedLinkEmitsReverseInsideTheSameHyperlink: el foco no abre un segundo
// enlace ni cierra el primero; el vídeo inverso vive dentro, después del color y
// del subrayado.
func TestFocusedLinkEmitsReverseInsideTheSameHyperlink(t *testing.T) {
	line := drawLayout(linkLayout(testLinkHref), 40, 1, testLinkHref, nil, nil)[0]
	want := hyperlinkOpenFor(testLinkHref) +
		"\x1b[38;2;17;85;204m\x1b[4m\x1b[7m" + "Enlace" +
		hyperlinkClose + "\x1b[0m"
	if line != want {
		t.Fatalf("focused link row = %q, want %q", line, want)
	}
	if opens := strings.Count(line, "\x1b]8;;") - strings.Count(line, hyperlinkClose); opens != 1 {
		t.Fatalf("the row opened %d hyperlinks, want one: %q", opens, line)
	}
}

// TestUnsafeLinkURLsEmitNoOSC8: el href del mensaje no se copia a una secuencia.
// La misma regla que decide si se puede abrir (solo http, https y mailto) más el
// rechazo de los bytes que cerrarían la OSC 8 por su cuenta (controles, espacios
// y barra invertida). El texto sigue dibujado con su color y su subrayado.
func TestUnsafeLinkURLsEmitNoOSC8(t *testing.T) {
	for name, href := range map[string]string{
		"control character": "https://example.invalid/\x01",
		"escape":            "https://example.invalid/\x1b]8;;https://evil.invalid/",
		"bell":              "https://example.invalid/\x07",
		"backslash":         "https://example.invalid/a\\b",
		"space":             "https://example.invalid/a b",
		"javascript":        "javascript:alert(1)",
		"file":              "file:///etc/passwd",
		"data":              "data:text/html,<script>alert(1)</script>",
		"relative":          "../secreto",
		"empty":             "",
	} {
		t.Run(name, func(t *testing.T) {
			line := drawLayout(linkLayout(href), 40, 1, "", nil, nil)[0]
			if strings.Contains(line, "\x1b]8;") {
				t.Fatalf("a refused href emitted OSC 8: %q", line)
			}
			if !strings.Contains(line, "Enlace") {
				t.Fatalf("the link text disappeared with its href: %q", line)
			}
		})
	}
}

// TestHyperlinkDoesNotChangeTheVisibleWidth: las dos secuencias de OSC 8 son de
// ancho cero para el terminal y para el recuento de celdas del visor. La misma
// tirada dibujada como enlace y como texto normal mide lo mismo; solo cambian los
// bytes.
func TestHyperlinkDoesNotChangeTheVisibleWidth(t *testing.T) {
	linked := drawLayout(linkLayout(testLinkHref), 40, 1, "", nil, nil)[0]
	plain := drawLayout(linkLayout(""), 40, 1, "", nil, nil)[0]
	if got, want := ansi.StringWidth(linked), ansi.StringWidth(plain); got != want {
		t.Fatalf("the hyperlink changed the visible width: %d cells, want %d (%q vs %q)", got, want, linked, plain)
	}
	if got, want := ansi.Strip(linked), ansi.Strip(plain); got != want {
		t.Fatalf("the hyperlink changed the visible text: %q, want %q", got, want)
	}
	if got := ansi.StringWidth(linked); got != len("Enlace") {
		t.Fatalf("the row is %d cells wide, want %d", got, len("Enlace"))
	}
	if len(linked) <= len(plain) {
		t.Fatalf("the row carries no extra bytes: %q", linked)
	}
}

// TestHyperlinkKeepsTheTruncationMarkInsideIt: el corte con … sigue en la misma
// celda y en la misma anchura, y la marca queda dentro del enlace.
func TestHyperlinkKeepsTheTruncationMarkInsideIt(t *testing.T) {
	long := func(href string) renderclient.Layout {
		layout := linkLayout(href)
		layout.TextRuns[0].Text = "una tirada mucho mas larga que su caja"
		layout.TextRuns[0].Box.Width = 65
		return layout
	}
	linked := drawLayout(long(testLinkHref), 40, 1, "", nil, nil)[0]
	plain := drawLayout(long(""), 40, 1, "", nil, nil)[0]
	if !strings.Contains(ansi.Strip(linked), "…") {
		t.Fatalf("the truncation mark disappeared: %q", linked)
	}
	if got, want := ansi.StringWidth(linked), ansi.StringWidth(plain); got != want {
		t.Fatalf("the hyperlink changed the truncated width: %d cells, want %d (%q vs %q)", got, want, linked, plain)
	}
	if got := ansi.StringWidth(linked); got > 40 {
		t.Fatalf("the row overflowed the terminal: %d cells", got)
	}
	if !strings.Contains(linked, "…") || strings.Index(linked, "…") > strings.LastIndex(linked, hyperlinkClose) {
		t.Fatalf("the truncation mark fell outside the hyperlink: %q", linked)
	}
}

// TestOSC8IsClosedBeforeTheOSC52Payload: la copia se escribe después del frame y
// ninguna OSC 8 queda abierta cuando empieza, así que las dos secuencias no se
// anidan y ninguna corrompe a la otra.
func TestOSC8IsClosedBeforeTheOSC52Payload(t *testing.T) {
	engine := &fakeEngine{}
	engine.layout, engine.page = fixtureLayout()
	viewer := newTestModel(t, engine, "fixtures/fake.html")
	var out bytes.Buffer
	if err := RunSnapshot(viewer, 40, 12, &out, "0,0:3,0", true); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	frame := out.String()
	clipboardAt := strings.Index(frame, "\x1b]52;c;")
	if clipboardAt < 0 {
		t.Fatalf("the clipboard sequence is missing: %q", frame)
	}
	before := frame[:clipboardAt]
	closes := strings.Count(before, hyperlinkClose)
	opens := strings.Count(before, "\x1b]8;;") - closes
	if opens == 0 {
		t.Fatalf("the frame has no OSC 8 to nest: %q", before)
	}
	if opens != closes {
		t.Fatalf("%d hyperlinks opened and %d closed before OSC 52: %q", opens, closes, before)
	}
}
