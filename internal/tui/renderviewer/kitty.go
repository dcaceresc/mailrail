package renderviewer

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"strings"
)

// Secuencias y tope del protocolo de gráficos de Kitty. Todo lo que el visor
// escribe alrededor de los píxeles vive aquí; la geometría del mensaje la pone
// el resto de la rebanada.
const (
	// kittyIntroducer abre cada trozo APC de la secuencia: ESC _ G.
	kittyIntroducer = "\x1b_G"
	// kittyTerminator cierra cada trozo con ST.
	kittyTerminator = "\x1b\\"
	// kittyPNGData declara f=32: el payload son bytes PNG, así que el terminal
	// toma las dimensiones de su cabecera y no hace falta repetirlas.
	kittyPNGData = 32
	// kittyChunkBase64Bytes es el máximo de payload base64 que admite cada APC
	// (4 KiB, el tope del protocolo). El exceso se reparte en trozos m=1.
	kittyChunkBase64Bytes = 4096
	// kittyMaxBytes acota una secuencia entera. Una imagen que no cabe en este
	// presupuesto se queda con su marcador, igual que en SIXEL.
	kittyMaxBytes = 1 << 20
)

// kittyDeleteAll borra del terminal los gráficos colocados (a=d con d=A) y
// silencia la respuesta con q=1. Es el borrado propio del protocolo: ESC[2J
// borra las celdas, no retira los gráficos ya colocados, así que se envía antes
// de repintar y al salir.
const kittyDeleteAll = "\x1b_Ga=d,d=A,q=1\x1b\\"

// kittyImage es una secuencia Kitty ya codificada y el tamaño del PNG que lleva.
type kittyImage struct {
	seq           string
	width, height int
}

// encodeKitty transmite la imagen como bytes PNG (a=T, f=32) y la coloca en la
// rejilla de celdas cols×rows (c,r). Es la contraparte de encodeSixel: la misma
// imagen ya escalada, la misma política de presupuesto, otra forma de
// transportarla. Un fallo aquí nunca emite la secuencia a medias.
func encodeKitty(source image.Image, cols, rows int) (kittyImage, bool) {
	bounds := source.Bounds()
	if bounds.Dx() <= 0 || bounds.Dy() <= 0 || cols < 1 || rows < 1 {
		return kittyImage{}, false
	}
	var pngBuffer bytes.Buffer
	if err := png.Encode(&pngBuffer, source); err != nil {
		return kittyImage{}, false
	}
	seq, ok := kittySequence(pngBuffer.Bytes(), cols, rows)
	if !ok {
		return kittyImage{}, false
	}
	return kittyImage{seq: seq, width: bounds.Dx(), height: bounds.Dy()}, true
}

// kittySequence parte el payload base64 en APC de kittyChunkBase64Bytes. Cada
// trozo cierra con ST; los intermedios declaran m=1 y el último nada, que es
// como el protocolo distingue una transmisión completa.
func kittySequence(pngBytes []byte, cols, rows int) (string, bool) {
	if len(pngBytes) == 0 {
		return "", false
	}
	payload := base64.StdEncoding.EncodeToString(pngBytes)
	chunks := make([]string, 0, len(payload)/kittyChunkBase64Bytes+1)
	for start := 0; start < len(payload); start += kittyChunkBase64Bytes {
		end := start + kittyChunkBase64Bytes
		if end > len(payload) {
			end = len(payload)
		}
		chunks = append(chunks, payload[start:end])
	}
	var out strings.Builder
	out.Grow(len(payload) + len(chunks)*24)
	out.WriteString(fmt.Sprintf("%sa=T,f=%d,q=1,c=%d,r=%d;", kittyIntroducer, kittyPNGData, cols, rows))
	for index, chunk := range chunks {
		if index > 0 {
			out.WriteString(kittyIntroducer)
			out.WriteString("m=1;")
		}
		out.WriteString(chunk)
		if index < len(chunks)-1 {
			out.WriteString("m=1")
		}
		out.WriteString(kittyTerminator)
		if out.Len() > kittyMaxBytes {
			return "", false
		}
	}
	return out.String(), true
}
