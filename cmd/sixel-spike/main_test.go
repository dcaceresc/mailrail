package main

import (
	"bytes"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestBodyFrames(t *testing.T) {
	var out bytes.Buffer
	m := &spike{out: &out}
	draw := func(msg tea.Msg) string {
		t.Helper()
		out.Reset()
		m.Update(msg)
		return out.String()
	}
	first := draw(tea.WindowSizeMsg{Width: 90, Height: 30})
	if !strings.HasPrefix(first, "\x1b[2J") || !strings.Contains(first, "\x1b[4;18H\x1bPq") || strings.Count(first, "\x1bPq") != 1 {
		t.Fatalf("expected one SIXEL region anchored in the body: %q", first)
	}
	payload := func(frame string) string {
		_, rest, _ := strings.Cut(frame, "\x1bPq")
		data, _, _ := strings.Cut(rest, "\x1b\\")
		return data
	}
	key := func(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }
	scrolled := draw(tea.KeyMsg{Type: tea.KeyDown})
	if !strings.Contains(scrolled, "Offset: 1") || payload(scrolled) == payload(first) {
		t.Fatal("scroll must change the visible raster")
	}
	next := draw(key('n'))
	if !strings.Contains(next, "Message 2") || !strings.Contains(next, "Offset: 0") || payload(next) == payload(first) {
		t.Fatal("changing message must reset scroll and replace the raster")
	}
	for _, msg := range []tea.Msg{key('t'), tea.WindowSizeMsg{Width: 30, Height: 8}} {
		frame := draw(msg)
		if !strings.HasPrefix(frame, "\x1b[2J") || strings.Contains(frame, "\x1bPq") {
			t.Fatalf("text fallback must repaint without SIXEL: %q", frame)
		}
	}
	draw(key('t'))
	resized := draw(tea.WindowSizeMsg{Width: 52, Height: 14})
	if payload(resized) == "" || payload(resized) == payload(next) {
		t.Fatal("resize must recompute raster dimensions")
	}
}
