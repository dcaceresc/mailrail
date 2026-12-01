package google

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type bodyTransport func(*http.Request) (*http.Response, error)

func (f bodyTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReadSelectedMessageBody(t *testing.T) {
	part := func(kind, content string) string {
		return fmt.Sprintf(`{"mimeType":%q,"body":{"data":%q}}`, kind, base64.RawURLEncoding.EncodeToString([]byte(content)))
	}
	plain := part("text/plain", "First line\nSecond line")
	html := part("text/html", `<p>First &amp; second</p><script>omit this</script><img src="https://example.invalid/pixel"><p>Hello <a href="https://example.invalid">team</a></p>`)
	for _, tc := range []struct{ name, payload, want string }{
		{"plain before HTML", `{"mimeType":"multipart/alternative","parts":[` + html + `,` + plain + `]}`, "First line\nSecond line"},
		{"HTML as plain text", html, "First & second\nHello team"},
		{"skip attachment", `{"mimeType":"text/plain","filename":"attached.txt","body":{"data":"aGVsbG8"}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			r := NewReader(bodyTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != "GET" || req.URL.Host != "gmail.googleapis.com" || req.URL.Path != "/gmail/v1/users/me/messages/sample" || req.URL.Query().Get("format") != "full" {
					t.Fatalf("unexpected request: %s %s", req.Method, req.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"sample","payload":` + tc.payload + `}`))}, nil
			}))
			got, err := r.MessageBody(context.Background(), "sample")
			if err != nil || got != tc.want || calls != 1 {
				t.Fatalf("body %q, err %v, calls %d; want %q", got, err, calls, tc.want)
			}
		})
	}
}
