package renderclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"
)

const (
	// MaxImageBytes es el payload máximo que el cliente acepta por imagen. Es el
	// mismo techo que aplica el renderizador; un cliente puede pedir menos con
	// ImageBytesOptions.MaxImageBytes, nunca más.
	MaxImageBytes = 1 << 20
	// MaxImageTotalBytes acota la suma de los payloads de una sola respuesta de
	// `get_images`.
	MaxImageTotalBytes = 8 << 20
	// maxImageDimension y maxImagePixels acotan lo que la cabecera de una imagen
	// puede declarar. Una cabecera hostil no debe hacer que el visor reserve un
	// lienzo de un millón por un millón de píxeles.
	maxImageDimension = 100_000
	maxImagePixels    = 40_000_000
)

// ImageBytesScope es la selección explícita de qué imágenes llevan sus bytes en
// la respuesta. Se nombra en la solicitud: sin ella el renderizador no envía
// ningún frame binario, así que la forma JSON de siempre sigue siendo válida.
type ImageBytesScope string

const (
	// ImageBytesNone pide solo las cajas. Es el valor por defecto.
	ImageBytesNone ImageBytesScope = "none"
	// ImageBytesViewport pide las imágenes disponibles y dentro del viewport: las
	// únicas que un visor puede dibujar en el frame que está componiendo.
	ImageBytesViewport ImageBytesScope = "viewport"
	// ImageBytesAll pide todas las imágenes con píxeles.
	ImageBytesAll ImageBytesScope = "all"
)

// ImageBytesOptions elige la selección y, opcionalmente, baja el límite por
// imagen. Cero deja el techo del protocolo.
type ImageBytesOptions struct {
	Scope         ImageBytesScope
	MaxImageBytes int
}

func (o ImageBytesOptions) scope() ImageBytesScope {
	if o.Scope == "" {
		return ImageBytesNone
	}
	return o.Scope
}

func (o ImageBytesOptions) maxImageBytes() int {
	if o.MaxImageBytes <= 0 || o.MaxImageBytes > MaxImageBytes {
		return MaxImageBytes
	}
	return o.MaxImageBytes
}

// GetImages devuelve las cajas de imagen del documento activo, sin bytes. Es la
// forma que usa un llamador al que solo le interesa la geometría.
func (c *Client) GetImages(ctx context.Context, documentID uint64) ([]Image, error) {
	return c.getImages(ctx, documentID, ImageBytesOptions{})
}

// GetImagesWithBytes devuelve las cajas y, para las imágenes que la selección
// nombra, sus bytes codificados en frames binarios. Cada payload se valida antes
// de devolverlo: firma, cabecera, tipo, tamaño declarado, dimensiones y digest,
// con la misma desconfianza que el PNG del viewport.
func (c *Client) GetImagesWithBytes(ctx context.Context, documentID uint64, options ImageBytesOptions) ([]Image, error) {
	switch options.scope() {
	case ImageBytesNone, ImageBytesViewport, ImageBytesAll:
	default:
		return nil, fmt.Errorf("renderclient: get_images cannot select %q images", options.Scope)
	}
	return c.getImages(ctx, documentID, options)
}

func (c *Client) getImages(ctx context.Context, documentID uint64, options ImageBytesOptions) ([]Image, error) {
	viewport, err := c.viewportFor(documentID, Viewport{})
	if err != nil {
		return nil, err
	}
	params := struct {
		DocumentID    uint64 `json:"document_id"`
		IncludeBytes  string `json:"include_bytes,omitempty"`
		MaxImageBytes int    `json:"max_image_bytes,omitempty"`
	}{
		DocumentID:    documentID,
		MaxImageBytes: options.MaxImageBytes,
	}
	if scope := options.scope(); scope != ImageBytesNone {
		params.IncludeBytes = string(scope)
	}
	result, err := c.call(ctx, "get_images", params)
	if err != nil {
		return nil, err
	}
	var answer struct {
		DocumentID uint64   `json:"document_id"`
		Viewport   Viewport `json:"viewport"`
		Images     []Image  `json:"images"`
	}
	if err := decodeResult("get_images", result, &answer); err != nil {
		return nil, err
	}
	if answer.DocumentID != documentID {
		return nil, protocolErrorf("malformed_response", false, "get_images answered document %d, asked %d", answer.DocumentID, documentID)
	}
	if answer.Viewport != viewport {
		return nil, protocolErrorf("malformed_response", false, "get_images reported a %dx%d viewport, the document was laid out at %dx%d", answer.Viewport.Width, answer.Viewport.Height, viewport.Width, viewport.Height)
	}
	for index, image := range answer.Images {
		if err := validateImage(index, image, viewport); err != nil {
			return nil, err
		}
	}
	if err := attachImagePayloads(answer.Images, result.binary, options); err != nil {
		return nil, err
	}
	return answer.Images, nil
}

// attachImagePayloads empareja cada frame binario con la imagen que lo declaró.
// El índice `data.frame` es la posición del frame dentro de la respuesta, así que
// un frame de más, uno repetido o uno que nadie reclama se detecta sin confiar en
// el orden de llegada.
func attachImagePayloads(images []Image, binary [][]byte, options ImageBytesOptions) error {
	claimed := make([]bool, len(binary))
	total := 0
	for index := range images {
		image := &images[index]
		if image.Data == nil {
			continue
		}
		frame := image.Data.Frame
		if frame < 0 || frame >= len(binary) {
			return protocolErrorf("malformed_response", false, "image %d claims binary frame %d of %d", index, frame, len(binary))
		}
		if claimed[frame] {
			return protocolErrorf("malformed_response", false, "binary frame %d is claimed by more than one image", frame)
		}
		claimed[frame] = true
		payload := binary[frame]
		if err := validateImageData(index, *image, payload, options.maxImageBytes()); err != nil {
			return err
		}
		total += len(payload)
		if total > MaxImageTotalBytes {
			return protocolErrorf("malformed_response", false, "get_images carried %d image bytes, over the %d limit", total, MaxImageTotalBytes)
		}
		image.Payload = payload
	}
	for frame, used := range claimed {
		if !used {
			return protocolErrorf("malformed_response", false, "binary frame %d belongs to no image", frame)
		}
	}
	return nil
}

// validateImageData cruza lo que la imagen declara con lo que el payload es. La
// cabecera manda: un tamaño declarado que no coincide con la suya se rechaza en
// lugar de recortarse o de confiar en el campo.
func validateImageData(index int, image Image, payload []byte, maxImageBytes int) error {
	data := image.Data
	encoding := data.Encoding
	if encoding != "binary-frame" {
		return protocolErrorf("malformed_response", false, "image %d reported encoding %q", index, encoding)
	}
	if data.Bytes != len(payload) {
		return protocolErrorf("malformed_response", false, "image %d declared %d bytes, sent %d", index, data.Bytes, len(payload))
	}
	if len(payload) == 0 {
		return protocolErrorf("malformed_response", false, "image %d carried an empty payload", index)
	}
	if len(payload) > maxImageBytes {
		return protocolErrorf("malformed_response", false, "image %d carries %d bytes, over the %d limit", index, len(payload), maxImageBytes)
	}
	mediaType, err := sniffImageMediaType(payload)
	if err != nil {
		return protocolErrorf("malformed_response", false, "image %d: %v", index, err)
	}
	if !strings.EqualFold(strings.TrimSpace(data.MediaType), mediaType) {
		return protocolErrorf("malformed_response", false, "image %d declared %q but the payload is %s", index, data.MediaType, mediaType)
	}
	width, height, err := imageHeaderSize(payload)
	if err != nil {
		return protocolErrorf("malformed_response", false, "image %d: %v", index, err)
	}
	if width > maxImageDimension || height > maxImageDimension || width*height > maxImagePixels {
		return protocolErrorf("malformed_response", false, "image %d is %dx%d, over the %d px limit", index, width, height, maxImagePixels)
	}
	if data.Width != 0 || data.Height != 0 {
		if data.Width != width || data.Height != height {
			return protocolErrorf("malformed_response", false, "image %d claims %dx%d, its header is %dx%d", index, data.Width, data.Height, width, height)
		}
	}
	digest := sha256.Sum256(payload)
	if !strings.EqualFold(hex.EncodeToString(digest[:]), data.SHA256) {
		return protocolErrorf("malformed_response", false, "image %d digest does not match the bytes it sent", index)
	}
	return nil
}

// sniffImageMediaType lee la firma y devuelve el tipo que esos bytes son, no el
// que dicen ser.
func sniffImageMediaType(payload []byte) (string, error) {
	switch {
	case len(payload) >= 8 && bytes.Equal(payload[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return "image/png", nil
	case len(payload) >= 3 && payload[0] == 0xff && payload[1] == 0xd8 && payload[2] == 0xff:
		return "image/jpeg", nil
	case len(payload) >= 6 && (string(payload[:6]) == "GIF87a" || string(payload[:6]) == "GIF89a"):
		return "image/gif", nil
	}
	return "", errors.New("the payload carries no PNG, JPEG or GIF signature")
}

// imageHeaderSize lee las dimensiones de la cabecera. `image.DecodeConfig` solo
// recorre la cabecera, así que un payload truncado o corrupto se rechaza aquí en
// vez de reservar el lienzo que declare.
func imageHeaderSize(payload []byte) (int, int, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(payload))
	if err != nil {
		return 0, 0, fmt.Errorf("the header does not decode: %w", err)
	}
	if mime := "image/" + format; !imageMediaTypeCompatible(mime) {
		return 0, 0, fmt.Errorf("the header is %s, which this client does not draw", mime)
	}
	if config.Width <= 0 || config.Height <= 0 {
		return 0, 0, fmt.Errorf("the header declares %dx%d", config.Width, config.Height)
	}
	return config.Width, config.Height, nil
}

func imageMediaTypeCompatible(mediaType string) bool {
	switch mediaType {
	case "image/png", "image/jpeg", "image/gif":
		return true
	}
	return false
}
