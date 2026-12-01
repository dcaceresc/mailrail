package googleauth

import (
	"context"
	"net/http"
	"testing"
)

// La sesión única anterior debe migrarse para que su cuenta también aparezca.
func TestLegacySessionIsAdoptedIntoTheAccountList(t *testing.T) {
	legacy := `{"access_token":"legacy-access","refresh_token":"legacy-refresh","expiry":"2099-01-01T00:00:00Z","token_type":"Bearer"}`
	ring := &profileTestKeyring{map[string]string{profile: legacy}}
	svc := Service{Store: ring, transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/gmail/v1/users/me/profile" {
			t.Fatalf("unexpected request %s", r.URL)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer legacy-access" {
			t.Fatalf("legacy token not used: %q", got)
		}
		return response(200, `{"emailAddress":"older@example.invalid","historyId":"900"}`), nil
	})}
	session, err := svc.FromDesktopJSON([]byte(desktop))
	if err != nil {
		t.Fatal(err)
	}
	session.adoptLegacy(context.Background())
	accounts := svc.savedAccounts(session.config)
	if len(accounts) != 1 || accounts[0] != "older@example.invalid" {
		t.Fatalf("accounts = %v", accounts)
	}
	if _, err := ring.Get(profileKey(session.config)); err == nil {
		t.Fatal("legacy session was not removed after adoption")
	}
	token, err := svc.tokenFor(session.config, "")
	if err != nil || token.AccessToken != "legacy-access" {
		t.Fatalf("adopted token = %+v err=%v", token, err)
	}
}
