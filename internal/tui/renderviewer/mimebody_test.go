package renderviewer

import (
	"strings"
	"testing"
)

func TestMessageBodyDecodesAQuotedPrintableTextMessage(t *testing.T) {
	raw := strings.Join([]string{
		"From: sender@example.invalid",
		"Subject: Aviso",
		"Content-Type: text/plain; charset=\"utf-8\"",
		"Content-Transfer-Encoding: quoted-printable",
		"",
		"maquetaci=C3=B3n con acentos: acci=C3=B3n",
		"",
	}, "\r\n")
	body, _ := messageBodyString("mensaje.eml", []byte(raw))
	if strings.Contains(body, "Content-Type:") || strings.Contains(body, "Subject:") {
		t.Fatalf("headers survived the fallback: %q", body)
	}
	if !strings.Contains(body, "maquetación con acentos: acción") {
		t.Fatalf("quoted-printable was not decoded: %q", body)
	}
}

func TestMessageBodyPrefersTheTextPartOfAMultipartMessage(t *testing.T) {
	raw := strings.Join([]string{
		"From: sender@example.invalid",
		"MIME-Version: 1.0",
		`Content-Type: multipart/alternative; boundary="b1"`,
		"",
		"--b1",
		"Content-Type: text/html; charset=\"utf-8\"",
		"",
		"<p>version html</p>",
		"--b1",
		"Content-Type: text/plain; charset=\"utf-8\"",
		"",
		"version texto",
		"--b1--",
		"",
	}, "\r\n")
	body, _ := messageBodyString("mensaje.eml", []byte(raw))
	if strings.Contains(body, "version html") {
		t.Fatalf("the HTML part won over the text part: %q", body)
	}
	if !strings.Contains(body, "version texto") {
		t.Fatalf("the text part was not selected: %q", body)
	}
}

func TestMessageBodyFindsTheHTMLPartAndDecodesBase64(t *testing.T) {
	payload := "PGh0bWw+PGJvZHk+PGgxPkF2aXNvPC9oMT48L2JvZHk+PC9odG1sPg==" // <html><body><h1>Aviso</h1></body></html>
	raw := strings.Join([]string{
		"From: sender@example.invalid",
		"MIME-Version: 1.0",
		`Content-Type: multipart/related; boundary="b2"`,
		"",
		"--b2",
		"Content-Type: text/html; charset=\"utf-8\"",
		"Content-Transfer-Encoding: base64",
		"",
		payload,
		"--b2",
		"Content-Type: image/png",
		"Content-Transfer-Encoding: base64",
		"",
		"iVBORw0KGgo=",
		"--b2--",
		"",
	}, "\r\n")
	body, _ := messageBodyString("mensaje.eml", []byte(raw))
	if !strings.Contains(body, "<h1>Aviso</h1>") {
		t.Fatalf("the HTML part was not decoded: %q", body)
	}
}

func TestMessageBodyReturnsHTMLFixturesUntouched(t *testing.T) {
	raw := []byte(`<p>Aviso</p>`)
	if got, markup := messageBodyString("fixture.html", raw); got != string(raw) || !markup {
		t.Fatalf("an HTML fixture was rewritten: %q", got)
	}
}

func TestMessageBodyFallsBackToTheBodyWhenTheMessageIsBroken(t *testing.T) {
	raw := []byte("esto no es una cabecera\r\n\r\nCuerpo del mensaje")
	body, _ := messageBodyString("roto.eml", raw)
	if !strings.Contains(body, "Cuerpo del mensaje") {
		t.Fatalf("the body was lost: %q", body)
	}
}

func TestMessageBodyDoesNotExpandBeyondItsLimit(t *testing.T) {
	raw := strings.Join([]string{
		"Content-Type: text/plain; charset=\"utf-8\"",
		"",
		strings.Repeat("a", 2*maxFallbackBody),
	}, "\r\n")
	if body, _ := messageBody("grande.eml", []byte(raw)); len(body) > maxFallbackBody {
		t.Fatalf("fallback body is %d bytes, limit is %d", len(body), maxFallbackBody)
	}
}

func TestMessageBodyReadsLatin1WithoutInventingText(t *testing.T) {
	raw := []byte("Content-Type: text/plain; charset=\"iso-8859-1\"\r\n\r\nacci\xf3n")
	body, _ := messageBodyString("latin1.eml", raw)
	if !strings.Contains(body, "acción") {
		t.Fatalf("latin-1 was not converted: %q", body)
	}
}

func TestMessageBodyKeepsTheLineBreaksOfATextMessage(t *testing.T) {
	raw := "Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nlinea uno\r\nlinea dos\r\n"
	body, _ := messageBodyString("mensaje.eml", []byte(raw))
	if !strings.Contains(body, "linea uno") || !strings.Contains(body, "linea dos") {
		t.Fatalf("text lost: %q", body)
	}
	if strings.Count(body, "\n") < 1 {
		t.Fatalf("line breaks were lost: %q", body)
	}
}

// messageBodyString adapta el resultado de dos valores a un cuerpo de texto.
func messageBodyString(path string, raw []byte) (string, bool) {
	body, markup := messageBody(path, raw)
	return string(body), markup
}
