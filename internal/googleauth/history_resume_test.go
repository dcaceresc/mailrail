package googleauth

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	"mailrail/internal/google"
)

// Un recorrido cortado debe dejar la marca de historial para que la próxima
// ejecución no vuelva a listar toda la bandeja.
func TestInterruptedFullSyncLeavesHistoryMarkForNextRun(t *testing.T) {
	ring := &profileTestKeyring{map[string]string{profile: `{"access_token":"saved-access","refresh_token":"saved-refresh","expiry":"2099-01-01T00:00:00Z"}`}}
	listed, histories := 0, 0
	failPage := true
	svc := Service{Store: ring, transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/gmail/v1/users/me/profile":
			return response(200, `{"emailAddress":"cut@example.invalid","historyId":"500"}`), nil
		case "/gmail/v1/users/me/messages":
			listed++
			if r.URL.Query().Get("pageToken") == "" {
				return response(200, `{"messages":[{"id":"kept"}],"nextPageToken":"p2"}`), nil
			}
			if failPage {
				return response(500, `{}`), nil
			}
			return response(200, `{"messages":[]}`), nil
		case "/gmail/v1/users/me/history":
			histories++
			if got := r.URL.Query().Get("startHistoryId"); got != "500" {
				t.Fatalf("history start = %q", got)
			}
			return response(200, `{"historyId":"560","history":[]}`), nil
		}
		id := r.URL.Path[len("/gmail/v1/users/me/messages/"):]
		if r.URL.Query().Get("format") == "metadata" {
			return response(200, fmt.Sprintf(`{"id":%q,"payload":{"headers":[{"name":"Subject","value":"Saved"}]}}`, id)), nil
		}
		return response(200, fmt.Sprintf(`{"id":%q,"payload":{"mimeType":"text/plain","body":{"data":"Ym9keQ"}}}`, id)), nil
	})}
	root := filepath.Join(t.TempDir(), "profile")
	open := func() *CachedDesktopSession {
		session, err := svc.FromDesktopJSON([]byte(desktop))
		if err != nil {
			t.Fatal(err)
		}
		return session.WithMailProfile(root)
	}
	if err := open().WalkInbox(context.Background(), func(google.InboxUpdate) bool { return true }); err == nil {
		t.Fatal("interrupted walk did not report its failure")
	}
	afterFirst := listed
	if afterFirst < 2 {
		t.Fatalf("first run listed %d pages", listed)
	}
	failPage = false
	if err := open().WalkInbox(context.Background(), func(google.InboxUpdate) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if histories != 1 || listed != afterFirst {
		t.Fatalf("second run relisted the inbox: histories=%d listed=%d", histories, listed)
	}
}
