package googleauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mailrail/internal/credentials"
)

type memoryStore struct {
	id, value                 string
	sets, deletes             int
	getErr, setErr, deleteErr error
}

func (s *memoryStore) Get(id string) (string, error) {
	if s.getErr != nil {
		return "", s.getErr
	}
	if id != s.id {
		return "", credentials.ErrNotFound
	}
	if s.value == "" {
		return "", credentials.ErrNotFound
	}
	return s.value, nil
}
func (s *memoryStore) Set(id, value string) error {
	s.sets++
	if s.setErr != nil {
		return s.setErr
	}
	s.id, s.value = id, value
	return nil
}
func (s *memoryStore) Delete(id string) error {
	s.deletes++
	if s.deleteErr != nil {
		return s.deleteErr
	}
	if id != s.id {
		return credentials.ErrNotFound
	}
	s.value = ""
	return nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func configFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "desktop.json")
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

const desktop = `{"installed":{"client_id":"test.apps.googleusercontent.com","client_secret":"synthetic-secret","auth_uri":"https://example.invalid/auth","token_uri":"https://example.invalid/token"}}`
const profile = "google:test.apps.googleusercontent.com"
const tokenEndpoint = "https://oauth2.googleapis.com/token"
const gmailEndpoint = "https://gmail.googleapis.com/gmail/v1/users/me/messages"
const gmailScope = "https://www.googleapis.com/auth/gmail.readonly"

func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

// Suffixes appended to both the authorization and refresh response objects.
var rejectedScopes = map[string]string{
	"null scope":       `,"scope":null`,
	"non-string scope": `,"scope":["` + gmailScope + `"]`,
	"empty scope":      `,"scope":""`,
	"padded scope":     `,"scope":" ` + gmailScope + ` "`,
	"broader scope":    `,"scope":"` + gmailScope + ` private-extra-scope"`,
	"duplicate scope":  `,"scope":null,"scope":"` + gmailScope + `"`,
}

const exactScope = `,"scope":"` + gmailScope + `"`
const expiredSession = `{"access_token":"expired-access","refresh_token":"stored-refresh","expiry":"2001-01-01T00:00:00Z"}`

func TestLoginCallbackAndPersistence(t *testing.T) {
	modes := []string{"success", "exact scope", "denied", "token failure", "token redirect", "no refresh token", "malformed JSON", "gmail failure", "keyring failure"}
	for mode := range rejectedScopes {
		modes = append(modes, mode)
	}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			store := &memoryStore{id: profile, value: "prior session"}
			if mode == "keyring failure" {
				store.setErr = errors.New("private-keyring-error")
			}
			var challenge, redirect string
			var exchanges, reads int
			svc := Service{Store: store, open: func(context.Context, string) error { return errors.New("browser unavailable") }, transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				switch {
				case r.URL.String() == tokenEndpoint:
					exchanges++
					if err := r.ParseForm(); err != nil {
						t.Fatal(err)
					}
					v := r.Form.Get("code_verifier")
					h := sha256.Sum256([]byte(v))
					if r.Method != "POST" || r.Form.Get("code") != "synthetic-code" || r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("redirect_uri") != redirect || r.Form.Get("client_secret") != "synthetic-secret" || len(v) < 43 || base64.RawURLEncoding.EncodeToString(h[:]) != challenge {
						t.Fatal("bad code exchange or PKCE")
					}
					switch mode {
					case "token failure":
						return response(400, `{"error":"private-provider-error"}`), nil
					case "token redirect":
						res := response(307, `{}`)
						res.Header.Set("Location", "https://example.invalid/redirect")
						return res, nil
					case "no refresh token":
						return response(200, `{"access_token":"synthetic-access","expires_in":3600}`), nil
					}
					body := `{"access_token":"synthetic-access","refresh_token":"synthetic-refresh","expires_in":3600`
					if mode == "malformed JSON" {
						return response(200, body+`,"scope":private-invalid-json}`), nil
					}
					if mode == "exact scope" {
						body += exactScope
					}
					return response(200, body+rejectedScopes[mode]+`}`), nil
				case r.URL.Path == "/gmail/v1/users/me/profile":
					if r.Header.Get("Authorization") != "Bearer synthetic-access" {
						t.Fatal("profile used an unexpected token")
					}
					return response(200, `{"emailAddress":"workspace@example.invalid","historyId":"100"}`), nil
				case r.URL.Scheme+"://"+r.URL.Host+r.URL.Path == gmailEndpoint:
					reads++
					if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer synthetic-access" || r.URL.Query().Get("labelIds") != "INBOX" || r.URL.Query().Get("maxResults") != "25" || store.sets != 0 {
						t.Fatal("unexpected Gmail validation")
					}
					if mode == "gmail failure" {
						return response(403, `{"error":"private-provider-error"}`), nil
					}
					return response(200, `{"messages":[{"id":"private-message"}]}`), nil
				default:
					t.Fatalf("unexpected endpoint %s", r.URL)
					return nil, nil
				}
			})}
			login := func(ctx context.Context, prompt func(string) error) error {
				return svc.Login(ctx, configFile(t, desktop), prompt)
			}
			wantPrompt := "consent"
			if mode == "exact scope" {
				wantPrompt = "consent select_account"
				session, err := svc.FromDesktopJSON([]byte(desktop))
				if err != nil {
					t.Fatal(err)
				}
				login = session.Login
			}
			err := login(ctx, func(raw string) error {
				u, err := url.Parse(raw)
				if err != nil {
					t.Fatal(err)
				}
				q := u.Query()
				challenge, redirect = q.Get("code_challenge"), q.Get("redirect_uri")
				state := q.Get("state")
				randBytes, err := base64.RawURLEncoding.DecodeString(state)
				if rawURL := u.Scheme + "://" + u.Host + u.Path; rawURL != "https://accounts.google.com/o/oauth2/v2/auth" || q.Get("client_id") != "test.apps.googleusercontent.com" || q.Get("response_type") != "code" || q.Get("scope") != gmailScope || q.Get("access_type") != "offline" || q.Get("prompt") != wantPrompt || q.Get("code_challenge_method") != "S256" || len(challenge) != 43 || err != nil || len(randBytes) != 32 || strings.Contains(raw, "synthetic-secret") {
					t.Fatal("unexpected authorization URL")
				}
				cb, err := url.Parse(redirect)
				if err != nil {
					t.Fatal(err)
				}
				ip, port, err := net.SplitHostPort(cb.Host)
				if err != nil || ip != "127.0.0.1" || port == "0" || cb.Scheme != "http" || cb.Path != "/oauth2/callback" {
					t.Fatal("not an ephemeral IPv4 loopback callback")
				}
				client := &http.Client{Transport: &http.Transport{}, Timeout: time.Second}
				defer client.CloseIdleConnections()
				valid := "?code=synthetic-code&state=" + state
				for _, req := range []struct {
					method, target, host string
					code                 int
				}{
					{"POST", redirect + valid, "", 405},
					{"GET", redirect + "/extra" + valid, "", 404},
					{"GET", strings.Replace(redirect, "/oauth2/", "/%6fauth2/", 1) + valid, "", 404},
					{"GET", redirect + valid, "example.invalid", 400},
					{"GET", redirect + "?code=synthetic-code", "", 400},
					{"GET", redirect + "?code=synthetic-code&state=wrong", "", 400},
					{"GET", redirect + valid + "&state=" + state, "", 400},
					{"GET", redirect + valid + "&code=other", "", 400},
					{"GET", redirect + valid + "&error=other", "", 400},
				} {
					r, err := http.NewRequestWithContext(ctx, req.method, req.target, nil)
					if err != nil {
						return err
					}
					if req.host != "" {
						r.Host = req.host
					}
					res, err := client.Do(r)
					if err != nil {
						return err
					}
					body, _ := io.ReadAll(res.Body)
					res.Body.Close()
					if res.StatusCode != req.code || strings.Contains(string(body), state) || strings.Contains(string(body), "synthetic-code") {
						return fmt.Errorf("unexpected callback rejection: %s %d", req.method, res.StatusCode)
					}
				}
				if mode == "denied" {
					valid = "?error=private-provider-error&state=" + state
				}
				res, err := client.Get(redirect + valid)
				if err != nil {
					return err
				}
				body, _ := io.ReadAll(res.Body)
				res.Body.Close()
				if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "no-store" || strings.Contains(string(body), "synthetic-code") || strings.Contains(string(body), state) || strings.Contains(string(body), "private-provider-error") {
					return errors.New("callback did not give a safe acknowledgment")
				}
				return nil
			})
			wantExchanges, wantReads, wantSets := 1, 1, 0
			var wantErr string
			switch mode {
			case "success", "exact scope":
				wantSets = 1
			case "denied":
				wantExchanges, wantReads, wantErr = 0, 0, "Google authorization was denied"
			case "token failure", "token redirect", "malformed JSON":
				wantReads, wantErr = 0, "Google token exchange failed"
			case "no refresh token":
				wantReads, wantErr = 0, "Google did not return a complete read-only session"
			case "gmail failure":
				wantErr = "could not validate Gmail inbox access: Google API returned HTTP 403"
			case "keyring failure":
				wantSets, wantErr = 1, "could not save Google sign-in to the system keyring"
			default:
				wantReads, wantErr = 0, "Google did not return a complete read-only session"
			}
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			wantKey := profile
			if wantErr == "" {
				wantKey = profile + ":accounts"
			}
			if gotErr != wantErr || exchanges != wantExchanges || reads != wantReads || store.sets != wantSets || store.deletes != 0 || store.id != wantKey {
				t.Fatalf("got error %q, %d exchanges, %d reads, %d saves, %d deletes", gotErr, exchanges, reads, store.sets, store.deletes)
			}
			if wantErr == "" {
				if !strings.Contains(store.value, "synthetic-refresh") || strings.Contains(store.value, "synthetic-secret") || strings.Contains(store.value, "private-message") {
					t.Fatal("keyring did not contain only the OAuth session")
				}
			} else if store.value != "prior session" {
				t.Fatal("failed login overwrote the prior session")
			}
		})
	}
}

func TestInboxRefreshAndLogout(t *testing.T) {
	modes := []string{"success", "exact scope", "refresh rotation", "refresh failure", "malformed JSON", "gmail failure"}
	for mode := range rejectedScopes {
		modes = append(modes, mode)
	}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			store := &memoryStore{id: profile, value: expiredSession}
			path := configFile(t, desktop)
			var refreshes, reads int
			svc := Service{Store: store, transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() == tokenEndpoint {
					refreshes++
					if err := r.ParseForm(); err != nil {
						t.Fatal(err)
					}
					if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "stored-refresh" {
						t.Fatal("bad refresh request")
					}
					if mode == "refresh failure" || (mode == "refresh rotation" && refreshes > 1) {
						return response(400, `{"error":"private-provider-error"}`), nil
					}
					body := `{"access_token":"new-access","expires_in":3600`
					switch mode {
					case "malformed JSON":
						return response(200, body+`,"scope":private-invalid-json}`), nil
					case "exact scope":
						body += exactScope
					case "refresh rotation":
						body += `,"refresh_token":"replacement-refresh"`
					}
					return response(200, body+rejectedScopes[mode]+`}`), nil
				}
				if r.URL.Scheme+"://"+r.URL.Host+r.URL.Path != gmailEndpoint || r.Header.Get("Authorization") != "Bearer new-access" {
					t.Fatal("bad saved-session Gmail request")
				}
				reads++
				if mode == "gmail failure" {
					return response(401, `{"error":"private-provider-error"}`), nil
				}
				return response(200, `{"messages":[{"id":"one"},{"id":"two"}],"nextPageToken":"private-page"}`), nil
			})}
			n, err := svc.Inbox(context.Background(), path)
			const refreshError = "could not refresh Google sign-in; run google login again"
			if mode != "success" && mode != "exact scope" && mode != "refresh rotation" {
				wantErr, wantReads := refreshError, 0
				if mode == "gmail failure" {
					wantErr, wantReads = "could not read Gmail inbox: Google API returned HTTP 401", 1
				}
				if err == nil || err.Error() != wantErr || n != 0 || store.value != expiredSession || refreshes != 1 || reads != wantReads || store.sets != 0 || store.deletes != 0 {
					t.Fatalf("failed inbox count %d, err %v, refreshes %d, reads %d, saves %d", n, err, refreshes, reads, store.sets)
				}
				return
			}
			if err != nil || n != 2 || refreshes != 1 || reads != 1 || store.sets != 0 || store.deletes != 0 || store.value != expiredSession {
				t.Fatalf("first inbox count %d, err %v, refreshes %d, reads %d, saves %d", n, err, refreshes, reads, store.sets)
			}
			n, err = svc.Inbox(context.Background(), path)
			wantReads := 2
			if mode == "refresh rotation" {
				wantReads = 1
				if n != 0 || err == nil || err.Error() != refreshError {
					t.Fatalf("inbox after refresh rotation: count %d, error %v", n, err)
				}
			} else if n != 2 || err != nil {
				t.Fatalf("second inbox count %d, error %v", n, err)
			}
			if refreshes != 2 || reads != wantReads || store.sets != 0 || store.deletes != 0 || store.value != expiredSession {
				t.Fatalf("second inbox: refreshes %d, reads %d, saves %d", refreshes, reads, store.sets)
			}
			if err = svc.Logout(path); err != nil || store.deletes != 1 || store.value != "" || refreshes != 2 || reads != wantReads || store.sets != 0 {
				t.Fatalf("logout error %v, deletes %d", err, store.deletes)
			}
		})
	}
}

func TestReadInboxPageAndMetadataWithSavedSession(t *testing.T) {
	store := &memoryStore{id: profile, value: `{"access_token":"saved-access","refresh_token":"saved-refresh","expiry":"2099-01-01T00:00:00Z"}`}
	before := store.value
	var requests []string
	svc := Service{Store: store, open: func(context.Context, string) error { t.Fatal("read opened a browser"); return nil }, transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer saved-access" {
			t.Fatalf("unexpected session request: %s %s", r.Method, r.URL)
		}
		endpoint := r.URL.Scheme + "://" + r.URL.Host + r.URL.Path
		requests = append(requests, endpoint)
		switch endpoint {
		case gmailEndpoint:
			return response(200, `{"messages":[{"id":"a1","threadId":"thread1"}],"nextPageToken":"page2"}`), nil
		case gmailEndpoint + "/a1":
			return response(200, `{"id":"a1","payload":{"headers":[{"name":"Subject","value":"Actual subject"}]}}`), nil
		default:
			t.Fatalf("unexpected endpoint %s", endpoint)
			return nil, nil
		}
	})}
	session, err := svc.FromDesktopJSON([]byte(desktop))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	items, err := session.InboxPage(ctx)
	if err != nil || len(items) != 1 || items[0].ID != "a1" || items[0].ThreadID != "thread1" {
		t.Fatalf("inbox = %+v, error = %v", items, err)
	}
	metadata, err := session.MessageMetadata(ctx, "a1")
	if err != nil || metadata.Subject != "Actual subject" || strings.Join(requests, ",") != gmailEndpoint+","+gmailEndpoint+"/a1" || store.value != before || store.sets != 0 || store.deletes != 0 {
		t.Fatalf("metadata = %+v, error = %v, requests = %v, writes = %d, deletes = %d", metadata, err, requests, store.sets, store.deletes)
	}
}

func TestInboxHeadersUseOneReadOnlySessionAndKeepPageOrder(t *testing.T) {
	store := &memoryStore{id: profile, value: expiredSession}
	var requests []string
	refreshes := 0
	svc := Service{Store: store, transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		endpoint := r.URL.Scheme + "://" + r.URL.Host + r.URL.Path
		if endpoint == tokenEndpoint {
			refreshes++
			return response(200, `{"access_token":"fresh-access","token_type":"Bearer","expires_in":3600`+exactScope+`}`), nil
		}
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fresh-access" {
			t.Fatalf("unexpected Gmail request: %s %s", r.Method, r.URL)
		}
		requests = append(requests, endpoint)
		if endpoint == gmailEndpoint {
			if r.URL.Query().Get("pageToken") != "" {
				t.Fatal("requested a second page")
			}
			return response(200, `{"messages":[{"id":"a1"},{"id":"a2"},{"id":"a3"}],"nextPageToken":"next"}`), nil
		}
		if r.URL.Query().Get("format") != "metadata" {
			t.Fatal("requested more than message metadata")
		}
		switch endpoint {
		case gmailEndpoint + "/a1":
			return response(200, `{"id":"a1","payload":{"headers":[{"name":"Subject","value":"First"}]}}`), nil
		case gmailEndpoint + "/a2":
			return response(404, `{}`), nil
		case gmailEndpoint + "/a3":
			return response(200, `{"id":"a3","payload":{"headers":[{"name":"Subject","value":"Last"}]}}`), nil
		default:
			t.Fatalf("unexpected endpoint %s", endpoint)
			return nil, nil
		}
	})}
	session, err := svc.FromDesktopJSON([]byte(desktop))
	if err != nil {
		t.Fatal(err)
	}
	headers, err := session.InboxHeaders(context.Background())
	if err != nil || len(headers) != 3 || headers[0] == nil || headers[0].Subject != "First" || headers[1] != nil || headers[2] == nil || headers[2].Subject != "Last" {
		t.Fatalf("headers = %+v, error = %v", headers, err)
	}
	want := []string{gmailEndpoint, gmailEndpoint + "/a1", gmailEndpoint + "/a2", gmailEndpoint + "/a3"}
	if strings.Join(requests, ",") != strings.Join(want, ",") || refreshes != 1 || store.value != expiredSession || store.sets != 0 || store.deletes != 0 {
		t.Fatalf("requests = %v, refreshes = %d, writes = %d, deletes = %d", requests, refreshes, store.sets, store.deletes)
	}
}

func TestLogoutDuringInboxRefreshDoesNotRestoreSession(t *testing.T) {
	store := &memoryStore{id: profile, value: expiredSession}
	path := configFile(t, desktop)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	refreshStarted, allowRefresh := make(chan struct{}), make(chan struct{})
	svc := Service{Store: store, transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "oauth2.googleapis.com":
			close(refreshStarted)
			select {
			case <-allowRefresh:
				return response(200, `{"access_token":"new-access","expires_in":3600}`), nil
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		case "gmail.googleapis.com":
			return response(200, `{"messages":[{"id":"private-message"}]}`), nil
		default:
			return nil, errors.New("unexpected request")
		}
	})}
	type result struct {
		count int
		err   error
	}
	done := make(chan result, 1)
	go func() {
		n, err := svc.Inbox(ctx, path)
		done <- result{n, err}
	}()
	select {
	case <-refreshStarted:
	case <-ctx.Done():
		t.Fatal("inbox did not reach token refresh")
	}
	if err := (Service{Store: store}).Logout(path); err != nil {
		t.Fatalf("logout during refresh: %v", err)
	}
	close(allowRefresh)
	select {
	case r := <-done:
		if r.count != 1 || r.err != nil || store.value != "" || store.sets != 0 || store.deletes != 1 {
			t.Fatalf("in-flight inbox count %d, error %v, keyring empty %t, saves %d, deletes %d", r.count, r.err, store.value == "", store.sets, store.deletes)
		}
	case <-ctx.Done():
		t.Fatal("inbox did not finish after token refresh")
	}
	if n, err := svc.Inbox(ctx, path); n != 0 || err == nil || err.Error() != "no saved Google sign-in" || store.sets != 0 || store.deletes != 1 {
		t.Fatalf("inbox after logout: count %d, error %v, saves %d, deletes %d", n, err, store.sets, store.deletes)
	}
}

func TestRejectWebClient(t *testing.T) {
	path := configFile(t, `{"web":{"client_id":"private-client","client_secret":"private-secret"}}`)
	store := &memoryStore{}
	svc := Service{Store: store, open: func(context.Context, string) error { t.Fatal("opened browser for web client"); return nil }, transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("requested provider for web client")
		return nil, nil
	})}
	if err := svc.Login(context.Background(), path, func(string) error { t.Fatal("prompted for web client"); return nil }); err == nil || err.Error() != "expected a Google Desktop app OAuth client file" || store.sets != 0 || store.deletes != 0 {
		t.Fatalf("got error %v, saves %d, deletes %d", err, store.sets, store.deletes)
	}
}
