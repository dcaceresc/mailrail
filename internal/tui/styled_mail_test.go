package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func TestStyledMailPreservesReadableHTMLAndFiltersActiveContent(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })
	input := `<style>/* branding */ .notice{color:rgb(255 0 0);background-color:#0000ff} td{font-weight:bold}</style><h2>Release briefing</h2><p class="notice">Rollout <em>checklist</em>.</p><ol><li>First step</li><li>Second step</li></ol><table><tr><th>Time</th><th>Step</th></tr><tr><td>09:00</td><td>Deploy</td></tr></table><script>forbidden</script><iframe>forbidden</iframe><img src="https://example.invalid/pixel"><p>First&#27;[31m&#8238; line.</p>`
	doc := parseStyledMail(input)
	for _, text := range []string{"Release briefing", "Rollout checklist.", "1. First step", "2. Second step", "Time | Step", "09:00 | Deploy"} {
		if !strings.Contains(doc.text(), text) {
			t.Errorf("missing %q in %q", text, doc.text())
		}
	}
	if strings.ContainsAny(doc.text(), "\x1b\u202e") || strings.Contains(doc.text(), "forbidden") || strings.Contains(doc.text(), "example.invalid") {
		t.Fatalf("unsafe or unexpected content %q", doc.text())
	}
	rows := doc.lines(20)
	paint := strings.Join(rows, "\n")
	for _, seq := range []string{"38;2;255;0;0", "48;2;0;0;255"} {
		if !strings.Contains(paint, seq) {
			t.Errorf("missing generated style %q: %q", seq, paint)
		}
	}
	var columns []int
	for _, line := range rows {
		if plain := ansi.Strip(line); strings.Contains(plain, "Time") || strings.Contains(plain, "09:00") {
			before, _, ok := strings.Cut(plain, "|")
			if ok {
				columns = append(columns, ansi.StringWidth(before))
			}
		}
		if ansi.StringWidth(line) > 20 {
			t.Fatalf("line exceeds viewport: %q", line)
		}
	}
	if len(columns) != 2 || columns[0] != columns[1] {
		t.Fatalf("misaligned table: %q", rows)
	}
}

func TestStyledMailWrapKeepsWholeWordsAndStyles(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })
	doc := parseStyledMail(`<p style="color:rgb(255,0,0)">alpha beta gamma review.</p><p>界界界界界界</p>`)
	rows := doc.lines(9)
	if len(rows) < 4 || !strings.Contains(rows[0], "38;2;255;0;0") || !strings.Contains(rows[1], "38;2;255;0;0") {
		t.Fatalf("style not continued: %q", rows)
	}
	if !strings.Contains(ansi.Strip(strings.Join(rows, "\n")), "review.") {
		t.Fatalf("word split unnecessarily: %q", rows)
	}
	for _, line := range rows {
		if ansi.StringWidth(line) > 9 {
			t.Fatalf("overflow %q", line)
		}
	}
}
