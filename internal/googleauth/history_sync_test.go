package googleauth

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	"mailrail/internal/google"
)

func TestInboxHistoryAvoidsRelistingDownloadedMail(t *testing.T) {
	ring := &profileTestKeyring{map[string]string{profile: `{"access_token":"saved-access","refresh_token":"saved-refresh","expiry":"2099-01-01T00:00:00Z"}`}}
	listed, histories := 0, 0
	metadata, bodies := 0, 0
	failBody := true
	svc := Service{Store: ring, transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/gmail/v1/users/me/profile":
			history := "100"
			if histories > 0 {
				history = "140"
			}
			return response(200, fmt.Sprintf(`{"emailAddress":"incremental@example.invalid","historyId":%q}`, history)), nil
		case "/gmail/v1/users/me/messages":
			listed++
			return response(200, `{"messages":[{"id":"old"}]}`), nil
		case "/gmail/v1/users/me/history":
			histories++
			if got := r.URL.Query().Get("startHistoryId"); got != "100" {
				t.Fatalf("history start = %q", got)
			}
			if got := r.URL.Query().Get("labelId"); got != "INBOX" {
				t.Fatalf("history label = %q", got)
			}
			return response(200, `{"historyId":"140","history":[{"messagesAdded":[{"message":{"id":"new"}}]},{"messagesDeleted":[{"message":{"id":"gone"}}]}]}`), nil
		}
		id := r.URL.Path[len("/gmail/v1/users/me/messages/"):]
		switch r.URL.Query().Get("format") {
		case "metadata":
			metadata++
			return response(200, fmt.Sprintf(`{"id":%q,"payload":{"headers":[{"name":"Subject","value":%q}]}}`, id, "Subject "+id)), nil
		case "full":
			if failBody {
				return response(503, `{}`), nil
			}
			bodies++
			return response(200, fmt.Sprintf(`{"id":%q,"payload":{"mimeType":"text/plain","body":{"data":"Ym9keQ"}}}`, id)), nil
		}
		t.Fatalf("unexpected request %s?%s", r.URL.Path, r.URL.RawQuery)
		return nil, nil
	})}
	root := filepath.Join(t.TempDir(), "profile")
	open := func() *CachedDesktopSession {
		session, err := svc.FromDesktopJSON([]byte(desktop))
		if err != nil {
			t.Fatal(err)
		}
		return session.WithMailProfile(root)
	}
	walk := func(session *CachedDesktopSession) []string {
		var rows []string
		if err := session.WalkInbox(context.Background(), func(update google.InboxUpdate) bool {
			if update.Replace {
				rows = rows[:0]
				for _, m := range update.Headers {
					rows = append(rows, m.ID)
				}
			}
			return true
		}); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if rows := walk(open()); fmt.Sprint(rows) != "[old]" || listed != 1 || histories != 0 {
		t.Fatalf("first sync rows=%v listed=%d histories=%d", rows, listed, histories)
	}
	// Solo falta un cuerpo: se completa sin volver a listar la bandeja.
	failBody = false
	if missing := walk(open()); fmt.Sprint(missing) != "[new old]" || listed != 1 || histories != 1 {
		t.Fatalf("incremental rows=%v listed=%d histories=%d", missing, listed, histories)
	}
	if metadata != 2 || bodies != 2 {
		t.Fatalf("metadata gets=%d body gets=%d; only missing bodies are downloaded once each, without relisting", metadata, bodies)
	}
}
