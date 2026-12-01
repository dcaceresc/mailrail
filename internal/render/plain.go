package render

import (
	"context"
	"fmt"
	"strings"

	"golang.org/x/net/html"
)

// PlainText is the reference engine and the fallback: it keeps the message
// readable when no HTML engine is available or the terminal cannot draw
// graphics. It reports text only, so it never promises links or images.
type PlainText struct{}

func (*PlainText) Close() error { return nil }

func (*PlainText) Render(_ context.Context, document Document, viewport Viewport) (Result, error) {
	if viewport.Cols <= 0 || viewport.Rows <= 0 {
		return Result{}, fmt.Errorf("render: plain text needs a visible viewport, got %dx%d", viewport.Cols, viewport.Rows)
	}
	result := Result{
		Width:        viewport.Cols,
		Height:       viewport.Rows,
		Capabilities: CapabilitySet{Text: true},
	}
	for row, line := range wrap(extractText(document.HTML), viewport.Cols, viewport.Rows) {
		if line == "" {
			continue
		}
		result.Text = append(result.Text, TextBlock{Row: row, Spans: []Span{{Text: line}}})
	}
	return result, nil
}

// extractText walks the document and keeps the text a reader expects, dropping
// content that only scripts or style rules would read.
func extractText(source []byte) string {
	root, err := html.Parse(strings.NewReader(string(source)))
	if err != nil {
		return strings.TrimSpace(string(source))
	}
	var out strings.Builder
	var walk func(*html.Node, bool)
	walk = func(node *html.Node, hidden bool) {
		if node.Type == html.ElementNode {
			switch node.Data {
			case "script", "style", "head", "title":
				hidden = true
			case "br", "p", "div", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6", "table":
				out.WriteString("\n")
			}
		}
		if node.Type == html.TextNode && !hidden {
			// El texto del correo nunca debe llevar secuencias de control al terminal.
			out.WriteString(strings.Map(func(r rune) rune {
				if control(r) {
					return -1
				}
				return r
			}, node.Data))
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child, hidden)
		}
		if node.Type == html.ElementNode {
			switch node.Data {
			case "p", "div", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6", "table":
				out.WriteString("\n")
			}
		}
	}
	walk(root, false)
	return out.String()
}

// wrap folds the extracted text into rows of at most width cells and stops at
// the last visible row, so a long message never allocates the whole document.
func wrap(text string, width, rows int) []string {
	var lines []string
	flush := func(words []string) {
		for _, paragraph := range words {
			if paragraph == "" {
				continue
			}
			if len(lines) >= rows {
				return
			}
			lines = append(lines, paragraph)
		}
	}
	for _, paragraph := range strings.Split(text, "\n") {
		words := strings.Fields(paragraph)
		if len(words) == 0 {
			continue
		}
		current := ""
		var folded []string
		for _, word := range words {
			// Una palabra más larga que el panel se corta: si no, el bloque de texto
			// desbordaría el ancho reservado y la validación lo rechazaría.
			for len(word) > width {
				if current != "" {
					folded = append(folded, current)
					current = ""
				}
				folded = append(folded, word[:width])
				word = word[width:]
			}
			switch {
			case current == "":
				current = word
			case len(current)+1+len(word) <= width:
				current += " " + word
			default:
				folded = append(folded, current)
				current = word
			}
			if len(lines)+len(folded) >= rows {
				break
			}
		}
		if current != "" {
			folded = append(folded, current)
		}
		flush(folded)
	}
	return lines
}
