package renderviewer

import (
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"mailrail/internal/renderclient"
)

// cellStyle es todo lo que dibuja el visor. Al terminal solo llegan atributos
// generados aquí; nada del mensaje se copia a una secuencia.
type cellStyle struct {
	color     string
	bold      bool
	italic    bool
	underline bool
	dim       bool
	reverse   bool
}

// canvas es una rejilla de filas×columnas de clústeres de grafemas. Una tirada
// escribe solo en celdas libres, así que una caja posterior nunca sobrescribe el
// texto que ya dibujó una anterior.
type canvas struct {
	cols, rows int
	text       [][]string
	style      [][]cellStyle
	taken      [][]bool
	// link guarda el destino de hipervínculo ya validado de cada celda. Una
	// celda sin enlace lleva la cadena vacía. No es un atributo de dibujo: la
	// OSC 8 se abre y se cierra alrededor de la tirada, así que un cambio de
	// color o de vídeo inverso dentro del enlace no lo interrumpe.
	link [][]string
	// label marca las celdas que escribieron etiquetas de imagen generadas por
	// el visor. No son texto del mensaje: la selección no las copia.
	label [][]bool
}

func newCanvas(cols, rows int) *canvas {
	c := &canvas{
		cols:  cols,
		rows:  rows,
		text:  make([][]string, rows),
		style: make([][]cellStyle, rows),
		taken: make([][]bool, rows),
		link:  make([][]string, rows),
		label: make([][]bool, rows),
	}
	for row := 0; row < rows; row++ {
		c.text[row] = make([]string, cols)
		c.style[row] = make([]cellStyle, cols)
		c.taken[row] = make([]bool, cols)
		c.link[row] = make([]string, cols)
		c.label[row] = make([]bool, cols)
	}
	return c
}

// put escribe un clúster en una columna y devuelve cuántas celdas ocupó. Un clúster
// ancho marca su segunda celda como continuación, para que el dibujante de línea
// la salte. `href` es el destino del enlace ya validado, o vacío.
func (c *canvas) put(row, col int, cluster string, style cellStyle, href string, label bool) int {
	width := uniseg.StringWidth(cluster)
	if width <= 0 {
		return 0
	}
	for cell := 0; cell < width; cell++ {
		index := col + cell
		if index < 0 || index >= c.cols {
			continue
		}
		if c.taken[row][index] {
			continue
		}
		c.taken[row][index] = true
		c.style[row][index] = style
		c.link[row][index] = href
		c.label[row][index] = label
		if cell == 0 {
			c.text[row][index] = cluster
		}
	}
	return width
}

// textRun dibuja una tirada dentro de su propia caja: el presupuesto impide que
// invada a la vecina, que es lo que mantiene legible el texto proporcional aunque
// un rango de píxeles CSS nunca se corresponda exactamente con una celda.
func (c *canvas) textRun(row, col, budget int, text string, style cellStyle, href string, label bool) {
	if row < 0 || row >= c.rows || budget <= 0 {
		return
	}
	position := col
	written := 0
	lastWritten := -1
	graphemes := uniseg.NewGraphemes(plainText(text))
	for graphemes.Next() {
		cluster := graphemes.Str()
		width := uniseg.StringWidth(cluster)
		if width <= 0 {
			continue
		}
		if written+width > budget {
			// La caja de la tirada es más estrecha que su texto, algo que ocurre
			// con fuente proporcional. Marcar el corte evita que lo dibujado
			// aparente ser la tirada completa. La marca se queda dentro del
			// enlace: misma celda, misma anchura.
			if lastWritten >= 0 {
				c.overwrite(row, lastWritten, "…", style, href, label)
			}
			return
		}
		if position >= 0 && position < c.cols {
			lastWritten = position
		}
		position += c.put(row, position, cluster, style, href, label)
		written += width
		if position >= c.cols {
			return
		}
	}
}

// overwrite sustituye una celda que esta tirada ya escribió; sirve para la marca
// de corte.
func (c *canvas) overwrite(row, col int, cluster string, style cellStyle, href string, label bool) {
	if row < 0 || row >= c.rows || col < 0 || col >= c.cols {
		return
	}
	c.text[row][col] = cluster
	c.style[row][col] = style
	c.link[row][col] = href
	c.taken[row][col] = true
	c.label[row][col] = label
}

// markSelection invierte las celdas cuyo centro cae dentro de la caja de
// selección, tomadas o no: el usuario ve el alcance del rectángulo aunque no
// haya texto debajo.
func (c *canvas) markSelection(box renderclient.Box) {
	for row := 0; row < c.rows; row++ {
		cy := (float64(row) + 0.5) * cellHeightPX
		if cy < box.Y || cy > box.Y+box.Height {
			continue
		}
		for col := 0; col < c.cols; col++ {
			cx := (float64(col) + 0.5) * cellWidthPX
			if cx < box.X || cx > box.X+box.Width {
				continue
			}
			c.style[row][col].reverse = true
		}
	}
}

// selectedText reúne el texto de las celdas tomadas dentro de la caja, fila a
// fila. Las celdas de etiqueta de imagen no son texto del mensaje: no se
// copian. Las filas sin texto no dejan líneas vacías.
func (c *canvas) selectedText(box renderclient.Box) string {
	var rows []string
	for row := 0; row < c.rows; row++ {
		var lineText strings.Builder
		for col := 0; col < c.cols; col++ {
			if c.label[row][col] || !c.taken[row][col] || c.text[row][col] == "" {
				continue
			}
			cx := (float64(col) + 0.5) * cellWidthPX
			cy := (float64(row) + 0.5) * cellHeightPX
			if cx < box.X || cx > box.X+box.Width || cy < box.Y || cy > box.Y+box.Height {
				continue
			}
			lineText.WriteString(c.text[row][col])
		}
		if lineText.Len() > 0 {
			rows = append(rows, lineText.String())
		}
	}
	return strings.Join(rows, "\n")
}

// line dibuja una fila. Los huecos finales no aportan nada y los cambios de estilo
// se emiten solo donde ocurren.
//
// El hipervínculo envuelve la tirada: se abre antes del color y de los atributos
// de la primera celda del enlace y se cierra al terminarla, siempre antes del
// reinicio de atributos (`ESC[0m`) que sigue, así que ningún reinicio del medio
// lo cancela. Las dos secuencias de OSC 8 son de ancho cero, de modo que el
// recorte, la selección y el cursor siguen contando las mismas celdas.
func (c *canvas) line(row int) string {
	last := c.cols
	for last > 0 && !(c.taken[row][last-1] && c.text[row][last-1] != "") && !c.style[row][last-1].reverse {
		last--
	}
	var out strings.Builder
	var current cellStyle
	open := false
	href := ""
	for col := 0; col < last; col++ {
		style := cellStyle{}
		text := " "
		cellHref := ""
		if c.taken[row][col] {
			style = c.style[row][col]
			text = c.text[row][col]
			cellHref = c.link[row][col]
			if text == "" {
				// Continuación de un clúster ancho dibujado en la celda previa.
				continue
			}
		} else if c.style[row][col].reverse {
			// Celda vacía dentro de la selección: se dibuja invertida para que
			// el alcance del rectángulo sea visible.
			style = c.style[row][col]
		}
		if cellHref != href {
			if href != "" {
				out.WriteString(hyperlinkClose)
				href = ""
			}
			if sequence, ok := hyperlinkOpen(cellHref); ok {
				out.WriteString(sequence)
				href = cellHref
			}
		}
		if style != current || (!open && style != (cellStyle{})) {
			if open {
				out.WriteString("\x1b[0m")
				open = false
			}
			if sequence := style.sequence(); sequence != "" {
				out.WriteString(sequence)
				open = true
			}
			current = style
		}
		out.WriteString(text)
	}
	if href != "" {
		out.WriteString(hyperlinkClose)
	}
	if open {
		out.WriteString("\x1b[0m")
	}
	return out.String()
}

// hyperlinkClose cierra una OSC 8: el parámetro de URI vacío termina el enlace.
const hyperlinkClose = "\x1b]8;;\x1b\\"

// hyperlinkOpen construye la apertura de una OSC 8, `ESC ] 8 ; ; <url> ST`, para
// un enlace del mensaje. El href no se copia a la secuencia sin validarlo: la
// misma regla que decide si se puede abrir, más el rechazo de los bytes que
// cerrarían la secuencia antes de tiempo. Sin destino válido no se abre nada y el
// texto conserva su color y su subrayado.
func hyperlinkOpen(href string) (string, bool) {
	target, ok := hyperlinkTarget(href)
	if !ok {
		return "", false
	}
	return "\x1b]8;;" + target + "\x1b\\", true
}

// hyperlinkTarget valida el destino de un enlace antes de escribirlo en una
// secuencia. OpenableURL ya limita los esquemas a http, https y mailto y rechaza
// los caracteres de control; aquí se añaden los espacios —incluidos los anchos—
// y la barra invertida, que junto con ESC y BEL cerrarían o romperían la OSC 8.
// El href se revisa antes de normalizarlo: url.Parse convierte un espacio o una
// barra invertida en %20 y %5C, y el destino que se emite es el normalizado, así
// que las dos formas tienen que pasar el filtro.
func hyperlinkTarget(href string) (string, bool) {
	if !hypertextSafe(href) {
		return "", false
	}
	target, err := renderclient.OpenableURL(href)
	if err != nil || !hypertextSafe(target) {
		return "", false
	}
	return target, true
}

// hypertextSafe rechaza lo que cerraría la OSC 8 antes de tiempo o la rompería:
// C0 (ESC y BEL incluidos), DEL, C1, la barra invertida y cualquier espacio.
func hypertextSafe(value string) bool {
	for _, r := range value {
		if r <= 0x20 || r == 0x7f || r == '\\' || (r >= 0x80 && r <= 0x9f) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

// sequence es el prefijo ANSI TrueColor y de atributos de un estilo. El color se
// valida otra vez aquí: un valor ilegible se dibuja con el color por defecto en
// vez de interpolarse en una secuencia de escape.
func (s cellStyle) sequence() string {
	var out strings.Builder
	if color := readableColor(s.color); color != "" {
		if r, g, b, ok := renderclient.ParseColor(color); ok {
			fmt.Fprintf(&out, "\x1b[38;2;%d;%d;%dm", r, g, b)
		}
	}
	// El color y el peso son atributos independientes: el terminal los acumula
	// hasta el próximo reinicio, así que una cabecera conserva su color y gana
	// negrita.
	if s.bold {
		out.WriteString("\x1b[1m")
	}
	if s.italic {
		out.WriteString("\x1b[3m")
	}
	if s.underline {
		out.WriteString("\x1b[4m")
	}
	if s.dim {
		out.WriteString("\x1b[2m")
	}
	if s.reverse {
		out.WriteString("\x1b[7m")
	}
	return out.String()
}

// readableColor descarta un color que el terminal no podría mostrar: una tirada
// casi blanca es la etiqueta de un botón cuyo fondo el motor no informa, y
// dibujarla blanca en un terminal claro borraría el texto. Caer al color por
// defecto la mantiene legible y queda registrado como desviación conocida.
func readableColor(color string) string {
	r, g, b, ok := renderclient.ParseColor(color)
	if !ok {
		return ""
	}
	luminance := (299*int(r) + 587*int(g) + 114*int(b)) / 1000
	// Un correo está pensado para fondo blanco: su texto normal es casi negro y
	// en un terminal oscuro desaparecería. Los dos extremos caen al color por
	// defecto del terminal, que es el que el lector ya eligió como legible.
	if luminance >= 204 || luminance <= 60 {
		return ""
	}
	return color
}

// layoutCanvas dibuja la maquetación en un lienzo y lo devuelve, para que la
// selección pueda leer el texto celda a celda y para que drawLayout solo
// convierta ese lienzo en líneas. `selection` es la caja de selección en
// coordenadas del viewport, ya recortada al panel, o nil.
func layoutCanvas(layout renderclient.Layout, cols, rows int, focusHref string, drawnImage func(index int) bool, selection *renderclient.Box) *canvas {
	canvas := newCanvas(cols, rows)
	for _, run := range layout.TextRuns {
		row := int(math.Floor((run.Y + run.Height/2) / cellHeightPX))
		if row < 0 || row >= rows {
			continue
		}
		style := cellStyle{color: run.Color, bold: run.Bold(), italic: run.IsItalic(), underline: run.Href != ""}
		if run.Href != "" && focusHref != "" && run.Href == focusHref {
			style.reverse = true
		}
		// Un href que no pasa la validación se dibuja como texto subrayado, sin
		// OSC 8: el mensaje no puede inyectar una secuencia por el destino del
		// enlace. El foco y el rechazo al abrirlo no cambian.
		href, _ := hyperlinkTarget(run.Href)
		canvas.textRun(row, int(math.Round(run.X/cellWidthPX)), int(math.Round(run.Width/cellWidthPX)), run.Text, style, href, false)
	}
	for index, image := range layout.ReportableImages() {
		if drawnImage != nil && drawnImage(index) {
			continue
		}
		row := int(math.Floor((image.Y + image.Height/2) / cellHeightPX))
		if row < 0 || row >= rows {
			continue
		}
		// The label stays inside the box it describes. A placeholder that wrote
		// past its own box would collide with the paragraph beside the image.
		budget := labelBudget(image.Width)
		if label := imageLabel(image, budget); label != "" {
			canvas.textRun(row, int(math.Round(image.X/cellWidthPX)), budget, label, cellStyle{dim: true}, "", true)
		}
	}
	if selection != nil {
		canvas.markSelection(*selection)
	}
	return canvas
}

// drawLayout convierte la geometría del motor en filas de terminal.
//
// La colocación vertical usa el centro de la caja: un bloque de línea de 22,5 px
// cae en una fila en vez de pintarse en todas las que toca. La horizontal usa el
// origen de la caja, y el ancho de la tirada acota hasta dónde puede escribir.
// `drawnImage` dice qué cajas de imagen ya tienen sus píxeles dibujados: esas no
// escriben su etiqueta. `selection` marca con vídeo inverso las celdas de la
// selección, en coordenadas del viewport y recortada al panel.
func drawLayout(layout renderclient.Layout, cols, rows int, focusHref string, drawnImage func(index int) bool, selection *renderclient.Box) []string {
	canvas := layoutCanvas(layout, cols, rows, focusHref, drawnImage, selection)
	lines := make([]string, rows)
	for row := range lines {
		lines[row] = canvas.line(row)
	}
	return lines
}

// imageLabel informa una caja de imagen. Esta rebanada no dibuja gráficos: dice
// dónde estaría la imagen y qué tamaño tiene, y añade el origen o el motivo de
// bloqueo solo cuando la caja es bastante ancha para contenerlo.
func imageLabel(image renderclient.Image, budget int) string {
	size := fmt.Sprintf("▣ %.0fx%.0f", image.Width, image.Height)
	detail := shortSource(image.Src)
	if image.BlockedReason != "" {
		detail = "blocked: " + image.BlockedReason
	}
	for _, candidate := range []string{size + " " + detail, size, "▣"} {
		if ansi.StringWidth(candidate) <= budget {
			return candidate
		}
	}
	return ""
}

// labelBudget son las celdas que una caja de imagen puede usar para su etiqueta.
// Una caja de menos de una celda conserva su marca, por eso el mínimo es uno.
func labelBudget(width float64) int {
	budget := int(math.Round(width / cellWidthPX))
	if budget < 1 {
		return 1
	}
	return budget
}

func shortSource(source string) string {
	source = strings.TrimPrefix(source, "https://")
	source = strings.TrimPrefix(source, "http://")
	if len(source) > 40 {
		return source[:39] + "…"
	}
	return source
}

// plainText sustituye las runas que nunca deben llegar al terminal: C0, DEL y C1.
// El texto del motor ya lo valida el cliente; esta es la segunda línea de defensa
// para etiquetas, rutas y diagnósticos construidos en este programa.
func plainText(text string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return ' '
		}
		return r
	}, text)
}

// truncate recorta una línea al ancho del terminal en celdas de visualización.
func truncate(text string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(text, width, "…")
}
