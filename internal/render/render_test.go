package render

import (
	"context"
	"encoding/json"
	"testing"
)

func TestResultRoundTripsThroughTheWireFormat(t *testing.T) {
	want := Result{
		Capabilities: CapabilitySet{Text: true, Links: true, Images: true},
		Width:        80,
		Height:       24,
		Text: []TextBlock{{
			Row: 0, Col: 0,
			Spans: []Span{{Text: "Hola", Style: Style{Bold: true}}, {Text: " mundo"}},
		}},
		Images: []ImageBlock{{Row: 4, Col: 2, Width: 10, Height: 3, Source: "cid:logo", Alt: "Logo"}},
		Links:  []LinkBlock{{Row: 8, Col: 0, Width: 12, Height: 1, URL: "https://example.invalid"}},
	}
	wire, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got Result
	if err := json.Unmarshal(wire, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Width != want.Width || got.Height != want.Height || got.Capabilities != want.Capabilities {
		t.Fatalf("envelope mismatch: %+v", got)
	}
	if len(got.Text) != 1 || got.Text[0].Spans[0].Style.Bold != true || got.Text[0].Spans[1].Text != " mundo" {
		t.Fatalf("text blocks lost in transit: %+v", got.Text)
	}
	if len(got.Images) != 1 || got.Images[0].Alt != "Logo" || got.Images[0].Source != "cid:logo" {
		t.Fatalf("image blocks lost in transit: %+v", got.Images)
	}
	if len(got.Links) != 1 || got.Links[0].URL != "https://example.invalid" {
		t.Fatalf("link blocks lost in transit: %+v", got.Links)
	}
}

func TestUnknownEngineFieldsAreIgnored(t *testing.T) {
	var got Result
	if err := json.Unmarshal([]byte(`{"width":10,"height":2,"extra":{"nested":true}}`), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Width != 10 || got.Height != 2 {
		t.Fatalf("known fields lost: %+v", got)
	}
}

func TestResultRejectsAGeometryOutsideTheViewport(t *testing.T) {
	viewport := Viewport{Cols: 20, Rows: 5}
	inside := Result{Width: 20, Height: 5, Text: []TextBlock{{Row: 4, Col: 19}}}
	if err := inside.Validate(viewport); err != nil {
		t.Fatalf("valid result rejected: %v", err)
	}
	for name, result := range map[string]Result{
		"column": {Width: 20, Height: 5, Text: []TextBlock{{Row: 0, Col: -1}}},
		"row":    {Width: 20, Height: 5, Text: []TextBlock{{Row: 9, Col: 0}}},
		"image":  {Width: 20, Height: 5, Images: []ImageBlock{{Row: 0, Col: 0, Width: 25, Height: 1}}},
		"link":   {Width: 20, Height: 5, Links: []LinkBlock{{Row: 1, Col: 0, Width: 2, Height: 9}}},
		"size":   {Width: 0, Height: 5},
	} {
		t.Run(name, func(t *testing.T) {
			if err := result.Validate(viewport); err == nil {
				t.Fatal("out-of-bounds result accepted")
			}
		})
	}
}

func TestCanvasUsesCellsAndHonoursTheResultBoundary(t *testing.T) {
	result := Result{Width: 6, Height: 2, Text: []TextBlock{{Row: 0, Col: 0, Spans: []Span{{Text: "abcdefgh"}}}, {Row: 9, Col: 0, Spans: []Span{{Text: "outside"}}}}}
	lines := result.Canvas()
	if len(lines) != 2 {
		t.Fatalf("canvas has %d rows, want 2", len(lines))
	}
	if lines[0] != "abcdef" {
		t.Fatalf("first row = %q, want the first six cells", lines[0])
	}
	if lines[1] != "" {
		t.Fatalf("second row = %q, want a blank row", lines[1])
	}
}

func TestPlainTextRendererReportsItsCapabilities(t *testing.T) {
	renderer := &PlainText{}
	document := Document{Name: "mensaje.eml", HTML: []byte(`<p>Hola <b>mundo</b></p><p>Segunda línea</p>`)}
	result, err := renderer.Render(context.Background(), document, Viewport{Cols: 40, Rows: 10})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !result.Capabilities.Text || result.Capabilities.Images || result.Capabilities.Links {
		t.Fatalf("plain text must report text only: %+v", result.Capabilities)
	}
	if result.Width != 40 || result.Height != 10 {
		t.Fatalf("result must fill the viewport: %+v", result)
	}
	if err := result.Validate(Viewport{Cols: 40, Rows: 10}); err != nil {
		t.Fatalf("plain text produced out-of-bounds geometry: %v", err)
	}
	canvas := result.Canvas()
	if canvas[0] != "Hola mundo" {
		t.Fatalf("first paragraph = %q", canvas[0])
	}
	if canvas[1] != "Segunda línea" {
		t.Fatalf("second paragraph = %q, want its own row", canvas[1])
	}
	if renderer.Close() != nil {
		t.Fatal("plain text renderer must close cleanly")
	}
}

func TestPlainTextKeepsVerticalRhythmWithoutBleedingBetweenMessages(t *testing.T) {
	renderer := &PlainText{}
	view := Viewport{Cols: 20, Rows: 4}
	first, err := renderer.Render(context.Background(), Document{HTML: []byte("uno dos tres cuatro cinco seis")}, view)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if got := first.Canvas()[0]; got != "uno dos tres cuatro" {
		t.Fatalf("wrapped row = %q", got)
	}
	if got := first.Canvas()[1]; got != "cinco seis" {
		t.Fatalf("second wrapped row = %q", got)
	}
	second, err := renderer.Render(context.Background(), Document{HTML: []byte("nuevo")}, view)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if got := second.Canvas()[1]; got != "" {
		t.Fatalf("previous message leaked into the next render: %q", got)
	}
}

func TestPlainTextDecodesEntitiesAndDropsMarkupThatHasNoText(t *testing.T) {
	renderer := &PlainText{}
	result, err := renderer.Render(context.Background(), Document{HTML: []byte(`<style>p{color:red}</style><script>alert(1)</script><p>a &amp; b &lt;c&gt;</p>`)}, Viewport{Cols: 40, Rows: 5})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if got := result.Canvas()[0]; got != "a & b <c>" {
		t.Fatalf("entities or hidden content mishandled: %q", got)
	}
}
