// Package render describes how a message body reaches the terminal.
//
// The application stays in Go. HTML and CSS interpretation runs in an engine,
// which may be a subprocess written in another language. That engine returns
// geometry in terminal cells, never a whole-document image:
//
//   - The TUI owns the screen, the scroll position and the key handling, so the
//     engine reports where things go and the TUI decides when they are drawn.
//   - Text and links stay addressable. A raster body cannot be selected,
//     searched or clicked, which is why the earlier SIXEL demo needed a separate
//     link list.
//   - Images are placed by the caller. The engine names the rectangle and the
//     resource; the TUI reserves the cells and writes the graphics sequence
//     itself, so text and graphics never interleave on separate writers.
//
// Capabilities differ per engine. A layout engine such as litehtml can report
// text, links and images; a browser engine driven as a subprocess may only
// produce a raster, which Result exposes through Capabilities.RasterOnly.
package render

import (
	"context"
	"fmt"
	"strings"
)

// Renderer turns an HTML document into terminal geometry. Close releases the
// engine; it must be safe to call more than once.
type Renderer interface {
	Render(ctx context.Context, document Document, viewport Viewport) (Result, error)
	Close() error
}

// Document is one message body with the resources already resolved from the
// MIME message. Resources maps a source reference, such as "cid:logo.png", to
// its bytes. The engine must not fetch anything.
type Document struct {
	Name      string            `json:"name"`
	HTML      []byte            `json:"html"`
	Resources map[string][]byte `json:"resources,omitempty"`
}

// Viewport is the reader panel in terminal cells.
type Viewport struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// CapabilitySet states what an engine can report, so the caller can degrade
// instead of guessing. Plain text reports only Text; a raster-only engine
// reports RasterOnly.
type CapabilitySet struct {
	Text       bool `json:"text,omitempty"`
	Links      bool `json:"links,omitempty"`
	Images     bool `json:"images,omitempty"`
	RasterOnly bool `json:"raster_only,omitempty"`
}

// Result is the structured answer. Width and Height are the cells the engine
// filled, never larger than the requested viewport.
type Result struct {
	Capabilities CapabilitySet `json:"capabilities,omitempty"`
	Width        int           `json:"width"`
	Height       int           `json:"height"`
	Text         []TextBlock   `json:"text,omitempty"`
	Images       []ImageBlock  `json:"images,omitempty"`
	Links        []LinkBlock   `json:"links,omitempty"`
	Raster       []byte        `json:"raster,omitempty"`
}

// TextBlock is one row of styled text. Col is a cell offset from the left edge.
type TextBlock struct {
	Row   int    `json:"row"`
	Col   int    `json:"col"`
	Spans []Span `json:"spans,omitempty"`
}

// Span is a run of text sharing one style.
type Span struct {
	Text  string `json:"text"`
	Style Style  `json:"style,omitempty"`
}

// Style lists the terminal attributes the caller can honour. Anything the
// engine cannot map stays false rather than being approximated.
type Style struct {
	Bold      bool `json:"bold,omitempty"`
	Italic    bool `json:"italic,omitempty"`
	Underline bool `json:"underline,omitempty"`
	Dim       bool `json:"dim,omitempty"`
}

// ImageBlock reserves cells for an image. Source is either a resource key from
// Document.Resources or an absolute URL the caller has already authorised.
type ImageBlock struct {
	Row    int    `json:"row"`
	Col    int    `json:"col"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Source string `json:"source"`
	Alt    string `json:"alt,omitempty"`
}

// LinkBlock is a clickable region. The caller validates URL again before it
// opens anything.
type LinkBlock struct {
	Row    int    `json:"row"`
	Col    int    `json:"col"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	URL    string `json:"url"`
}

// Validate rejects geometry that cannot be drawn inside the viewport. Engines
// are untrusted input: a buggy or hostile answer must fail here, not corrupt the
// screen.
func (r Result) Validate(viewport Viewport) error {
	if r.Width <= 0 || r.Height <= 0 {
		return fmt.Errorf("render: empty result geometry %dx%d", r.Width, r.Height)
	}
	if r.Width > viewport.Cols || r.Height > viewport.Rows {
		return fmt.Errorf("render: result %dx%d exceeds viewport %dx%d", r.Width, r.Height, viewport.Cols, viewport.Rows)
	}
	if r.Capabilities.RasterOnly && len(r.Raster) == 0 {
		return fmt.Errorf("render: raster-only result carries no raster")
	}
	for _, block := range r.Text {
		if err := fits(block.Row, block.Col, 1, 1, r); err != nil {
			return err
		}
		width := 0
		for _, span := range block.Spans {
			if strings.ContainsFunc(span.Text, control) {
				return fmt.Errorf("render: text span carries a control character at row %d", block.Row)
			}
			width += len([]rune(span.Text))
		}
		if block.Col+width > r.Width {
			return fmt.Errorf("render: text block at row %d is %d cells wide, beyond %d", block.Row, block.Col+width, r.Width)
		}
	}
	for _, block := range r.Images {
		if err := fits(block.Row, block.Col, block.Width, block.Height, r); err != nil {
			return err
		}
	}
	for _, block := range r.Links {
		if err := fits(block.Row, block.Col, block.Width, block.Height, r); err != nil {
			return err
		}
	}
	return nil
}

// control reports runes that must never reach the terminal: C0, DEL, and the C1
// range. Untrusted message text can carry them, and a span drawn verbatim would
// let the message drive the terminal.
func control(r rune) bool {
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f)
}

func fits(row, col, width, height int, r Result) error {
	if row < 0 || col < 0 || width <= 0 || height <= 0 {
		return fmt.Errorf("render: block at %d,%d with size %dx%d is not drawable", row, col, width, height)
	}
	if row+height > r.Height || col+width > r.Width {
		return fmt.Errorf("render: block at %d,%d with size %dx%d exceeds %dx%d", row, col, width, height, r.Width, r.Height)
	}
	return nil
}

// Canvas flattens the text blocks into rows of plain cells. It exists for tests,
// for the plain-text fallback and for copying a message to the clipboard; the
// styled view renders spans directly.
func (r Result) Canvas() []string {
	lines := make([][]rune, r.Height)
	for i := range lines {
		lines[i] = []rune(strings0(r.Width))
	}
	for _, block := range r.Text {
		if block.Row < 0 || block.Row >= r.Height {
			continue
		}
		col := block.Col
		for _, span := range block.Spans {
			for _, cell := range span.Text {
				if col >= 0 && col < r.Width {
					lines[block.Row][col] = cell
				}
				col++
				if col >= r.Width {
					break
				}
			}
			if col >= r.Width {
				break
			}
		}
	}
	rows := make([]string, r.Height)
	for i, line := range lines {
		rows[i] = strings.TrimRight(string(line), " ")
	}
	return rows
}

func strings0(n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]rune, n)
	for i := range b {
		b[i] = ' '
	}
	return string(b)
}
