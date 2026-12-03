package renderviewer

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"mailrail/internal/renderclient"
)

// SerialEngine hace seguro el cliente de un solo llamador desde los comandos de
// Bubble Tea, que corren en sus propias goroutines. Es el motor que la
// aplicación y la orden render-viewer comparten sobre un renderclient.Client.
type SerialEngine struct {
	mu     sync.Mutex
	client *renderclient.Client
}

// NewSerialEngine envuelve un cliente de render en un motor seguro para los
// comandos de Bubble Tea.
func NewSerialEngine(client *renderclient.Client) *SerialEngine {
	return &SerialEngine{client: client}
}

func (e *SerialEngine) Load(ctx context.Context, path string, viewport renderclient.Viewport, offsetY float64) (renderclient.Document, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.LoadDocument(ctx, path, viewport, offsetY)
}

func (e *SerialEngine) Layout(ctx context.Context, documentID uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Layout, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.GetLayout(ctx, documentID, viewport, offsetY)
}

func (e *SerialEngine) Scroll(ctx context.Context, documentID uint64, offsetY float64, viewport renderclient.Viewport) (renderclient.Summary, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.Scroll(ctx, documentID, offsetY, viewport)
}

func (e *SerialEngine) Resize(ctx context.Context, documentID uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Summary, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.Resize(ctx, documentID, viewport, offsetY)
}

func (e *SerialEngine) Render(ctx context.Context, documentID uint64, viewport renderclient.Viewport, offsetY float64) (renderclient.Render, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.Render(ctx, documentID, viewport, offsetY)
}

func (e *SerialEngine) Images(ctx context.Context, documentID uint64) ([]renderclient.Image, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.GetImagesWithBytes(ctx, documentID, renderclient.ImageBytesOptions{Scope: renderclient.ImageBytesViewport})
}

func (e *SerialEngine) HitTest(ctx context.Context, documentID uint64, x, y float64) (renderclient.Hit, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.HitTest(ctx, documentID, x, y)
}

// PID es el proceso renderizador vivo, para medir la memoria del árbol. Cero
// cuando la sesión aún no arrancó.
func (e *SerialEngine) PID() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.client.PID()
}

func (e *SerialEngine) Describe() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if pid := e.client.PID(); pid != 0 {
		return fmt.Sprintf("blitz · pid %d", pid)
	}
	return "blitz"
}

// Close pide al renderizador salir con un tope de espera y después cierra la
// sesión. Un renderizador que ya no responde no bloquea el cierre: se informa
// la indisponibilidad y se termina igual.
func (e *SerialEngine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := e.client.Shutdown(ctx)
	closeErr := e.client.Close()
	if err != nil && !errors.Is(err, renderclient.ErrUnavailable) {
		return err
	}
	return closeErr
}
