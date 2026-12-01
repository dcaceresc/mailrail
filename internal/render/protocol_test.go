package render

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const echoEngine = `read -r line; printf '{"width":4,"height":1,"capabilities":{"text":true},"text":[{"row":0,"col":0,"spans":[{"text":"ok"}]}]}\n'`

func TestClientRendersThroughASubprocess(t *testing.T) {
	client := &Client{Command: "sh", Args: []string{"-c", echoEngine}}
	defer client.Close()
	result, err := client.Render(context.Background(), Document{HTML: []byte("<p>hola</p>")}, Viewport{Cols: 4, Rows: 1})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if got := result.Canvas()[0]; got != "ok" {
		t.Fatalf("canvas = %q, want the engine output", got)
	}
	if !result.Capabilities.Text {
		t.Fatalf("capabilities lost: %+v", result.Capabilities)
	}
}

func TestClientSendsOneRequestAndEndsTheProcess(t *testing.T) {
	marker := t.TempDir() + "/request.json"
	script := `cat > ` + marker + `; printf '{"width":1,"height":1}\n'`
	client := &Client{Command: "sh", Args: []string{"-c", script}, RequestLogPath: marker}
	defer client.Close()
	if _, err := client.Render(context.Background(), Document{Name: "uno.eml", HTML: []byte("<p>hola</p>")}, Viewport{Cols: 1, Rows: 1}); err != nil {
		t.Fatalf("render: %v", err)
	}
	request, err := client.lastRequest()
	if err != nil {
		t.Fatalf("request log: %v", err)
	}
	if request.Document.Name != "uno.eml" || string(request.Document.HTML) != "<p>hola</p>" {
		t.Fatalf("document not forwarded: %+v", request.Document)
	}
	if request.Viewport != (Viewport{Cols: 1, Rows: 1}) {
		t.Fatalf("viewport not forwarded: %+v", request.Viewport)
	}
	if client.Running() {
		t.Fatal("engine process must not survive a render")
	}
}

func TestClientRejectsAMalformedOrOutOfBoundsAnswer(t *testing.T) {
	for name, script := range map[string]string{
		"garbage":   `printf 'not json\n'`,
		"empty":     `printf '\n'`,
		"oversized": `printf '{"width":99,"height":1}\n'`,
		"missing":   `printf '{"width":0,"height":0}\n'`,
	} {
		t.Run(name, func(t *testing.T) {
			client := &Client{Command: "sh", Args: []string{"-c", script}}
			defer client.Close()
			if _, err := client.Render(context.Background(), Document{}, Viewport{Cols: 4, Rows: 1}); err == nil {
				t.Fatal("malformed engine answer accepted")
			}
			if client.Running() {
				t.Fatal("engine process survived a failed render")
			}
		})
	}
}

func TestClientSurfacesAMissingEngineAndRespectsCancellation(t *testing.T) {
	missing := &Client{Command: "mailrail-no-such-engine"}
	if _, err := missing.Render(context.Background(), Document{}, Viewport{Cols: 1, Rows: 1}); err == nil {
		t.Fatal("a missing engine must not render")
	}
	slow := &Client{Command: "sh", Args: []string{"-c", `sleep 5; printf '{"width":1,"height":1}\n'`}}
	defer slow.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := slow.Render(ctx, Document{}, Viewport{Cols: 1, Rows: 1}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancellation not honoured: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("cancelled render kept running for %s", elapsed)
	}
}

func TestEngineResponseIsBounded(t *testing.T) {
	client := &Client{Command: "sh", Args: []string{"-c", `head -c 200000 /dev/zero | tr '\0' 'a'; echo`}}
	defer client.Close()
	_, err := client.Render(context.Background(), Document{}, Viewport{Cols: 1, Rows: 1})
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("oversized engine output accepted: %v", err)
	}
}

func TestDocumentResourcesTravelWithTheRequest(t *testing.T) {
	wire, err := json.Marshal(Request{
		Document: Document{Name: "uno.eml", HTML: []byte("<p>x</p>"), Resources: map[string][]byte{"cid:logo": []byte("png")}},
		Viewport: Viewport{Cols: 2, Rows: 1},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got Request
	if err := json.Unmarshal(wire, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if string(got.Document.Resources["cid:logo"]) != "png" {
		t.Fatalf("resources lost: %+v", got.Document.Resources)
	}
}

var _ = io.Discard
var _ = exec.Command
