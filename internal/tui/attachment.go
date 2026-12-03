package tui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
)

// terminalText keeps provider data on one line and excludes terminal and bidi controls.
func terminalText(value string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, value)
}

func (m *model) fit(line string) string {
	if m.width == 0 {
		return line
	}
	return lipgloss.NewStyle().MaxWidth(m.width).Render(line)
}

func (m *model) View() string {
	// El visor a pantalla completa reemplaza por completo la vista de la
	// bandeja: su documento, su línea de estado y su ayuda.
	if m.viewer != nil {
		// Con escritor del terminal, el visor escribe sus frames y sus gráficos
		// por su cuenta: una vista vacía deja al renderizador de Bubble Tea sin
		// texto que repinte encima de los gráficos (la biblioteca pinta un solo
		// espacio la primera vez y no vuelve a escribir), y al cerrar el visor
		// la bandeja se repinta entera porque ya no coincide con ese espacio.
		// Sin escritor —las pruebas— la vista es el propio visor.
		if m.stdout != nil {
			return ""
		}
		return m.viewer.View()
	}
	if m.helpOpen {
		return strings.TrimSuffix(m.helpView(), "\n")
	}
	// Bubble Tea cuenta el último renglón vacío y recorta desde arriba si desborda.
	return strings.TrimSuffix(m.workspaceView(), "\n")
}

func (m *model) workspaceView() string {
	if m.screen == inbox || m.screen == detail || m.screen == connecting && m.startupRestore {
		return m.inboxView()
	}
	if m.screen == connecting && m.authorizationURL != "" {
		return m.authorizationView()
	}
	return m.connectWorkspaceView()
}
