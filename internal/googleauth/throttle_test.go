package googleauth

import (
	"context"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"

	"mailrail/internal/google"
)

func TestWalkInboxRetriesTransientProviderFailures(t *testing.T) {
	ring := &profileTestKeyring{map[string]string{profile: `{"access_token":"saved-access","refresh_token":"saved-refresh","expiry":"2099-01-01T00:00:00Z"}`}}
	var lists, metadata atomic.Int32
	svc := Service{Store: ring, transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/gmail/v1/users/me/profile":
			return response(200, `{"emailAddress":"retry@example.invalid"}`), nil
		case "/gmail/v1/users/me/messages":
			if lists.Add(1) == 1 {
				return response(429, `{"error":"rate"}`), nil
			}
			return response(200, `{"messages":[{"id":"kept"}]}`), nil
		case "/gmail/v1/users/me/messages/kept":
			if r.URL.Query().Get("format") == "full" {
				return response(200, `{"id":"kept","payload":{"mimeType":"text/plain","body":{"data":"a2VwdA"}}}`), nil
			}
			if metadata.Add(1) == 1 {
				return response(503, `{}`), nil
			}
			return response(200, `{"id":"kept","payload":{"headers":[{"name":"Subject","value":"Recovered"}]}}`), nil
		}
		t.Fatalf("unexpected request %s", r.URL)
		return nil, nil
	})}
	session, err := svc.FromDesktopJSON([]byte(desktop))
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	err = session.WithMailProfile(filepath.Join(t.TempDir(), "profile")).WalkInbox(context.Background(), func(update google.InboxUpdate) bool {
		if update.Replace {
			subjects = subjects[:0]
			for _, m := range update.Headers {
				subjects = append(subjects, m.Subject)
			}
		}
		return true
	})
	if err != nil || len(subjects) != 1 || subjects[0] != "Recovered" || lists.Load() != 2 || metadata.Load() != 2 {
		t.Fatalf("subjects=%v lists=%d metadata=%d err=%v", subjects, lists.Load(), metadata.Load(), err)
	}
}
