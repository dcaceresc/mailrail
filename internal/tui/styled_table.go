package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/net/html"
)

type styledCell struct {
	spans []mailSpan
	width int
}

// walkTable alinea columnas sencillas sin simular la geometría de CSS.
func (b *mailBuilder) walkTable(table *html.Node, style mailFormat, rules []mailRule, depth int) {
	b.flush()
	var rows [][]styledCell
	var widths []int
	total, cellsSeen := 0, 0
	var walkRows func(*html.Node, mailFormat, int)
	walkRows = func(parent *html.Node, base mailFormat, level int) {
		if level > 8 {
			return
		}
		for n := parent.FirstChild; n != nil; n = n.NextSibling {
			if n.Type != html.ElementNode || n.Namespace != "" {
				continue
			}
			nStyle := mailNodeStyle(n, base, rules)
			switch n.Data {
			case "thead", "tbody", "tfoot":
				walkRows(n, nStyle, level+1)
			case "caption":
				b.walk(n, base, rules, depth+1)
			case "tr":
				var cells []styledCell
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					if c.Type != html.ElementNode || (c.Data != "td" && c.Data != "th") {
						continue
					}
					cellsSeen++
					if cellsSeen > 4096 {
						b.truncated = true
						return
					}
					var cell mailBuilder
					cellStyle := mailNodeStyle(c, nStyle, rules)
					for child := c.FirstChild; child != nil; child = child.NextSibling {
						cell.walk(child, cellStyle, rules, depth+level+1)
					}
					cell.flush()
					var spans []mailSpan
					for i, block := range cell.blocks {
						if i > 0 {
							spans = append(spans, mailSpan{" ", cellStyle})
						}
						spans = append(spans, block...)
					}
					var raw strings.Builder
					for _, s := range spans {
						raw.WriteString(s.text)
					}
					w := ansi.StringWidth(strings.Join(strings.Fields(raw.String()), " "))
					idx := len(cells)
					cells = append(cells, styledCell{spans, w})
					if idx >= len(widths) {
						widths = append(widths, 0)
					}
					widths[idx] = max(widths[idx], min(w, 28))
					total += cell.size
					if cell.truncated || total > maxMailText-b.size {
						b.truncated = true
						return
					}
				}
				if len(cells) > 0 {
					rows = append(rows, cells)
				}
			}
			if b.truncated {
				return
			}
		}
	}
	walkRows(table, style, 0)
	if b.truncated {
		return
	}
	for _, row := range rows {
		for i, cell := range row {
			for _, span := range cell.spans {
				b.add(span.text, span.style)
			}
			if i+1 < len(row) {
				padding := max(0, widths[i]-cell.width)
				if padding > 0 {
					b.row = append(b.row, mailSpan{strings.Repeat("\u2007", padding), style})
					b.size += padding
				}
				b.add(" | ", style)
			}
		}
		b.flush()
	}
}
