package googleauth

import (
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func tokenExpiry() time.Time { return time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC) }

func TestSavedAccountsAreIsolatedAndSelectable(t *testing.T) {
	store := &profileTestKeyring{map[string]string{}}
	svc := Service{Store: store}
	cfg := &oauth2.Config{ClientID: "test.apps.googleusercontent.com"}
	ana := &oauth2.Token{AccessToken: "access-ana", RefreshToken: "refresh-ana", Expiry: tokenExpiry()}
	bruno := &oauth2.Token{AccessToken: "access-bruno", RefreshToken: "refresh-bruno", Expiry: tokenExpiry()}
	if err := svc.saveAccount(cfg, "Ana@Example.invalid", ana); err != nil {
		t.Fatal(err)
	}
	if err := svc.saveAccount(cfg, "bruno@example.invalid", bruno); err != nil {
		t.Fatal(err)
	}
	got := svc.savedAccounts(cfg)
	if len(got) != 2 || got[0] != "ana@example.invalid" || got[1] != "bruno@example.invalid" {
		t.Fatalf("accounts = %v", got)
	}
	token, err := svc.tokenFor(cfg, "")
	if err != nil || token.AccessToken != "access-bruno" {
		t.Fatalf("selected token = %+v err=%v", token, err)
	}
	if err := svc.selectAccount(cfg, "ana@example.invalid"); err != nil {
		t.Fatal(err)
	}
	if token, err = svc.tokenFor(cfg, ""); err != nil || token.AccessToken != "access-ana" {
		t.Fatalf("after select token = %+v err=%v", token, err)
	}
	if err := svc.selectAccount(cfg, "unknown@example.invalid"); err == nil {
		t.Fatal("unknown account was selected")
	}
	if err := svc.removeAccount(cfg, "ana@example.invalid"); err != nil {
		t.Fatal(err)
	}
	if remaining := svc.savedAccounts(cfg); len(remaining) != 1 || remaining[0] != "bruno@example.invalid" {
		t.Fatalf("after removal = %v", remaining)
	}
	if token, err = svc.tokenFor(cfg, ""); err != nil || token.AccessToken != "access-bruno" {
		t.Fatalf("fallback selection = %+v err=%v", token, err)
	}
}

func TestLegacySingleSessionStillReadsAndMigrates(t *testing.T) {
	store := &profileTestKeyring{map[string]string{profile: `{"access_token":"legacy-access","refresh_token":"legacy-refresh","expiry":"2099-01-01T00:00:00Z","token_type":"Bearer"}`}}
	svc := Service{Store: store}
	cfg := &oauth2.Config{ClientID: "test.apps.googleusercontent.com"}
	token, err := svc.tokenFor(cfg, "")
	if err != nil || token.AccessToken != "legacy-access" {
		t.Fatalf("legacy token = %+v err=%v", token, err)
	}
	if accounts := svc.savedAccounts(cfg); len(accounts) != 0 {
		t.Fatalf("legacy session listed without an address: %v", accounts)
	}
}
