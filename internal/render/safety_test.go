package render

import (
	"context"
	"strings"
	"testing"
)

func TestValidateRejectsControlCharactersInSpans(t *testing.T) {
	for name, text := range map[string]string{
		"escape":      "\x1b[2J",
		"osc":         "\x1b]8;;https://example.invalid\x07",
		"c0":          "a\x00b",
		"c1":          "a\u009bb",
		"delete":      "a\u007fb",
		"line feed":   "a\nb",
		"carriage":    "a\rb",
		"backspace":   "a\bb",
		"entity form": "a\x1bb",
	} {
		t.Run(name, func(t *testing.T) {
			result := Result{Width: 10, Height: 1, Text: []TextBlock{{Spans: []Span{{Text: text}}}}}
			if err := result.Validate(Viewport{Cols: 10, Rows: 1}); err == nil {
				t.Fatalf("control characters accepted in span text: %q", text)
			}
		})
	}
}

func TestValidateRejectsSpansWiderThanTheResult(t *testing.T) {
	result := Result{Width: 10, Height: 2, Text: []TextBlock{
		{Row: 0, Col: 5, Spans: []Span{{Text: "abcdefg"}}},
		{Row: 1, Col: 0, Spans: []Span{{Text: "abc"}, {Text: "defghijkl"}}},
	}}
	if err := result.Validate(Viewport{Cols: 10, Rows: 2}); err == nil {
		t.Fatal("span text wider than the result accepted")
	}
	fits := Result{Width: 10, Height: 1, Text: []TextBlock{{Row: 0, Col: 5, Spans: []Span{{Text: "abcde"}}}}}
	if err := fits.Validate(Viewport{Cols: 10, Rows: 1}); err != nil {
		t.Fatalf("span that ends exactly at the edge rejected: %v", err)
	}
}

func TestPlainTextDropsControlCharactersFromAMessage(t *testing.T) {
	renderer := &PlainText{}
	result, err := renderer.Render(context.Background(), Document{HTML: []byte("<p>a\x1b[31mb&#27;]8;;x\x07 c\u009b2Jd</p>")}, Viewport{Cols: 40, Rows: 2})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if err := result.Validate(Viewport{Cols: 40, Rows: 2}); err != nil {
		t.Fatalf("plain text produced an unacceptable result: %v", err)
	}
	for _, block := range result.Text {
		for _, span := range block.Spans {
			if strings.ContainsFunc(span.Text, control) {
				t.Fatalf("control characters survived: %q", span.Text)
			}
		}
	}
}

func TestPlainTextSplitsWordsLongerThanThePanel(t *testing.T) {
	renderer := &PlainText{}
	long := strings.Repeat("a", 25)
	result, err := renderer.Render(context.Background(), Document{HTML: []byte("<p>" + long + "</p>")}, Viewport{Cols: 10, Rows: 4})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if err := result.Validate(Viewport{Cols: 10, Rows: 4}); err != nil {
		t.Fatalf("long word escaped the panel: %v", err)
	}
	if got := result.Canvas()[2]; got != "aaaaa" {
		t.Fatalf("tail of the split word = %q, want the remaining five cells", got)
	}
}

func TestPlainTextRequiresAVisibleViewport(t *testing.T) {
	renderer := &PlainText{}
	for _, viewport := range []Viewport{{Cols: 0, Rows: 5}, {Cols: 20, Rows: 0}} {
		if _, err := renderer.Render(context.Background(), Document{HTML: []byte("<p>x</p>")}, viewport); err == nil {
			t.Fatalf("viewport %+v accepted", viewport)
		}
	}
}
