package tui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
	"golang.org/x/net/html"
)

const maxMailText = 128 << 10

type mailFormat struct {
	fg, bg                          string
	bold, italic, underline, strike bool
}
type mailSpan struct {
	text  string
	style mailFormat
}
type styledMail struct{ blocks [][]mailSpan }
type mailBuilder struct {
	styledMail
	row       []mailSpan
	size      int
	truncated bool
}

// parseStyledMail traduce un subconjunto de HTML a datos de presentación; no ejecuta HTML ni solicita recursos.
func parseStyledMail(raw string) styledMail {
	if strings.TrimSpace(raw) == "" {
		return styledMail{}
	}
	root, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return styledMail{}
	}
	rules := collectMailRules(root)
	b := mailBuilder{}
	b.walk(root, mailFormat{}, rules, 0)
	b.flush()
	if b.truncated {
		b.blocks = append(b.blocks, []mailSpan{{text: "[Message preview shortened]"}})
	}
	return b.styledMail
}

func (b *mailBuilder) flush() {
	if len(b.row) > 0 {
		b.blocks = append(b.blocks, b.row)
		b.row = nil
	}
}

func (b *mailBuilder) add(text string, style mailFormat) {
	if text == "" || b.truncated {
		return
	}
	text = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, text)
	if b.size+len(text) > maxMailText {
		b.truncated = true
		return
	}
	b.size += len(text)
	b.row = append(b.row, mailSpan{text, style})
}

func (b *mailBuilder) walk(node *html.Node, inherited mailFormat, rules []mailRule, depth int) {
	if depth > 96 || b.truncated {
		return
	}
	if node.Type == html.TextNode {
		b.add(node.Data, inherited)
		return
	}
	if node.Namespace != "" {
		return
	}
	if node.Type != html.DocumentNode && node.Type != html.ElementNode {
		return
	}
	switch node.Data {
	case "head", "style", "script", "template", "noscript", "title", "iframe", "frame", "object", "embed", "svg", "form", "input", "button", "textarea", "select", "video", "audio", "source", "img", "meta", "base", "link":
		return
	}
	style := mailNodeStyle(node, inherited, rules)
	tag := node.Data
	switch tag {
	case "br":
		b.flush()
		return
	case "hr":
		b.flush()
		b.add("─────", style)
		b.flush()
		return
	case "ul", "ol":
		b.flush()
		count := 0
		for ch := node.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type != html.ElementNode || ch.Data != "li" {
				continue
			}
			count++
			marker := "• "
			if tag == "ol" {
				marker = strconv.Itoa(count) + ". "
			}
			b.add(marker, style)
			itemStyle := mailNodeStyle(ch, style, rules)
			for item := ch.FirstChild; item != nil; item = item.NextSibling {
				b.walk(item, itemStyle, rules, depth+1)
			}
			b.flush()
		}
		return
	case "table":
		b.walkTable(node, style, rules, depth)
		return
	case "tr":
		b.flush()
		count := 0
		for ch := node.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type != html.ElementNode || (ch.Data != "td" && ch.Data != "th") {
				continue
			}
			if count > 0 {
				b.add(" | ", style)
			}
			count++
			cellStyle := mailNodeStyle(ch, style, rules)
			for cell := ch.FirstChild; cell != nil; cell = cell.NextSibling {
				b.walk(cell, cellStyle, rules, depth+1)
			}
		}
		b.flush()
		return
	}
	block := isMailBlock(tag)
	if block {
		b.flush()
	}
	for ch := node.FirstChild; ch != nil; ch = ch.NextSibling {
		b.walk(ch, style, rules, depth+1)
	}
	if block {
		b.flush()
	}
}

func isMailBlock(tag string) bool {
	switch tag {
	case "h1", "h2", "h3", "h4", "h5", "h6", "div", "p", "blockquote", "table", "caption", "article", "section", "address", "header", "footer", "main", "pre", "li", "dl", "dt", "dd":
		return true
	}
	return false
}

func (doc styledMail) text() string {
	var lines []string
	for _, block := range doc.blocks {
		var line strings.Builder
		for _, span := range block {
			line.WriteString(span.text)
		}
		if normalized := strings.Join(strings.Fields(line.String()), " "); normalized != "" {
			lines = append(lines, normalized)
		}
	}
	return strings.Join(lines, "\n")
}

func (doc styledMail) lines(width int) []string {
	if width < 2 {
		return nil
	}
	var rows []string
	for _, block := range doc.blocks {
		var line, word []mailSpan
		lineWidth, wordWidth := 0, 0
		var pendingSpace *mailFormat
		appendSpan := func(spans *[]mailSpan, text string, style mailFormat) {
			if n := len(*spans); n > 0 && len((*spans)[n-1].text) < 256 && (*spans)[n-1].style == style {
				(*spans)[n-1].text += text
			} else {
				*spans = append(*spans, mailSpan{text, style})
			}
		}
		finishLine := func() {
			if lineWidth == 0 {
				return
			}
			var contents strings.Builder
			for _, span := range line {
				contents.WriteString(span.style.render(span.text))
			}
			rows = append(rows, contents.String())
			line = nil
			lineWidth = 0
		}
		finishWord := func() {
			if wordWidth == 0 {
				return
			}
			space := 0
			if lineWidth > 0 && pendingSpace != nil {
				space = 1
			}
			if lineWidth+space+wordWidth > width && lineWidth > 0 {
				finishLine()
				space = 0
			}
			if space > 0 {
				appendSpan(&line, " ", *pendingSpace)
				lineWidth++
			}
			if wordWidth <= width {
				for _, span := range word {
					appendSpan(&line, span.text, span.style)
				}
				lineWidth += wordWidth
			} else {
				for _, span := range word {
					g := uniseg.NewGraphemes(span.text)
					for g.Next() {
						cluster := g.Str()
						cells := ansi.StringWidth(cluster)
						if cells > width {
							continue
						}
						if lineWidth+cells > width {
							finishLine()
						}
						appendSpan(&line, cluster, span.style)
						lineWidth += cells
					}
				}
			}
			word = nil
			wordWidth = 0
			pendingSpace = nil
		}
		for _, span := range block {
			rest := span.text
			for len(rest) > 0 {
				idx := strings.IndexByte(rest, ' ')
				if idx < 0 {
					appendSpan(&word, rest, span.style)
					wordWidth += ansi.StringWidth(rest)
					break
				}
				if idx > 0 {
					part := rest[:idx]
					appendSpan(&word, part, span.style)
					wordWidth += ansi.StringWidth(part)
				}
				finishWord()
				s := span.style
				pendingSpace = &s
				rest = strings.TrimLeft(rest[idx:], " ")
			}
		}
		finishWord()
		finishLine()
	}
	return rows
}

func (f mailFormat) render(text string) string {
	style := inboxCanvas.Bold(f.bold).Italic(f.italic).Underline(f.underline).Strikethrough(f.strike)
	if f.fg != "" {
		style = style.Foreground(lipgloss.Color(f.fg))
	}
	if f.bg != "" {
		style = style.Background(lipgloss.Color(f.bg))
		if f.fg == "" && mailColorIsLight(f.bg) {
			style = style.Foreground(lipgloss.Color("#18191d"))
		}
	} else if f.fg != "" && !mailColorIsLight(f.fg) {
		style = style.Background(lipgloss.Color("#eef3f9"))
	}
	return style.Render(text)
}

func mailColorIsLight(color string) bool {
	n, _ := strconv.ParseUint(strings.TrimPrefix(color, "#"), 16, 32)
	return (n>>16&255)*299+(n>>8&255)*587+(n&255)*114 >= 112000
}

// mailRule representa selectores simples; los demás selectores no se interpretan.
type mailRule struct {
	selector, declaration string
	specific              int
}

func collectMailRules(root *html.Node) []mailRule {
	var rules []mailRule
	var visit func(*html.Node, int)
	visit = func(n *html.Node, depth int) {
		if len(rules) >= 128 || depth > 96 || n.Namespace != "" {
			return
		}
		switch n.Data {
		case "script", "template", "noscript", "iframe", "object", "svg":
			return
		}
		if n.Type == html.ElementNode && n.Data == "style" {
			if child := n.FirstChild; child != nil && child.Type == html.TextNode {
				css := child.Data
				for len(css) > 0 && len(rules) < 128 {
					start := strings.IndexByte(css, '{')
					if start < 0 {
						break
					}
					name := strings.TrimSpace(css[:start])
					if _, after, ok := strings.Cut(name, "*/"); ok {
						name = strings.TrimSpace(after)
					}
					if i := strings.LastIndexByte(name, ';'); i >= 0 {
						name = strings.TrimSpace(name[i+1:])
					}
					css = css[start+1:]
					level, end := 1, 0
					for ; end < len(css) && level > 0; end++ {
						if css[end] == '{' {
							level++
						}
						if css[end] == '}' {
							level--
						}
					}
					if level != 0 {
						break
					}
					body := css[:end-1]
					css = css[end:]
					if len(body) > 512 || len(name) > 512 || strings.ContainsAny(body, "{}") || strings.HasPrefix(name, "@") {
						continue
					}
					for _, part := range strings.Split(name, ",") {
						if len(rules) >= 128 {
							break
						}
						s := strings.TrimSpace(part)
						if s == "" {
							continue
						}
						specific := 1
						key := s
						if s[0] == '.' || s[0] == '#' {
							key = s[1:]
							specific = 2
							if s[0] == '#' {
								specific = 3
							}
						}
						if key == "" || strings.IndexFunc(key, func(r rune) bool {
							return !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
						}) >= 0 {
							continue
						}
						rules = append(rules, mailRule{s, body, specific})
					}
				}
			}
			return
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			visit(ch, depth+1)
		}
	}
	visit(root, 0)
	return rules
}

func mailNodeStyle(n *html.Node, style mailFormat, rules []mailRule) mailFormat {
	switch n.Data {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		style.bold = true
		style.fg = "#8dcbff"
	case "b", "strong", "th":
		style.bold = true
	case "i", "em", "cite":
		style.italic = true
	case "u", "ins":
		style.underline = true
	case "s", "del", "strike":
		style.strike = true
	case "a":
		style.fg = "#8dcbff"
		style.underline = true
	}
	id, class, inline := "", "", ""
	for _, attr := range n.Attr {
		if attr.Namespace != "" {
			continue
		}
		switch attr.Key {
		case "id":
			id = attr.Val
		case "class":
			class = attr.Val
		case "style":
			inline = attr.Val
		case "color":
			if n.Data == "font" {
				if c := mailColor(attr.Val); c != "" {
					style.fg = c
				}
			}
		case "bgcolor":
			if c := mailColor(attr.Val); c != "" {
				style.bg = c
			}
		}
	}
	classes := strings.Fields(class)
	for specificity := 1; specificity <= 3; specificity++ {
		for _, r := range rules {
			if r.specific != specificity {
				continue
			}
			match := false
			switch specificity {
			case 1:
				match = strings.EqualFold(n.Data, r.selector)
			case 2:
				for _, c := range classes {
					if c == r.selector[1:] {
						match = true
						break
					}
				}
			case 3:
				match = id == r.selector[1:]
			}
			if match {
				style = mailDeclarations(style, r.declaration)
			}
		}
	}
	return mailDeclarations(style, inline)
}

func mailDeclarations(s mailFormat, declarations string) mailFormat {
	for _, decl := range strings.Split(declarations, ";") {
		name, value, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		value = strings.TrimSpace(strings.ToLower(strings.TrimSpace(value)))
		value = strings.TrimSpace(strings.TrimSuffix(value, "!important"))
		switch name {
		case "color":
			if c := mailColor(value); c != "" {
				s.fg = c
			}
		case "background", "background-color":
			if c := mailColor(value); c != "" {
				s.bg = c
			}
		case "font-weight":
			if value == "bold" || value == "bolder" {
				s.bold = true
			} else if value == "normal" {
				s.bold = false
			} else if weight, err := strconv.Atoi(value); err == nil && weight >= 100 && weight <= 900 {
				s.bold = weight >= 600
			}
		case "font-style":
			if value == "normal" || value == "italic" || value == "oblique" {
				s.italic = value != "normal"
			}
		case "text-decoration", "text-decoration-line":
			s.underline, s.strike = strings.Contains(value, "underline"), strings.Contains(value, "line-through")
		}
	}
	return s
}

func mailColor(value string) string {
	const digits = "0123456789abcdef"
	v := strings.ToLower(strings.TrimSpace(value))
	if (len(v) == 4 || len(v) == 7) && v[0] == '#' {
		for _, r := range v[1:] {
			if !strings.ContainsRune(digits, r) {
				return ""
			}
		}
		if len(v) == 4 {
			return fmt.Sprintf("#%c%c%c%c%c%c", v[1], v[1], v[2], v[2], v[3], v[3])
		}
		return v
	}
	if strings.HasPrefix(v, "rgb(") && strings.HasSuffix(v, ")") {
		channels := v[4 : len(v)-1]
		parts := strings.Split(channels, ",")
		if len(parts) == 1 {
			parts = strings.Fields(channels)
		}
		if len(parts) != 3 {
			return ""
		}
		var rgb [3]int
		for i, p := range parts {
			n, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil || n < 0 || n > 255 {
				return ""
			}
			rgb[i] = n
		}
		return fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2])
	}
	switch v {
	case "black":
		return "#000000"
	case "white":
		return "#ffffff"
	case "red":
		return "#ff0000"
	case "green":
		return "#008000"
	case "blue":
		return "#0000ff"
	case "yellow":
		return "#ffff00"
	case "gray", "grey":
		return "#808080"
	case "orange":
		return "#ffa500"
	case "navy":
		return "#000080"
	case "purple":
		return "#800080"
	case "teal":
		return "#008080"
	}
	return ""
}
