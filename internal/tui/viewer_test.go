package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/google"
	"mailrail/internal/tui"
)

// viewerInbox prepara la bandeja con dos mensajes HTML cargados en la vista
// previa y deja el cursor en el segundo, como quien ya leyó su correo.
func viewerInbox(t *testing.T, read func(id string) (google.FormattedMessage, error)) tea.Model {
	t.Helper()
	s := formattedSession{fakeSession: fakeSession{inbox: func(context.Context) ([]google.InboxMessage, error) {
		return []google.InboxMessage{{ID: "alpha"}, {ID: "beta"}}, nil
	}, metadata: func(_ context.Context, id string) (google.MessageMetadata, error) {
		return google.MessageMetadata{Subject: "Subject for " + id, From: "Team <team@example.invalid>"}, nil
	}}, read: read}
	m := selectSaved(t, tui.New(context.Background(), s))
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m, cmd := press(m, tea.KeyEnter)
	m, cmd = m.Update(cmd())
	if cmd == nil {
		t.Fatal("opening the inbox did not start the first preview")
	}
	m = deliver(t, m, cmd)
	m, cmd = press(m, tea.KeyDown)
	if cmd == nil {
		t.Fatal("selecting the second message did not start its preview")
	}
	return deliver(t, m, cmd)
}

// rendererStub crea en dir un archivo que la plataforma acepta como ejecutable y
// devuelve su ruta. No es un renderizador de verdad: sirve para que el orden de
// búsqueda lo elija y el visor falle después al arrancarlo, que es el respaldo de
// texto plano, sin depender de un renderizador instalado.
func rendererStub(t *testing.T, dir string) string {
	t.Helper()
	name := "mailrail-renderer"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("not a real renderer binary\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpenKeyShowsTheHTMLViewerFullScreenAndEscReturnsToTheSameMessage(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	t.Setenv("MAILRAIL_RENDERER", rendererStub(t, temp))
	m := viewerInbox(t, func(id string) (google.FormattedMessage, error) {
		return google.FormattedMessage{HTML: "<p>Body for " + id + "</p>"}, nil
	})
	checkView(t, m, []string{"Body for beta"}, nil)

	m, cmd := typeText(m, "o")
	if cmd == nil {
		t.Fatal("o did not open the viewer")
	}
	checkView(t, m, []string{"Loading message.html"}, []string{"Subject for beta", "▸ Inbox"})
	m = deliver(t, m, cmd)
	// Sin binario utilizable el visor cae al texto plano y lo dice en su línea
	// de estado; la bandeja ya no se ve a pantalla completa.
	checkView(t, m, []string{"plain text (Go)", "Body for beta"}, []string{"Subject for beta", "▸ Inbox"})

	m, cmd = press(m, tea.KeyEsc)
	if cmd == nil {
		t.Fatal("Esc did not close the viewer")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m, next := m.Update(runCmd(t, ctx, cmd))
	if next != nil {
		t.Fatal("closing the viewer issued a follow-up command")
	}
	checkView(t, m, []string{"Subject for beta", "Body for beta"}, []string{"plain text (Go)", "Loading message.html", "Body for alpha"})
	if leftovers, _ := filepath.Glob(filepath.Join(temp, "mailrail-viewer-*")); len(leftovers) != 0 {
		t.Fatalf("the viewer left temporary documents behind: %v", leftovers)
	}
}

func TestOpenKeyDoesNothingForAPlainTextMessage(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	t.Setenv("MAILRAIL_RENDERER", rendererStub(t, temp))
	s := bodySession{fakeSession: fakeSession{inbox: func(context.Context) ([]google.InboxMessage, error) {
		return []google.InboxMessage{{ID: "plain"}}, nil
	}}, read: func(string) (string, error) { return "Plain text body\nSecond line", nil }}
	m := selectSaved(t, tui.New(context.Background(), s))
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m, cmd := press(m, tea.KeyEnter)
	m, cmd = m.Update(cmd())
	m, cmd = press(m, tea.KeyEnter)
	if cmd == nil {
		t.Fatal("opening the message did not load its body")
	}
	m = deliver(t, m, cmd)
	checkView(t, m, []string{"Plain text body"}, nil)

	m, cmd = typeText(m, "o")
	if cmd != nil {
		t.Fatal("o opened the viewer for a plain-text message")
	}
	// La bandeja sigue en pantalla y la línea de estado dice por qué no hubo
	// visor; el mensaje no se sustituye por el visor a pantalla completa.
	checkView(t, m, []string{"Subject: plain", "Plain text body", "needs a message with an HTML body"}, []string{"plain text (Go)", "Loading message.html"})
	if leftovers, _ := filepath.Glob(filepath.Join(temp, "mailrail-viewer-*")); len(leftovers) != 0 {
		t.Fatalf("o left temporary documents behind: %v", leftovers)
	}
}

func TestOpenKeyWithoutRendererSaysHowToBuildIt(t *testing.T) {
	t.Setenv("MAILRAIL_RENDERER", "")
	m := viewerInbox(t, func(id string) (google.FormattedMessage, error) {
		return google.FormattedMessage{HTML: "<p>Body for " + id + "</p>"}, nil
	})
	// La fila de estado se recorta al ancho del terminal: el mensaje se mide en
	// un ancho estrecho a propósito, para que quepa la parte accionable.
	m, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	before := m.View()
	m, cmd := typeText(m, "o")
	if cmd != nil {
		t.Fatal("o opened the viewer without a renderer binary")
	}
	// Sin binario en ninguna de las rutas del orden documentado la línea de
	// estado dice cómo conseguirlo, no solo que falta: la orden de compilación
	// exacta y la variable que apunta al binario ya compilado.
	checkView(t, m, []string{
		"cargo build --release in mailrail-renderer-poc",
		"MAILRAIL_RENDERER",
	}, []string{"Loading message.html", "plain text (Go)", "needs the renderer binary in"})
	if m.View() == before {
		t.Fatal("the status line did not say why the viewer stayed closed")
	}
}
