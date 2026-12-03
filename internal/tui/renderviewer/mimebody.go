package renderviewer

import (
	"bytes"
	"encoding/base64"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"unicode/utf8"
)

// maxFallbackBody acota cuánto de un mensaje lee el respaldo de texto plano.
const maxFallbackBody = 512 << 10

// messageBody reduce un archivo de mensaje al cuerpo que el motor de respaldo
// puede leer: cabeceras descartadas, codificación de transferencia decodificada y
// la parte text/plain preferida sobre la HTML. El segundo resultado indica si el
// cuerpo es marcado.
//
// El camino real de Mailrail ya entrega texto decodificado al visor; esto mantiene
// utilizable el visor experimental sobre un .eml crudo cuando falta el binario de
// Rust.
func messageBody(path string, raw []byte) ([]byte, bool) {
	if !strings.HasSuffix(strings.ToLower(path), ".eml") {
		return raw, true
	}
	if message, err := mail.ReadMessage(bytes.NewReader(raw)); err == nil {
		body, readErr := readLimited(message.Body)
		if readErr == nil {
			return decodeEntity(message.Header.Get("Content-Type"), message.Header.Get("Content-Transfer-Encoding"), body, 0)
		}
	}
	return afterHeaders(raw), false
}

// decodeEntity desenvuelve una entidad MIME: de un contenedor multipart se recorre
// la parte de texto, y una hoja se decodifica según su transferencia. La
// profundidad está acotada para que un mensaje hostil no anide sin fin.
func decodeEntity(contentType, encoding string, body []byte, depth int) ([]byte, bool) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType, params = "", map[string]string{}
	}
	if strings.HasPrefix(mediaType, "multipart/") && params["boundary"] != "" && depth < 3 {
		reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		var fallback []byte
		fallbackMarkup := false
		for {
			part, partErr := reader.NextPart()
			if partErr != nil {
				break
			}
			decoded, readErr := readLimited(part)
			if readErr != nil {
				continue
			}
			partType := part.Header.Get("Content-Type")
			candidate, markup := decodeEntity(partType, part.Header.Get("Content-Transfer-Encoding"), decoded, depth+1)
			if len(candidate) == 0 {
				continue
			}
			if strings.HasPrefix(strings.ToLower(partType), "text/plain") {
				return candidate, markup
			}
			if fallback == nil {
				fallback, fallbackMarkup = candidate, markup
			}
		}
		if fallback != nil {
			return fallback, fallbackMarkup
		}
	}
	decoded := decodeTransfer(encoding, body)
	return toUTF8(decoded, params["charset"]), strings.HasPrefix(mediaType, "text/html")
}

func decodeTransfer(encoding string, body []byte) []byte {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "quoted-printable":
		decoded, err := readLimited(quotedprintable.NewReader(bytes.NewReader(body)))
		if err == nil {
			return decoded
		}
	case "base64":
		decoded, err := readLimited(base64.NewDecoder(base64.StdEncoding, bytes.NewReader(body)))
		if err == nil {
			return decoded
		}
	}
	return body
}

// toUTF8 convierte los dos juegos de bytes que un corpus sintético puede llevar.
// Cualquier otro se deja intacto: adivinar una codificación inventaría texto.
func toUTF8(body []byte, charset string) []byte {
	if utf8.Valid(body) {
		return body
	}
	switch strings.ToLower(charset) {
	case "iso-8859-1", "latin1", "windows-1252":
		var out strings.Builder
		for _, b := range body {
			out.WriteRune(rune(b))
		}
		return []byte(out.String())
	}
	return body
}

func readLimited(reader io.Reader) ([]byte, error) {
	return io.ReadAll(io.LimitReader(reader, maxFallbackBody))
}

// afterHeaders es el último recurso cuando un mensaje no se puede analizar: salta
// el bloque de cabeceras en la primera línea en blanco.
func afterHeaders(raw []byte) []byte {
	if index := bytes.Index(raw, []byte("\r\n\r\n")); index >= 0 {
		return raw[index+4:]
	}
	if index := bytes.Index(raw, []byte("\n\n")); index >= 0 {
		return raw[index+2:]
	}
	return raw
}

// fallbackMarkup es lo que el visor entrega al motor de texto plano. Un cuerpo de
// texto se convierte en un párrafo por línea: internal/render descarta los saltos
// de línea de los nodos de texto, así que sin el marcado el respaldo uniría el
// mensaje en una sola tirada.
func fallbackMarkup(path string, raw []byte) []byte {
	body, markup := messageBody(path, raw)
	if markup {
		return body
	}
	var out strings.Builder
	for _, line := range strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		out.WriteString("<p>")
		out.WriteString(html.EscapeString(line))
		out.WriteString("</p>\n")
	}
	return []byte(out.String())
}
