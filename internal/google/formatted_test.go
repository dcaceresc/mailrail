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

func TestReadFormattedMessagePreservesAlternatives(t *testing.T) {
	encode := base64.RawURLEncoding.EncodeToString
	calls := 0
	r := NewReader(bodyTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodGet || req.URL.Host != "gmail.googleapis.com" || req.URL.Path != "/gmail/v1/users/me/messages/m1" || req.URL.Query().Get("format") != "full" {
			t.Fatalf("unexpected request %s %s", req.Method, req.URL)
		}
		payload := fmt.Sprintf(`{"id":"m1","payload":{"mimeType":"multipart/alternative","parts":[{"mimeType":"text/plain","body":{"data":%q}},{"mimeType":"text/html","filename":"attached.htm","body":{"data":"YXR0YWNoZWQ"}},{"mimeType":"text/html","body":{"data":%q}}]}}`, encode([]byte("Plain")), encode([]byte(`<b style="color: red">Styled</b>`)))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
	}))
	got, err := r.ReadFormattedMessage(context.Background(), "m1")
	if err != nil || calls != 1 || got != (FormattedMessage{Text: "Plain", HTML: `<b style="color: red">Styled</b>`}) {
		t.Fatalf("body=%+v err=%v calls=%d", got, err, calls)
	}
}
