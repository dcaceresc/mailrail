package renderclient

import (
	"context"
	"fmt"

	"mailrail/internal/render"
)

// PlainText es el respaldo cuando ningún renderizador puede servir el mensaje: el
// mismo motor integrado que usa Mailrail sin motor HTML. Mantiene el mensaje
// legible cuando falta el binario de Rust y nunca promete enlaces ni imágenes.
//
// El llamador pasa el HTML del documento, o el cuerpo de un mensaje cuyo marcado
// ya se redujo a texto. El viewport va en celdas de terminal, porque nada de este
// camino habla píxeles CSS.
func PlainText(html []byte, cols, rows int) ([]string, error) {
	viewport := render.Viewport{Cols: cols, Rows: rows}
	engine := &render.PlainText{}
	result, err := engine.Render(context.Background(), render.Document{Name: "fallback", HTML: html}, viewport)
	if err != nil {
		return nil, fmt.Errorf("renderclient: plain text fallback: %w", err)
	}
	if err := result.Validate(viewport); err != nil {
		return nil, fmt.Errorf("renderclient: plain text fallback: %w", err)
	}
	return result.Canvas(), nil
}
