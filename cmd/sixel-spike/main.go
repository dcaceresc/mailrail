package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

const (
	bodyRow = 4
	bodyCol = 18
	bands   = 24
	usage   = "Usage: go run ./cmd/sixel-spike\nKeys: Up/Down scroll, n next message, t text/SIXEL, q quit."
)

type spike struct {
	out             io.Writer
	width, height   int
	message, offset int
	text            bool
	err             error
}

func (m *spike) Init() tea.Cmd { return nil }
func (m *spike) View() string  { return "" }

func (m *spike) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "esc", "ctrl+c":
			return m, tea.Quit
		case "up":
			m.offset--
		case "down":
			m.offset++
		case "n":
			m.message = 1 - m.message
			m.offset = 0
		case "t":
			m.text = !m.text
		default:
			return m, nil
		}
	default:
		return m, nil
	}
	visible := max(1, min(10, m.height-bodyRow-2))
	m.offset = max(0, min(m.offset, bands-visible))
	if m.width > 0 && m.height > 0 {
		_, m.err = io.WriteString(m.out, m.frame(visible))
		if m.err != nil {
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *spike) frame(visible int) string {
	var b strings.Builder
	b.WriteString("\x1b[2J\x1b[H")
	if m.width < 48 || m.height < 12 {
		b.WriteString("Resize to 48x12 or press q.")
		return b.String()
	}
	fmt.Fprintf(&b, "SIXEL probe  |  Message %d\x1b[3;1HINBOX\x1b[3;%dHBODY  |  Offset: %d", m.message+1, bodyCol, m.offset)
	b.WriteString("\x1b[4;1HSample 1\x1b[5;1HSample 2")
	fmt.Fprintf(&b, "\x1b[%d;%dH", bodyRow, bodyCol)
	if m.text {
		b.WriteString("Synthetic text preview")
	} else {
		// Usar un raster conservador para no depender de las métricas de la fuente.
		half := min(110, (m.width-bodyCol)*2)
		fmt.Fprintf(&b, "\x1bPq\"1;1;%d;%d", half*2, visible*6)
		b.WriteString("#0;2;12;46;82#1;2;96;69;16#2;2;25;68;41")
		for i := 0; i < visible; i++ {
			if i > 0 {
				b.WriteByte('-')
			}
			color := (m.offset + i + m.message) % 3
			fmt.Fprintf(&b, "#%d!%d~#%d!%d~", color, half, (color+1)%3, half)
		}
		b.WriteString("\x1b\\")
	}
	fmt.Fprintf(&b, "\x1b[%d;1HUp/Down scroll | n next | t toggle | q quit", m.height)
	return b.String()
}

func interactive() error {
	info, err := os.Stdout.Stat()
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		return fmt.Errorf("SIXEL probe requires an interactive terminal")
	}
	m := &spike{out: os.Stdout}
	if _, err = io.WriteString(m.out, "\x1b[?1049h\x1b[?25l"); err != nil {
		return err
	}
	defer io.WriteString(m.out, "\x1b[?25h\x1b[?1049l")
	// Dibujar por una sola vía para que el renderer de texto no intercale secuencias con SIXEL.
	if _, err = tea.NewProgram(m, tea.WithoutRenderer()).Run(); err != nil {
		return err
	}
	return m.err
}

func main() {
	switch {
	case len(os.Args) == 2 && (os.Args[1] == "--help" || os.Args[1] == "-h"):
		fmt.Println(usage)
	case len(os.Args) != 1:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	default:
		if err := interactive(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}
