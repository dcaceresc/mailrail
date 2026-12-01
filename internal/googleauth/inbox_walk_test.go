package googleauth

import (
	"context"
	"net/http"
	"reflect"
	"testing"

	"mailrail/internal/google"
)

func TestWalkInboxStreamsPagesAndAccount(t *testing.T) {
	store := &memoryStore{id: profile, value: `{"access_token":"saved-access","refresh_token":"saved-refresh","expiry":"2099-01-01T00:00:00Z"}`}
	before := store.value
	var actions []string
	svc := Service{Store: store, transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer saved-access" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
		}
		switch r.URL.Path {
		case "/gmail/v1/users/me/profile":
			actions = append(actions, "account")
			return response(200, `{"emailAddress":"ana@example.invalid","messagesTotal":90}`), nil
		case "/gmail/v1/users/me/messages":
			token := r.URL.Query().Get("pageToken")
			actions = append(actions, "page:"+token)
			if r.URL.Query().Get("labelIds") != "INBOX" {
				t.Fatal("requested non-inbox mail")
			}
			if token == "" {
				return response(200, `{"messages":[{"id":"first"}],"nextPageToken":"next"}`), nil
			}
			if token == "next" {
				return response(200, `{"messages":[{"id":"second"}]}`), nil
			}
			t.Fatalf("unexpected token: %s", token)
		case "/gmail/v1/users/me/messages/first":
			actions = append(actions, "headers:first")
			return response(200, `{"id":"first","payload":{"headers":[{"name":"Subject","value":"First"}]}}`), nil
		case "/gmail/v1/users/me/messages/second":
			actions = append(actions, "headers:second")
			return response(200, `{"id":"second","payload":{"headers":[{"name":"Subject","value":"Second"}]}}`), nil
		}
		t.Fatalf("unexpected request: %s", r.URL)
		return nil, nil
	})}
	session, err := svc.FromDesktopJSON([]byte(desktop))
	if err != nil {
		t.Fatal(err)
	}
	var account string
	var ids []string
	err = session.WalkInbox(context.Background(), func(update google.InboxUpdate) bool {
		if update.Account != "" {
			account = update.Account
		}
		if len(update.Headers) > 0 {
			if len(update.Headers) != 1 {
				t.Fatal("pages batched instead of streamed")
			}
			ids = append(ids, update.Headers[0].ID)
			actions = append(actions, "yield:"+ids[len(ids)-1])
		}
		return true
	})
	want := []string{"account", "page:", "headers:first", "yield:first", "page:next", "headers:second", "yield:second"}
	if err != nil || account != "ana@example.invalid" || !reflect.DeepEqual(ids, []string{"first", "second"}) || !reflect.DeepEqual(actions, want) || store.sets != 0 || store.value != before {
		t.Fatalf("account=%s ids=%v actions=%v err=%v writes=%d", account, ids, actions, err, store.sets)
	}
}
