package renderclient

import (
	"math"
	"strings"
	"testing"
)

// reportedNumber y reportedFlag construyen los valores que el motor informa
// junto a su bandera de disponibilidad.
func reportedNumber(value float64) ReportedNumber {
	return ReportedNumber{Available: true, Value: &value}
}

func reportedFlag(value bool) ReportedFlag {
	return ReportedFlag{Available: true, Value: &value}
}

// validLayout es una maquetación que debe pasar, para que cada prueba rompa
// exactamente una regla y le atribuya el rechazo.
func validLayout() Layout {
	return Layout{
		DocumentID: 1,
		Engine:     "blitz",
		Fixture:    "fixtures/fake.html",
		Kind:       "html",
		Viewport:   Viewport{Width: 200, Height: 100},
		Scroll:     Scroll{Requested: 0, Applied: 0},
		Page:       PageSize{Width: 200, Height: 300},
		TextRuns: []TextRun{
			{Text: "Hola", Box: Box{X: 10, Y: 5, Width: 60, Height: 20}, FontSize: 15, FontWeight: reportedNumber(400), Italic: reportedFlag(false), Color: "#14202b"},
			{Text: "Título", Box: Box{X: 10, Y: 25, Width: 60, Height: 20}, FontSize: 22, FontWeight: reportedNumber(700), Italic: reportedFlag(false), Color: "#14202b"},
			{Text: "Cursiva", Box: Box{X: 10, Y: 30, Width: 60, Height: 20}, FontSize: 15, FontWeight: reportedNumber(400), Italic: reportedFlag(true), Color: "#14202b"},
			{Text: "Enlace", Box: Box{X: 10, Y: 40, Width: 60, Height: 18}, FontSize: 15, FontWeight: reportedNumber(400), Italic: reportedFlag(false), Color: "#1155cc", Href: "https://example.invalid/a"},
		},
		Links: []Link{
			{Href: "https://example.invalid/a", Box: Box{X: 10, Y: 40, Width: 60, Height: 18}, InViewport: true},
			{Href: "https://example.invalid/b", Box: Box{X: 0, Y: 0, Width: 40, Height: 0}, InViewport: true},
		},
		Images: []Image{
			{Src: "cid:logo", Box: Box{X: 100, Y: 10, Width: 50, Height: 50}, Available: true, InViewport: true},
			{Src: "https://cdn.example/hero.png", Box: Box{X: 0, Y: 90, Width: 200, Height: 0}, BlockedReason: "remote-blocked", InViewport: true},
		},
	}
}

func TestLayoutAcceptsTheGeometryTheEngineReallyReports(t *testing.T) {
	if err := validLayout().Validate(Viewport{Width: 200, Height: 100}); err != nil {
		t.Fatalf("valid layout rejected: %v", err)
	}
}

func TestTextRunBoldAndItalicFollowTheReportedStyleOnly(t *testing.T) {
	layout := validLayout()
	for name, testCase := range map[string]struct {
		weight ReportedNumber
		italic ReportedFlag
		bold   bool
		slant  bool
	}{
		"body":                 {reportedNumber(400), reportedFlag(false), false, false},
		"light":                {reportedNumber(300), reportedFlag(false), false, false},
		"bold keyword":         {reportedNumber(700), reportedFlag(false), true, false},
		"semi-bold 600":        {reportedNumber(600), reportedFlag(false), true, false},
		"below the line":       {reportedNumber(599), reportedFlag(false), false, false},
		"italic":               {reportedNumber(400), reportedFlag(true), false, true},
		"bold italic":          {reportedNumber(800), reportedFlag(true), true, true},
		"nothing said":         {ReportedNumber{}, ReportedFlag{}, false, false},
		"flag without a value": {ReportedNumber{Available: true}, ReportedFlag{Available: true}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			run := layout.TextRuns[0]
			run.FontWeight, run.Italic = testCase.weight, testCase.italic
			if got := run.Bold(); got != testCase.bold {
				t.Fatalf("Bold() = %v, want %v for weight %+v", got, testCase.bold, testCase.weight)
			}
			if got := run.IsItalic(); got != testCase.slant {
				t.Fatalf("IsItalic() = %v, want %v for italic %+v", got, testCase.slant, testCase.italic)
			}
		})
	}
}

func TestLayoutRefusesGeometryThatCannotBeDrawn(t *testing.T) {
	viewport := Viewport{Width: 200, Height: 100}
	for name, testCase := range map[string]struct {
		mutate func(*Layout)
		want   string
	}{
		"control character in text": {
			func(l *Layout) { l.TextRuns[0].Text = "a\x1b[2Jb" },
			"control character",
		},
		"control character in href": {
			func(l *Layout) { l.TextRuns[1].Href = "https://example.invalid/\x07" },
			"control characters",
		},
		"control character in image src": {
			func(l *Layout) { l.Images[0].Src = "cid:\x1b[31m" },
			"control characters",
		},
		"zero width text run": {
			func(l *Layout) { l.TextRuns[0].Width = 0 },
			"no area",
		},
		"zero height text run": {
			func(l *Layout) { l.TextRuns[0].Height = 0 },
			"no area",
		},
		"negative image size": {
			func(l *Layout) { l.Images[0].Width = -5 },
			"negative size",
		},
		"non-finite box": {
			func(l *Layout) { l.TextRuns[0].X = math.NaN() },
			"non-finite",
		},
		"absurd coordinates": {
			func(l *Layout) { l.Links[0].X = maxPageDimension + 1 },
			"beyond the",
		},
		"colour that is not a triplet": {
			func(l *Layout) { l.TextRuns[0].Color = "red;border:0" },
			"colour",
		},
		"weight below CSS's range": {
			func(l *Layout) { l.TextRuns[1].FontWeight = reportedNumber(0) },
			"font weight",
		},
		"weight above CSS's range": {
			func(l *Layout) { l.TextRuns[1].FontWeight = reportedNumber(5000) },
			"font weight",
		},
		"weight that is not a number": {
			func(l *Layout) { l.TextRuns[0].FontWeight = reportedNumber(math.NaN()) },
			"font weight",
		},
		"weight available without a value": {
			func(l *Layout) { l.TextRuns[0].FontWeight = ReportedNumber{Available: true} },
			"font weight",
		},
		"weight value without availability": {
			func(l *Layout) {
				l.TextRuns[0].FontWeight = ReportedNumber{Value: reportedNumber(700).Value}
			},
			"font weight",
		},
		"italic available without a value": {
			func(l *Layout) { l.TextRuns[0].Italic = ReportedFlag{Available: true} },
			"italic",
		},
		"italic value without availability": {
			func(l *Layout) { l.TextRuns[0].Italic = ReportedFlag{Value: reportedFlag(true).Value} },
			"italic",
		},
		"viewport other than the one requested": {
			func(l *Layout) { l.Viewport = Viewport{Width: 199, Height: 100} },
			"does not match",
		},
		"empty viewport": {
			func(l *Layout) { l.Viewport = Viewport{} },
			"empty viewport",
		},
		"empty document": {
			func(l *Layout) { l.Page = PageSize{} },
			"empty document",
		},
		"document beyond the limit": {
			func(l *Layout) { l.Page.Height = int(maxPageDimension) + 1 },
			"beyond the",
		},
		"scroll outside the document": {
			func(l *Layout) { l.Scroll.Applied = 301 },
			"outside the document",
		},
		"negative scroll": {
			func(l *Layout) { l.Scroll.Applied = -1 },
			"outside the document",
		},
		"visible link outside the viewport": {
			func(l *Layout) {
				l.Links[0] = Link{Href: "https://example.invalid/a", Box: Box{X: 400, Y: 400, Width: 10, Height: 10}, InViewport: true}
			},
			"claims to be visible",
		},
		"visible image outside the viewport": {
			func(l *Layout) {
				l.Images[0] = Image{Src: "cid:logo", Box: Box{X: 400, Y: 400, Width: 10, Height: 10}, InViewport: true}
			},
			"claims to be visible",
		},
	} {
		t.Run(name, func(t *testing.T) {
			layout := validLayout()
			testCase.mutate(&layout)
			err := layout.Validate(viewport)
			if err == nil {
				t.Fatalf("untrustworthy layout accepted: %+v", layout.TextRuns[0])
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("error %q does not mention %q", err, testCase.want)
			}
		})
	}
}

func TestLayoutKeepsTheArtifactsThatCannotBeDrawnOutOfTheDrawList(t *testing.T) {
	layout := validLayout()
	links := layout.FocusableLinks()
	if len(links) != 1 || links[0].Href != "https://example.invalid/a" {
		t.Fatalf("focusable links = %+v, want only the one with an area", links)
	}
	images := layout.ReportableImages()
	if len(images) != 1 || images[0].Src != "cid:logo" {
		t.Fatalf("reportable images = %+v, want only the one with an area", images)
	}
}

func TestSummaryRefusesAnAnswerForAnotherViewportOrDocument(t *testing.T) {
	valid := Summary{
		Viewport: Viewport{Width: 200, Height: 100},
		Page:     PageSize{Width: 200, Height: 300},
	}
	if err := valid.Validate(Viewport{Width: 200, Height: 100}); err != nil {
		t.Fatalf("valid summary rejected: %v", err)
	}
	for name, mutate := range map[string]func(*Summary){
		"viewport": func(s *Summary) { s.Viewport = Viewport{Width: 100, Height: 100} },
		"page":     func(s *Summary) { s.Page = PageSize{} },
		"scroll":   func(s *Summary) { s.Scroll.Applied = 400 },
		"images": func(s *Summary) {
			s.Images = ImageCounts{Total: 1, Available: 2}
		},
	} {
		t.Run(name, func(t *testing.T) {
			summary := valid
			mutate(&summary)
			if err := summary.Validate(Viewport{Width: 200, Height: 100}); err == nil {
				t.Fatalf("untrustworthy summary accepted: %+v", summary)
			}
		})
	}
}

func TestHitTestOutsideTheViewportCarriesNoTarget(t *testing.T) {
	viewport := Viewport{Width: 200, Height: 100}
	link := validLayout().Links[0]
	outside := Hit{X: -5, Y: 40, InViewport: false}
	if err := outside.Validate(viewport); err != nil {
		t.Fatalf("an outside hit with no target is valid: %v", err)
	}
	outside.Link = &link
	if err := outside.Validate(viewport); err == nil {
		t.Fatal("an outside hit with a target was accepted")
	}
	inside := Hit{X: 20, Y: 45, InViewport: true, Link: &link}
	if err := inside.Validate(viewport); err != nil {
		t.Fatalf("an inside hit with a link was refused: %v", err)
	}
	liar := Hit{X: 500, Y: 45, InViewport: true}
	if err := liar.Validate(viewport); err == nil {
		t.Fatal("a hit that claims to be inside while outside was accepted")
	}
}

func TestParseColorAcceptsOnlyHexTriplets(t *testing.T) {
	for name, testCase := range map[string]struct {
		value   string
		r, g, b uint8
		ok      bool
	}{
		"short":        {"#f0a", 0xff, 0x00, 0xaa, true},
		"full":         {"#14202b", 0x14, 0x20, 0x2b, true},
		"alpha":        {"#14202bff", 0x14, 0x20, 0x2b, true},
		"uppercase":    {"#AABBCC", 0xaa, 0xbb, 0xcc, true},
		"empty":        {"", 0, 0, 0, false},
		"no hash":      {"14202b", 0, 0, 0, false},
		"named":        {"red", 0, 0, 0, false},
		"escape":       {"#14202b\x1b", 0, 0, 0, false},
		"rgb function": {"rgb(1,2,3)", 0, 0, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			r, g, b, ok := ParseColor(testCase.value)
			if ok != testCase.ok || r != testCase.r || g != testCase.g || b != testCase.b {
				t.Fatalf("ParseColor(%q) = %d,%d,%d,%v", testCase.value, r, g, b, ok)
			}
		})
	}
}

func TestHasControlCoversTheRangesThatDriveATerminal(t *testing.T) {
	for _, text := range []string{"a\x1b[31m", "a\x00b", "a\x7fb", "a\u009bb", "a\nb", "a\rb"} {
		if !HasControl(text) {
			t.Fatalf("control characters accepted in %q", text)
		}
	}
	for _, text := range []string{"Hola mundo", "contraseña", "日本語", ""} {
		if HasControl(text) {
			t.Fatalf("plain text refused: %q", text)
		}
	}
}

func TestOpenableURLRefusesAnythingButWebAndMailLinks(t *testing.T) {
	for raw, want := range map[string]string{
		"https://example.invalid/a":      "https://example.invalid/a",
		"http://example.invalid":         "http://example.invalid",
		"mailto:someone@example.invalid": "mailto:someone@example.invalid",
	} {
		got, err := OpenableURL(raw)
		if err != nil || got != want {
			t.Fatalf("OpenableURL(%q) = %q, %v", raw, got, err)
		}
	}
	for name, raw := range map[string]string{
		"javascript": "javascript:alert(1)",
		"file":       "file:///etc/passwd",
		"data":       "data:text/html,<script>alert(1)</script>",
		"no host":    "https://",
		"control":    "https://example.invalid/\x1b]8;;x",
		"empty":      "",
		"relative":   "../secreto",
		"long":       "https://example.invalid/" + strings.Repeat("a", maxURLLen),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := OpenableURL(raw); err == nil {
				t.Fatalf("unopenable URL accepted: %q", raw)
			}
		})
	}
}
