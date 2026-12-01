package googleauth

import (
	"context"
	"net/url"
	"testing"
)

func TestInteractiveDesktopLoginLetsUserChooseAnotherAccount(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	called := false
	svc := Service{open: func(_ context.Context, raw string) error {
		called = true
		uri, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := uri.Query().Get("prompt"); got != "consent select_account" {
			t.Errorf("interactive prompt = %q", got)
		}
		if got := uri.Query().Get("scope"); got != gmailScope {
			t.Errorf("unexpected scope: %q", got)
		}
		cancel()
		return nil
	}}
	session, err := svc.FromDesktopJSON([]byte(desktop))
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Login(ctx, func(string) error { return nil }); err == nil || !called {
		t.Fatalf("account chooser was not opened and canceled: %v", err)
	}
}
