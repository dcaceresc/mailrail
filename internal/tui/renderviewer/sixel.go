package renderviewer

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"sort"
	"strings"

	"mailrail/internal/renderclient"
)

const (
	// sixelIntroducer abre un bloque SIXEL: DCS con macro de píxel 1:1, fondo
	// transparente y rejilla horizontal 0.
	sixelIntroducer = "\x1bP0;1;0q"
	// sixelTerminator cierra el bloque con ST.
	sixelTerminator = "\x1b\\"
	// sixelLevels es la resolución por canal de la paleta 6×6×6. Son 216
	// registros, por debajo del máximo de 256 que admite el protocolo.
	sixelLevels = 6
	// sixelColors es el número de entradas de esa paleta.
	sixelColors = sixelLevels * sixelLevels * sixelLevels
	// sixelMaxCropPixels acota la zona que se codifica. Por encima se reduce por
	// muestreo entero en vez de crecer sin límite.
	sixelMaxCropPixels = 240_000
	// sixelMaxBytes acota una secuencia. Una imagen que no cabe en este
	// presupuesto se queda con su marcador, que es preferible a un frame de
	// varios megabytes.
	sixelMaxBytes = 1 << 20
	// sixelColorsPerBand limita los pasos de una banda de seis filas. Una foto
	// puede tener cientos de colores distintos en seis filas; sin este límite, el
	// payload crecería hasta agotar el presupuesto y la imagen acabaría en su
	// marcador. Los colores que no caben se aproximan al más cercano que sí.
	sixelColorsPerBand = 16
	// sixelBottomMarginPX deja aire bajo el bloque para que el terminal no
	// desplace la pantalla al pintar un gráfico que llega al borde inferior.
	sixelBottomMarginPX = 6.0
)

// sixelImage es una secuencia SIXEL ya codificada y el tamaño que declara.
type sixelImage struct {
	seq           string
	width, height int
}

// decodePNG lee el frame binario del renderizador. El cliente ya comprobó firma,
// IHDR y digest; aquí solo se decodifica lo que se va a recortar.
func decodePNG(data []byte) (image.Image, error) {
	frame, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("render frame is not a PNG: %w", err)
	}
	return frame, nil
}

// decodeImage decodifica los bytes de una imagen que el cliente ya validó: firma,
// cabecera, tipo, tamaño y digest. Los formatos registrados son los que el
// protocolo admite; cualquier otro se rechaza antes de llegar aquí.
func decodeImage(payload []byte) (image.Image, error) {
	decoded, _, err := image.Decode(bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("image bytes do not decode: %w", err)
	}
	return decoded, nil
}

// scaleImage ajusta una imagen al tamaño que ocupa su caja. El muestreo es entero
// y determinista: cada posición del destino toma el píxel de origen en la misma
// proporción, así que la misma entrada produce siempre la misma secuencia.
func scaleImage(source image.Image, width, height int) image.Image {
	bounds := source.Bounds()
	if width <= 0 || height <= 0 || bounds.Dx() <= 0 || bounds.Dy() <= 0 {
		return source
	}
	if bounds.Dx() == width && bounds.Dy() == height {
		return source
	}
	target := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		sourceY := bounds.Min.Y + y*bounds.Dy()/height
		for x := 0; x < width; x++ {
			sourceX := bounds.Min.X + x*bounds.Dx()/width
			target.Set(x, y, source.At(sourceX, sourceY))
		}
	}
	return target
}

// cropForImage devuelve la zona del frame que corresponde a una caja de imagen,
// recortada al propio frame y al alto disponible en el terminal. Una caja
// desplazada por encima del viewport conserva solo su parte visible; una caja
// más ancha que el frame se corta en el borde.
func cropForImage(box renderclient.Box, frameWidth, frameHeight int, maxHeightPX float64) image.Rectangle {
	if !box.Drawable() || frameWidth <= 0 || frameHeight <= 0 {
		return image.Rectangle{}
	}
	left := int(math.Round(box.X))
	top := int(math.Round(box.Y))
	right := int(math.Round(box.X + box.Width))
	bottom := int(math.Round(box.Y + box.Height))
	if limit := int(math.Floor(maxHeightPX)); bottom > top+limit {
		bottom = top + limit
	}
	return image.Rect(left, top, right, bottom).Intersect(image.Rect(0, 0, frameWidth, frameHeight))
}

// sampleStep es el paso de muestreo que mantiene la zona codificada dentro del
// presupuesto de píxeles. Es 1 en las imágenes de correo habituales.
func sampleStep(width, height int) int {
	step := 1
	for (width/step)*(height/step) > sixelMaxCropPixels {
		step++
	}
	return step
}

// sampleIndices reduce la zona indicada a la rejilla de píxeles que el
// codificador escribe: el paso de muestreo entero y la cuantización a la paleta
// 6×6×6. Lo comparten encodeSixel y la medición de fidelidad, para que las dos
// hablen de los mismos píxeles.
func sampleIndices(frame image.Image, rect image.Rectangle) (indices []uint8, width, height, step int) {
	width, height = rect.Dx(), rect.Dy()
	if width <= 0 || height <= 0 {
		return nil, 0, 0, 0
	}
	step = sampleStep(width, height)
	outWidth, outHeight := width/step, height/step
	if outWidth < 1 {
		outWidth = 1
	}
	if outHeight < 1 {
		outHeight = 1
	}
	indices = make([]uint8, outWidth*outHeight)
	for row := 0; row < outHeight; row++ {
		for col := 0; col < outWidth; col++ {
			r, g, b, _ := frame.At(rect.Min.X+col*step, rect.Min.Y+row*step).RGBA()
			indices[row*outWidth+col] = quantize(uint8(r>>8), uint8(g>>8), uint8(b>>8))
		}
	}
	return indices, outWidth, outHeight, step
}

// bandCounts cuenta los registros presentes en una banda de seis filas, que es
// la unidad en la que el codificador elige su paleta.
func bandCounts(indices []uint8, width, height, bandStart int) [sixelColors]int {
	var counts [sixelColors]int
	for row := bandStart; row < bandStart+6 && row < height; row++ {
		for col := 0; col < width; col++ {
			counts[indices[row*width+col]]++
		}
	}
	return counts
}

// encodeSixel convierte la zona indicada de un frame en una secuencia SIXEL.
//
// La paleta es fija (6×6×6) y cada banda de seis filas pinta solo sus dieciséis
// colores más frecuentes; el resto se aproxima al más cercano, y las tiradas
// largas usan `!n`. El fondo es transparente: los píxeles que no se pintan dejan
// ver la celda que hay debajo.
func encodeSixel(frame image.Image, rect image.Rectangle) (sixelImage, bool) {
	width, height := rect.Dx(), rect.Dy()
	if width <= 0 || height <= 0 {
		return sixelImage{}, false
	}
	indices, outWidth, outHeight, _ := sampleIndices(frame, rect)
	if len(indices) == 0 {
		return sixelImage{}, false
	}

	var out strings.Builder
	out.Grow(256 + outWidth*outHeight/4)
	out.WriteString(sixelIntroducer)
	fmt.Fprintf(&out, "\"1;1;%d;%d", outWidth, outHeight)
	var defined [sixelColors]bool
	for bandStart := 0; bandStart < outHeight; bandStart += 6 {
		counts := bandCounts(indices, outWidth, outHeight, bandStart)
		present := frequentColors(counts[:], sixelColorsPerBand)
		if len(present) == 0 {
			continue
		}
		translate := nearestTable(present)
		for position, index := range present {
			if !defined[index] {
				red, green, blue := paletteRGB(index)
				fmt.Fprintf(&out, "#%d;2;%d;%d;%d", index, red, green, blue)
				defined[index] = true
			}
			fmt.Fprintf(&out, "#%d", index)
			writeSixelPass(&out, indices, outWidth, outHeight, bandStart, index, translate)
			switch {
			case position+1 < len(present):
				out.WriteByte('$')
			case bandStart+6 < outHeight:
				out.WriteByte('-')
			}
			if out.Len() > sixelMaxBytes {
				return sixelImage{}, false
			}
		}
	}
	out.WriteString(sixelTerminator)
	if out.Len() > sixelMaxBytes {
		return sixelImage{}, false
	}
	return sixelImage{seq: out.String(), width: outWidth, height: outHeight}, true
}

// writeSixelPass escribe el paso de un color sobre una banda de seis filas. Cada
// carácter codifica seis píxeles verticales y el relleno de la derecha se omite,
// porque `?` no pinta nada.
func writeSixelPass(out *strings.Builder, indices []uint8, width, height, bandStart, color int, translate *[sixelColors]uint8) {
	chars := make([]byte, width)
	last := -1
	for col := 0; col < width; col++ {
		bits := 0
		for bit := 0; bit < 6; bit++ {
			row := bandStart + bit
			if row >= height {
				break
			}
			if int(translate[indices[row*width+col]]) == color {
				bits |= 1 << bit
			}
		}
		chars[col] = byte('?' + bits)
		if bits != 0 {
			last = col
		}
	}
	for col := 0; col <= last; {
		run := 1
		for col+run <= last && chars[col+run] == chars[col] {
			run++
		}
		if run >= 4 {
			fmt.Fprintf(out, "!%d%c", run, chars[col])
		} else {
			for index := 0; index < run; index++ {
				out.WriteByte(chars[col])
			}
		}
		col += run
	}
}

// frequentColors devuelve, como mucho, los `limit` registros más frecuentes de
// una banda, en orden ascendente para que la secuencia sea determinista.
func frequentColors(counts []int, limit int) []int {
	present := make([]int, 0, limit)
	for index, count := range counts {
		if count > 0 {
			present = append(present, index)
		}
	}
	sort.SliceStable(present, func(left, right int) bool {
		if counts[present[left]] != counts[present[right]] {
			return counts[present[left]] > counts[present[right]]
		}
		return present[left] < present[right]
	})
	if len(present) > limit {
		present = present[:limit]
	}
	sort.Ints(present)
	return present
}

// nearestTable traduce cada registro de la paleta al registro emitido más
// cercano. Un color que no cabe en el presupuesto de la banda se aproxima al que
// sí se pinta, en vez de perderse o de abrir otro paso.
func nearestTable(present []int) *[sixelColors]uint8 {
	var table [sixelColors]uint8
	for index := 0; index < sixelColors; index++ {
		best, bestDistance := 0, -1
		for _, candidate := range present {
			distance := levelDistance(index, candidate)
			if bestDistance < 0 || distance < bestDistance {
				best, bestDistance = candidate, distance
			}
		}
		table[index] = uint8(best)
	}
	return &table
}

// levelDistance separa dos registros en niveles de la paleta.
func levelDistance(left, right int) int {
	leftRed := left / (sixelLevels * sixelLevels)
	leftGreen := (left / sixelLevels) % sixelLevels
	leftBlue := left % sixelLevels
	rightRed := right / (sixelLevels * sixelLevels)
	rightGreen := (right / sixelLevels) % sixelLevels
	rightBlue := right % sixelLevels
	return absInt(leftRed-rightRed) + absInt(leftGreen-rightGreen) + absInt(leftBlue-rightBlue)
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

// quantize reduce un color a la paleta 6×6×6.
func quantize(red, green, blue uint8) uint8 {
	level := func(value uint8) int {
		return (int(value)*(sixelLevels-1) + 127) / 255
	}
	return uint8(level(red)*sixelLevels*sixelLevels + level(green)*sixelLevels + level(blue))
}

// paletteRGB devuelve el color de un registro en los porcentajes que pide SIXEL.
func paletteRGB(index int) (red, green, blue int) {
	level := func(value int) int { return value * 100 / (sixelLevels - 1) }
	red = level(index / (sixelLevels * sixelLevels))
	green = level((index / sixelLevels) % sixelLevels)
	blue = level(index % sixelLevels)
	return red, green, blue
}
