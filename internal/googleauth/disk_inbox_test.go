package googleauth

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"mailrail/internal/credentials"
	"mailrail/internal/google"
)

type profileTestKeyring struct{ records map[string]string }

func (k *profileTestKeyring) Get(id string) (string, error) {
	if s, ok := k.records[id]; ok {
		return s, nil
	}
	return "", credentials.ErrNotFound
}
func (k *profileTestKeyring) Set(id, value string) error { k.records[id] = value; return nil }
func (k *profileTestKeyring) Delete(id string) error     { delete(k.records, id); return nil }

func TestDiskInboxRestoresAndDownloadsOnlyMissingMessages(t *testing.T) {
	token := `{"access_token":"saved-access","refresh_token":"saved-refresh","expiry":"2099-01-01T00:00:00Z","token_type":"Bearer"}`
	bookKey := profile + ":accounts"
	keyring := &profileTestKeyring{map[string]string{bookKey: `{"sessions":{"workspace@example.invalid":` + token + `},"selected":"workspace@example.invalid"}`}}
	tokenBefore := keyring.records[bookKey]
	counts := map[string]int{}
	idList := `{"messages":[{"id":"old"}]}`
	account := "workspace@example.invalid"
	listCode := 200
	svc := Service{Store: keyring, transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer saved-access" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
		}
		endpoint := r.URL.Path
		switch endpoint {
		case "/gmail/v1/users/me/profile":
			counts["profile"]++
			return response(200, fmt.Sprintf(`{"emailAddress":%q}`, account)), nil
		case "/gmail/v1/users/me/messages":
			counts["list"]++
			return response(listCode, idList), nil
		}
		id := strings.TrimPrefix(endpoint, "/gmail/v1/users/me/messages/")
		if id != "old" && id != "new" {
			t.Fatalf("unexpected path: %s", endpoint)
		}
		format := r.URL.Query().Get("format")
		counts[format+":"+id]++
		switch format {
		case "metadata":
			return response(200, fmt.Sprintf(`{"id":%q,"payload":{"headers":[{"name":"Subject","value":%q}]}}`, id, "Subject "+id)), nil
		case "full":
			return response(200, fmt.Sprintf(`{"id":%q,"payload":{"mimeType":"text/plain","body":{"data":%q}}}`, id, base64.RawURLEncoding.EncodeToString([]byte("Body "+id)))), nil
		default:
			t.Fatalf("unexpected format %q", format)
			return nil, nil
		}
	})}
	root := filepath.Join(t.TempDir(), "profile")
	fresh := func() *CachedDesktopSession {
		s, err := svc.FromDesktopJSON([]byte(desktop))
		if err != nil {
			t.Fatal(err)
		}
		return s.WithMailProfile(root)
	}
	ctx := context.Background()
	first := fresh()
	if err := first.WalkInbox(ctx, func(google.InboxUpdate) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if counts["metadata:old"] != 1 || counts["full:old"] != 1 {
		t.Fatalf("first sync did not fetch original once: %v", counts)
	}
	idList = `{"messages":[{"id":"new"},{"id":"old"}]}`
	reopened := fresh()
	var snapshots [][]string
	if err := reopened.WalkInbox(ctx, func(update google.InboxUpdate) bool {
		if update.Replace {
			var ids []string
			for _, m := range update.Headers {
				ids = append(ids, m.ID)
			}
			snapshots = append(snapshots, ids)
		}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(snapshots); got != "[[old] [new old]]" {
		t.Fatalf("unexpected restored and final snapshots: %s", got)
	}
	msg, err := reopened.ReadFormattedMessage(ctx, "old")
	if err != nil || msg.Text != "Body old" {
		t.Fatalf("cached preview failed: %v", err)
	}
	if counts["metadata:old"] != 1 || counts["full:old"] != 1 || counts["metadata:new"] != 1 || counts["full:new"] != 1 || counts["list"] != 2 || keyring.records[bookKey] != tokenBefore {
		t.Fatalf("unexpected network or OAuth mutations: %v", counts)
	}
	listCode = 503
	var onFailure int
	if err := fresh().WalkInbox(ctx, func(update google.InboxUpdate) bool { onFailure += len(update.Headers); return true }); err == nil || onFailure != 2 {
		t.Fatalf("failed list lost restored mail: n=%d err=%v", onFailure, err)
	}
	account = "another-account@example.invalid"
	var wrongCount int
	if err := fresh().WalkInbox(ctx, func(update google.InboxUpdate) bool { wrongCount += len(update.Headers); return true }); err == nil || wrongCount != 0 {
		t.Fatalf("second account received prior headers: n=%d err=%v", wrongCount, err)
	}
}
