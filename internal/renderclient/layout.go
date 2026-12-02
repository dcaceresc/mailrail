package renderclient

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
)

const (
	// maxPageDimension acota un documento o una coordenada de caja. Un correo más
	// alto es un defecto, y aceptarlo dejaría que una respuesta hostil provocara
	// reservas enormes o desplazamientos de scroll imposibles.
	maxPageDimension = 1_000_000.0
	// maxURLLen acota un href antes de mostrarlo o abrirlo.
	maxURLLen = 2048
	// minFontWeight y maxFontWeight son el rango que CSS Fonts 4 admite para
	// `font-weight`. Un valor fuera de él no es una medida: se rechaza en vez de
	// recortarlo en silencio.
	minFontWeight = 1.0
	maxFontWeight = 1000.0
	// boldFontWeight es el umbral desde el que CSS considera negrita una fuente.
	boldFontWeight = 600.0
)

// Viewport es el viewport del renderizador en píxeles CSS. El motor rechaza el
// cero y este cliente también: una maquetación sin área visible no se puede
// dibujar con honestidad.
type Viewport struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Valid indica si el viewport puede contener algo.
func (v Viewport) Valid() bool { return v.Width > 0 && v.Height > 0 }

// Box es un rectángulo en píxeles CSS de viewport. Las coordenadas ya incluyen el
// scroll que aplicó Blitz, así que una caja desplazada por encima del borde tiene
// Y negativa.
type Box struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Drawable indica si la caja reserva área. Una caja de tamaño cero existe en la
// salida real: Blitz la informa para una imagen remota bloqueada sin altura
// declarada. Nunca se dibuja ni recibe el foco.
func (b Box) Drawable() bool {
	return b.Width > 0 && b.Height > 0
}

func (b Box) finite() bool {
	return !math.IsNaN(b.X) && !math.IsNaN(b.Y) && !math.IsNaN(b.Width) && !math.IsNaN(b.Height) &&
		!math.IsInf(b.X, 0) && !math.IsInf(b.Y, 0) && !math.IsInf(b.Width, 0) && !math.IsInf(b.Height, 0)
}

func (b Box) intersects(v Viewport) bool {
	// El motor marca una caja como visible cuando toca los bordes del viewport, lo
	// que incluye una caja de tamaño cero en el origen. Igualar esa regla mantiene
	// la comprobación honesta en vez de rechazar la salida real de una imagen
	// bloqueada.
	return b.X+b.Width >= 0 && b.Y+b.Height >= 0 && b.X <= float64(v.Width) && b.Y <= float64(v.Height)
}

// ReportedNumber es un valor numérico de estilo junto a la bandera que dice si el
// motor lo informó. `Available` en false significa "no hay valor", no "vale
// cero": ninguna regla de dibujo puede convertir esa ausencia en un 400 supuesto.
//
// Viaja como {"available": bool, "value": número}; `Value` es nil cuando el motor
// no lo informó.
type ReportedNumber struct {
	Available bool     `json:"available"`
	Value     *float64 `json:"value"`
}

// ReportedFlag es el equivalente booleano de ReportedNumber; hoy solo lo usa
// `italic`, que un terminal puede dibujar con un único atributo.
type ReportedFlag struct {
	Available bool  `json:"available"`
	Value     *bool `json:"value"`
}

// TextRun es una tirada de texto ya compuesta con la caja donde se dibuja.
type TextRun struct {
	Text string `json:"text"`
	Box
	FontSize   float64        `json:"font_size"`
	FontWeight ReportedNumber `json:"font_weight"`
	Italic     ReportedFlag   `json:"italic"`
	Color      string         `json:"color"`
	Href       string         `json:"href"`
	InViewport bool           `json:"in_viewport"`
}

// Bold indica si la tirada se dibuja en negrita. Exige que el motor haya
// informado el peso y que llegue al umbral de CSS: una respuesta sin peso no se
// vuelve negrita por defecto.
func (r TextRun) Bold() bool {
	return r.FontWeight.Available && r.FontWeight.Value != nil && *r.FontWeight.Value >= boldFontWeight
}

// IsItalic indica si la tirada se dibuja en cursiva, solo cuando el motor lo
// informó.
func (r TextRun) IsItalic() bool {
	return r.Italic.Available && r.Italic.Value != nil && *r.Italic.Value
}

// Link es una zona clicable. El motor deriva los rectángulos; no los lee de una
// caja inline.
type Link struct {
	Href string `json:"href"`
	Box
	Source     string `json:"source"`
	InViewport bool   `json:"in_viewport"`
}

// Image es un <img> y el espacio que reserva.
type Image struct {
	Src string `json:"src"`
	Box
	Available bool `json:"available"`
	// Bytes es el tamaño del recurso local que el motor conoce, no el del
	// payload del frame binario. El segundo está en Data.Bytes.
	Bytes         *int64 `json:"bytes"`
	MediaType     string `json:"media_type"`
	BlockedReason string `json:"blocked_reason"`
	InViewport    bool   `json:"in_viewport"`
	// Data describe el frame binario que lleva los bytes codificados. Es nil
	// cuando la respuesta no los pidió o cuando el motor no puede darlos: la
	// ausencia de bytes sigue siendo una respuesta válida.
	Data *ImageData `json:"data"`
	// DataReason dice por qué no hay bytes cuando la selección los pedía:
	// "not-requested", "no-pixels", "outside-viewport", "no-payload",
	// "no-media-type", "unsupported-media-type" u "over-budget".
	DataReason string `json:"data_reason"`
	// Payload son los bytes ya validados: firma, cabecera, tipo, tamaño y
	// digest. No viaja en JSON; lo rellena GetImagesWithBytes.
	Payload []byte `json:"-"`
}

// ImageData describe el payload binario de una imagen. `Frame` es la posición
// del frame dentro de la respuesta, que es como el cliente empareja bytes con la
// caja que los declaró sin confiar en el orden de llegada.
type ImageData struct {
	Encoding  string `json:"encoding"`
	Frame     int    `json:"frame"`
	MediaType string `json:"media_type"`
	Bytes     int    `json:"bytes"`
	SHA256    string `json:"sha256"`
	// Width y Height son las dimensiones de la cabecera cuando el renderizador
	// pudo leerlas; cero las deja sin declarar y el cliente usa la cabecera.
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Scroll es el estado de scroll de una pasada de maquetación: lo que pidió el
// llamador y lo que aplicó el motor tras recortarlo.
type Scroll struct {
	Requested float64 `json:"requested"`
	Applied   float64 `json:"applied"`
}

// PageSize es el tamaño del documento maquetado en píxeles CSS.
type PageSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// ImageCounts resume las imágenes de una maquetación.
type ImageCounts struct {
	Total     int `json:"total"`
	Available int `json:"available"`
	Blocked   int `json:"blocked"`
	Markers   int `json:"markers"`
}

// Summary es la respuesta del motor a toda operación que maqueta.
type Summary struct {
	Viewport Viewport    `json:"viewport"`
	Scroll   Scroll      `json:"scroll"`
	Page     PageSize    `json:"document"`
	Images   ImageCounts `json:"images"`
}

// Layout es el outline que el motor informa para un documento y viewport.
type Layout struct {
	DocumentID uint64    `json:"-"`
	Engine     string    `json:"engine"`
	Fixture    string    `json:"fixture"`
	Kind       string    `json:"fixture_kind"`
	Viewport   Viewport  `json:"viewport"`
	Scroll     Scroll    `json:"scroll"`
	Page       PageSize  `json:"document"`
	TextRuns   []TextRun `json:"text_runs"`
	Links      []Link    `json:"links"`
	Images     []Image   `json:"images"`
}

// Document es un documento cargado, tal como lo informa load_document.
type Document struct {
	ID              uint64  `json:"document_id"`
	Fixture         string  `json:"fixture"`
	Kind            string  `json:"fixture_kind"`
	PlainText       bool    `json:"plain_text"`
	Summary         Summary `json:"summary"`
	DocumentsLoaded int     `json:"documents_loaded"`
}

// Hit es lo que toca un punto del viewport. Las cajas del motor solo tienen
// sentido dentro del viewport, así que el cliente las vacía si el punto queda
// fuera.
type Hit struct {
	X          float64  `json:"x"`
	Y          float64  `json:"y"`
	InViewport bool     `json:"in_viewport"`
	Link       *Link    `json:"link"`
	Image      *Image   `json:"image"`
	TextRun    *TextRun `json:"text_run"`
}

// Validate rechaza un summary que no puede describir una maquetación visible.
func (s Summary) Validate(requested Viewport) error {
	if !s.Viewport.Valid() {
		return fmt.Errorf("renderclient: engine reported an empty viewport %dx%d", s.Viewport.Width, s.Viewport.Height)
	}
	if s.Viewport != requested {
		return fmt.Errorf("renderclient: engine laid out %dx%d, asked for %dx%d", s.Viewport.Width, s.Viewport.Height, requested.Width, requested.Height)
	}
	if s.Page.Width <= 0 || s.Page.Height <= 0 {
		return fmt.Errorf("renderclient: engine reported an empty document %dx%d", s.Page.Width, s.Page.Height)
	}
	if float64(s.Page.Width) > maxPageDimension || float64(s.Page.Height) > maxPageDimension {
		return fmt.Errorf("renderclient: document %dx%d is beyond the %g px limit", s.Page.Width, s.Page.Height, maxPageDimension)
	}
	if !finiteNumber(s.Scroll.Applied) || s.Scroll.Applied < 0 || s.Scroll.Applied > float64(s.Page.Height) {
		return fmt.Errorf("renderclient: applied scroll %v is outside the document", s.Scroll.Applied)
	}
	if !finiteNumber(s.Scroll.Requested) {
		return fmt.Errorf("renderclient: requested scroll is not a number")
	}
	if s.Images.Total < 0 || s.Images.Available < 0 || s.Images.Blocked < 0 || s.Images.Markers < 0 {
		return fmt.Errorf("renderclient: image counts cannot be negative: %+v", s.Images)
	}
	if s.Images.Available > s.Images.Total {
		return fmt.Errorf("renderclient: %d available images of %d", s.Images.Available, s.Images.Total)
	}
	return nil
}

// Validate rechaza una maquetación cuya geometría no se puede dibujar con
// honestidad: otro viewport del pedido, tamaños no finitos o negativos, texto con
// caracteres de control, un color que no es un triplete hexadecimal, o una caja
// que dice ser visible mientras queda fuera del viewport.
func (l Layout) Validate(requested Viewport) error {
	if !l.Viewport.Valid() {
		return fmt.Errorf("renderclient: layout has an empty viewport %dx%d", l.Viewport.Width, l.Viewport.Height)
	}
	if l.Viewport != requested {
		return fmt.Errorf("renderclient: layout viewport %dx%d does not match the requested %dx%d", l.Viewport.Width, l.Viewport.Height, requested.Width, requested.Height)
	}
	if l.Page.Width <= 0 || l.Page.Height <= 0 {
		return fmt.Errorf("renderclient: layout reports an empty document %dx%d", l.Page.Width, l.Page.Height)
	}
	if float64(l.Page.Width) > maxPageDimension || float64(l.Page.Height) > maxPageDimension {
		return fmt.Errorf("renderclient: document %dx%d is beyond the %g px limit", l.Page.Width, l.Page.Height, maxPageDimension)
	}
	if !finiteNumber(l.Scroll.Applied) || l.Scroll.Applied < 0 || l.Scroll.Applied > float64(l.Page.Height) {
		return fmt.Errorf("renderclient: applied scroll %v is outside the document", l.Scroll.Applied)
	}
	for index, run := range l.TextRuns {
		if err := validateRun(index, run); err != nil {
			return err
		}
	}
	for index, link := range l.Links {
		if err := validateLink(index, link, l.Viewport); err != nil {
			return err
		}
	}
	for index, image := range l.Images {
		if err := validateImage(index, image, l.Viewport); err != nil {
			return err
		}
	}
	return nil
}

func validateRun(index int, run TextRun) error {
	if HasControl(run.Text) {
		return fmt.Errorf("renderclient: text run %d carries a control character", index)
	}
	if HasControl(run.Href) {
		return fmt.Errorf("renderclient: text run %d carries control characters in its href", index)
	}
	if err := checkBox("text run "+fmt.Sprint(index), run.Box); err != nil {
		return err
	}
	if !run.Box.Drawable() {
		return fmt.Errorf("renderclient: text run %d has no area: %gx%g", index, run.Width, run.Height)
	}
	if _, _, _, ok := ParseColor(run.Color); !ok {
		return fmt.Errorf("renderclient: text run %d carries colour %q, which is not #rgb/#rrggbb/#rrggbbaa", index, run.Color)
	}
	if !finiteNumber(run.FontSize) || run.FontSize < 0 || run.FontSize > maxPageDimension {
		return fmt.Errorf("renderclient: text run %d carries font size %v", index, run.FontSize)
	}
	if err := validateWeight(index, run.FontWeight); err != nil {
		return err
	}
	if err := validateItalic(index, run.Italic); err != nil {
		return err
	}
	return nil
}

// validateWeight exige un peso coherente: disponible con un valor dentro del rango
// de CSS, o no disponible sin valor. Una bandera que contradice al valor se rechaza
// porque no se puede saber cuál de los dos miente.
func validateWeight(index int, weight ReportedNumber) error {
	if !weight.Available {
		if weight.Value != nil {
			return fmt.Errorf("renderclient: text run %d carries font weight %v without reporting it available", index, *weight.Value)
		}
		return nil
	}
	if weight.Value == nil {
		return fmt.Errorf("renderclient: text run %d says its font weight is available but carries no value", index)
	}
	value := *weight.Value
	if !finiteNumber(value) || value < minFontWeight || value > maxFontWeight {
		return fmt.Errorf("renderclient: text run %d carries font weight %v, outside %g–%g", index, value, minFontWeight, maxFontWeight)
	}
	return nil
}

// validateItalic aplica la misma regla a la bandera de cursiva.
func validateItalic(index int, italic ReportedFlag) error {
	if italic.Available {
		if italic.Value == nil {
			return fmt.Errorf("renderclient: text run %d says italic is available but carries no value", index)
		}
		return nil
	}
	if italic.Value != nil {
		return fmt.Errorf("renderclient: text run %d carries an italic value without reporting it available", index)
	}
	return nil
}

func validateLink(index int, link Link, viewport Viewport) error {
	if HasControl(link.Href) {
		return fmt.Errorf("renderclient: link %d carries control characters in its href", index)
	}
	if err := checkBox("link "+fmt.Sprint(index), link.Box); err != nil {
		return err
	}
	if link.InViewport && !link.Box.intersects(viewport) {
		return fmt.Errorf("renderclient: link %d claims to be visible but lies outside %dx%d", index, viewport.Width, viewport.Height)
	}
	return nil
}

func validateImage(index int, image Image, viewport Viewport) error {
	if HasControl(image.Src) {
		return fmt.Errorf("renderclient: image %d carries control characters in its src", index)
	}
	if err := checkBox("image "+fmt.Sprint(index), image.Box); err != nil {
		return err
	}
	if image.InViewport && !image.Box.intersects(viewport) {
		return fmt.Errorf("renderclient: image %d claims to be visible but lies outside %dx%d", index, viewport.Width, viewport.Height)
	}
	return nil
}

// checkBox rechaza una caja cuyos números no sirven. Un tamaño cero o negativo se
// rechaza para el texto, que no dibujaría nada; los enlaces y las imágenes
// conservan sus cajas de tamaño cero porque el motor las informa para contenido
// que no pudo obtener, y FocusableLinks/ReportableImages las descartan después.
func checkBox(what string, box Box) error {
	if !box.finite() {
		return fmt.Errorf("renderclient: %s has a non-finite box", what)
	}
	if box.Width < 0 || box.Height < 0 {
		return fmt.Errorf("renderclient: %s has a negative size %gx%g", what, box.Width, box.Height)
	}
	if math.Abs(box.X) > maxPageDimension || math.Abs(box.Y) > maxPageDimension || box.Width > maxPageDimension || box.Height > maxPageDimension {
		return fmt.Errorf("renderclient: %s is beyond the %g px limit", what, maxPageDimension)
	}
	return nil
}

// FocusableLinks conserva los enlaces que un teclado o un ratón pueden enfocar:
// los que tienen área. Las cajas de tamaño cero son geometría vacía del motor, no
// un objetivo.
func (l Layout) FocusableLinks() []Link {
	links := make([]Link, 0, len(l.Links))
	for _, link := range l.Links {
		if link.Box.Drawable() {
			links = append(links, link)
		}
	}
	return links
}

// ReportableImages conserva las cajas de imagen que merece la pena informar: las
// imágenes abiertas y las bloqueadas que aún reservan espacio.
func (l Layout) ReportableImages() []Image {
	images := make([]Image, 0, len(l.Images))
	for _, image := range l.Images {
		if image.Box.Drawable() {
			images = append(images, image)
		}
	}
	return images
}

// Validate rechaza un hit test cuyo punto y respuesta no coinciden, o cuyas cajas
// no se podrían dibujar.
func (h Hit) Validate(viewport Viewport) error {
	if !viewport.Valid() {
		return fmt.Errorf("renderclient: hit test needs a visible viewport, got %dx%d", viewport.Width, viewport.Height)
	}
	if math.IsNaN(h.X) || math.IsNaN(h.Y) || math.IsInf(h.X, 0) || math.IsInf(h.Y, 0) {
		return fmt.Errorf("renderclient: hit test point is not a number")
	}
	inside := h.X >= 0 && h.Y >= 0 && h.X <= float64(viewport.Width) && h.Y <= float64(viewport.Height)
	if h.InViewport != inside {
		return fmt.Errorf("renderclient: hit test says in_viewport=%v for point %v,%v in %dx%d", h.InViewport, h.X, h.Y, viewport.Width, viewport.Height)
	}
	if !h.InViewport {
		if h.Link != nil || h.Image != nil || h.TextRun != nil {
			return fmt.Errorf("renderclient: hit test answered outside the viewport with a box")
		}
		return nil
	}
	if h.Link != nil {
		if err := validateLink(0, *h.Link, viewport); err != nil {
			return err
		}
	}
	if h.Image != nil {
		if err := validateImage(0, *h.Image, viewport); err != nil {
			return err
		}
	}
	if h.TextRun != nil {
		if err := validateRun(0, *h.TextRun); err != nil {
			return err
		}
	}
	return nil
}

// HasControl detecta runas que nunca deben llegar al terminal: C0, DEL y el rango
// C1. Replica internal/render: el texto del correo no es de confianza y una tirada
// dibujada tal cual dejaría que el mensaje gobernara el terminal.
func HasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return true
		}
	}
	return false
}

// ParseColor lee el color del motor como triplete RGB. Una cadena vacía es que el
// motor dice "sin color", no un fallo; cualquier otro valor debe ser un triplete
// hexadecimal antes de convertirse en una secuencia ANSI.
func ParseColor(value string) (r, g, b uint8, ok bool) {
	if value == "" {
		return 0, 0, 0, false
	}
	hex := strings.TrimPrefix(value, "#")
	if len(hex) != len(value)-1 {
		return 0, 0, 0, false
	}
	switch len(hex) {
	case 3:
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	case 6, 8:
		hex = hex[:6]
	default:
		return 0, 0, 0, false
	}
	value32, err := parseHex(hex)
	if err != nil {
		return 0, 0, 0, false
	}
	return uint8(value32 >> 16), uint8(value32 >> 8), uint8(value32), true
}

func parseHex(hex string) (uint32, error) {
	var out uint32
	for _, r := range hex {
		var digit uint32
		switch {
		case r >= '0' && r <= '9':
			digit = uint32(r - '0')
		case r >= 'a' && r <= 'f':
			digit = uint32(r-'a') + 10
		case r >= 'A' && r <= 'F':
			digit = uint32(r-'A') + 10
		default:
			return 0, errors.New("not hexadecimal")
		}
		out = out<<4 | digit
	}
	return out, nil
}

// OpenableURL acepta solo los esquemas que Mailrail entrega al abridor del
// sistema. Un mensaje puede llevar cualquier href; abrirlo es una acción
// explícita del usuario y nunca debe llegar a file:, javascript: ni a un shell.
func OpenableURL(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("renderclient: the link has no target")
	}
	if HasControl(raw) {
		return "", errors.New("renderclient: the link carries control characters")
	}
	if len(raw) > maxURLLen {
		return "", fmt.Errorf("renderclient: the link is longer than %d bytes", maxURLLen)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("renderclient: the link is not a URL: %w", err)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		if parsed.Host == "" {
			return "", errors.New("renderclient: the link has no host")
		}
	case "mailto":
	default:
		return "", fmt.Errorf("renderclient: refusing to open a %q link", parsed.Scheme)
	}
	return parsed.String(), nil
}

func finiteNumber(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
