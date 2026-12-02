package renderclient

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"strings"
	"testing"
)

// imagesClient arranca el renderizador falso y carga su documento, porque
// get_images necesita el viewport que recordó load_document.
func imagesClient(t *testing.T, mode string) *Client {
	t.Helper()
	client, _ := fakeClient(t, mode)
	if _, err := client.LoadDocument(context.Background(), "fixtures/fake.html", Viewport{Width: 200, Height: 100}, 0); err != nil {
		t.Fatalf("load_document: %v", err)
	}
	return client
}

// TestGetImagesWithoutSelectionCarriesNoBytes fija la compatibilidad: un
// llamador que no pide bytes recibe las mismas cajas y ningún payload.
func TestGetImagesWithoutSelectionCarriesNoBytes(t *testing.T) {
	client := imagesClient(t, "")
	images, err := client.GetImages(context.Background(), 7)
	if err != nil {
		t.Fatalf("get_images: %v", err)
	}
	if len(images) != 2 {
		t.Fatalf("images = %d, want the two of the fake document", len(images))
	}
	for index, image := range images {
		if image.Data != nil || len(image.Payload) != 0 {
			t.Fatalf("image %d carried bytes without being asked: %+v", index, image.Data)
		}
	}
}

// TestGetImagesWithBytesReturnsTheValidatedPayload comprueba que los bytes
// viajan, se emparejan con su caja y pasan las comprobaciones del cliente.
func TestGetImagesWithBytesReturnsTheValidatedPayload(t *testing.T) {
	client := imagesClient(t, "")
	images, err := client.GetImagesWithBytes(context.Background(), 7, ImageBytesOptions{Scope: ImageBytesViewport})
	if err != nil {
		t.Fatalf("get_images with bytes: %v", err)
	}
	if len(images) != 2 {
		t.Fatalf("images = %d, want two boxes", len(images))
	}
	served := images[0]
	if served.Data == nil {
		t.Fatalf("the available image carried no data: %+v", served)
	}
	if served.Data.Encoding != "binary-frame" || served.Data.MediaType != "image/png" {
		t.Fatalf("data = %+v", served.Data)
	}
	if len(served.Payload) == 0 || served.Data.Bytes != len(served.Payload) {
		t.Fatalf("declared %d bytes, payload is %d", served.Data.Bytes, len(served.Payload))
	}
	if served.Data.Width != 8 || served.Data.Height != 4 {
		t.Fatalf("declared %dx%d, want the 8x4 the fake painted", served.Data.Width, served.Data.Height)
	}
	decoded, err := png.Decode(bytes.NewReader(served.Payload))
	if err != nil {
		t.Fatalf("the payload is not a PNG: %v", err)
	}
	if decoded.Bounds().Dx() != 8 || decoded.Bounds().Dy() != 4 {
		t.Fatalf("decoded %v, want 8x4", decoded.Bounds())
	}
	// La imagen bloqueada conserva su caja y no inventa píxeles.
	if images[1].Data != nil || len(images[1].Payload) != 0 {
		t.Fatalf("a blocked image carried bytes: %+v", images[1].Data)
	}
}

// TestGetImagesRefusesACorruptedPayload nombra cada mentira que el cliente no
// puede aceptar: una firma que no es la que dice, un tamaño declarado distinto
// del payload, una cabecera que contradice las dimensiones declaradas, un tipo
// que no es el de los bytes, un digest que no corresponde, un frame huérfano, un
// índice inexistente y un payload vacío.
func TestGetImagesRefusesACorruptedPayload(t *testing.T) {
	cases := []struct {
		mode string
		want string
	}{
		{"image_bad_signature", "signature"},
		{"image_bad_declared_bytes", "declared"},
		{"image_bad_header", "header"},
		{"image_bad_media", "payload is image/png"},
		{"image_bad_digest", "digest"},
		{"image_orphan_frame", "belongs to no image"},
		{"image_bad_frame", "binary frame"},
		{"image_empty_payload", "empty payload"},
	}
	for _, test := range cases {
		t.Run(test.mode, func(t *testing.T) {
			client := imagesClient(t, test.mode)
			images, err := client.GetImagesWithBytes(context.Background(), 7, ImageBytesOptions{Scope: ImageBytesViewport})
			if err == nil {
				t.Fatalf("a corrupted payload was accepted: %+v", images)
			}
			var protocol *ProtocolError
			if !errors.As(err, &protocol) || protocol.Code != "malformed_response" {
				t.Fatalf("error = %v, want a malformed_response protocol error", err)
			}
			if !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %q, want it to mention %q", err, test.want)
			}
		})
	}
}

// TestGetImagesRejectsAnUnknownSelection evita que una selección inválida llegue
// al renderizador y se convierta en una respuesta que nadie sabe interpretar.
func TestGetImagesRejectsAnUnknownSelection(t *testing.T) {
	client := imagesClient(t, "")
	_, err := client.GetImagesWithBytes(context.Background(), 7, ImageBytesOptions{Scope: ImageBytesScope("everything")})
	if err == nil || !strings.Contains(err.Error(), "cannot select") {
		t.Fatalf("error = %v, want the unknown selection refused", err)
	}
}

// TestGetImagesAppliesTheConfiguredByteCap comprueba que el techo del cliente no
// depende solo del del renderizador.
func TestGetImagesAppliesTheConfiguredByteCap(t *testing.T) {
	client := imagesClient(t, "")
	_, err := client.GetImagesWithBytes(context.Background(), 7, ImageBytesOptions{
		Scope:         ImageBytesViewport,
		MaxImageBytes: 16,
	})
	if err == nil || !strings.Contains(err.Error(), "over the 16 limit") {
		t.Fatalf("error = %v, want the payload refused by the 16-byte cap", err)
	}
}
