package googleauth

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	"mailrail/internal/google"
)

func TestDiskInboxCommitsBodiesBeforeInterruptedNextPage(t *testing.T) {
	keys := &profileTestKeyring{map[string]string{profile: `{"access_token":"saved-access","refresh_token":"saved-refresh","expiry":"2099-01-01T00:00:00Z"}`}}
	firstRun, cancel := context.WithCancel(context.Background())
	defer cancel()
	interrupted := false
	metadataGets, bodyGets := 0, 0
	svc := Service{Store: keys, transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/gmail/v1/users/me/profile":
			return response(200, `{"emailAddress":"restart@example.invalid"}`), nil
		case "/gmail/v1/users/me/messages":
			if r.URL.Query().Get("pageToken") == "later" {
				interrupted = true
				cancel()
				return nil, context.Canceled
			}
			if !interrupted {
				return response(200, `{"messages":[{"id":"saved"}],"nextPageToken":"later"}`), nil
			}
			return response(200, `{"messages":[{"id":"saved"}]}`), nil
		case "/gmail/v1/users/me/messages/saved":
			switch r.URL.Query().Get("format") {
			case "metadata":
				metadataGets++
				return response(200, `{"id":"saved","payload":{"headers":[{"name":"Subject","value":"Persisted"}]}}`), nil
			case "full":
				bodyGets++
				return response(200, `{"id":"saved","payload":{"mimeType":"text/plain","body":{"data":"c3luY2Vk"}}}`), nil
			}
		}
		t.Fatalf("unexpected request %s", r.URL)
		return nil, nil
	})}
	root := filepath.Join(t.TempDir(), "profile")
	open := func() *CachedDesktopSession {
		d, err := svc.FromDesktopJSON([]byte(desktop))
		if err != nil {
			t.Fatal(err)
		}
		return d.WithMailProfile(root)
	}
	if err := open().WalkInbox(firstRun, func(google.InboxUpdate) bool { return true }); !errors.Is(err, context.Canceled) {
		t.Fatalf("first walk did not stop at interruption: %v", err)
	}
	if metadataGets != 1 || bodyGets != 1 {
		t.Fatalf("canceled at page boundary without saving completed page: metadata=%d bodies=%d", metadataGets, bodyGets)
	}
	next := open()
	restored := 0
	if err := next.WalkInbox(context.Background(), func(update google.InboxUpdate) bool {
		if update.Account != "" && update.Replace {
			restored = len(update.Headers)
		}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	msg, err := next.ReadFormattedMessage(context.Background(), "saved")
	if err != nil || msg.Text != "synced" || restored != 1 || metadataGets != 1 || bodyGets != 1 {
		t.Fatalf("restart repeated content: restored=%d metadata=%d bodies=%d err=%v", restored, metadataGets, bodyGets, err)
	}
}
