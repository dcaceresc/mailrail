// Package googleauth signs in to Gmail with a Google Desktop app OAuth client.
package googleauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"mailrail/internal/credentials"
	"mailrail/internal/google"
)

const (
	readonlyScope = "https://www.googleapis.com/auth/gmail.readonly"
	authURL       = "https://accounts.google.com/o/oauth2/v2/auth"
	tokenURL      = "https://oauth2.googleapis.com/token"
	maxClientFile = 64 << 10
)

var (
	clientIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,255}$`)
	bearerPattern   = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)
)

// Service owns a saved session for each Google client ID.
type Service struct {
	Store     credentials.Store
	transport http.RoundTripper
	open      func(context.Context, string) error
}

// DesktopSession binds the service to one validated Desktop OAuth client.
type DesktopSession struct {
	service Service
	config  *oauth2.Config
}

// FromDesktopJSON configures a session in memory without reading a client file.
func (s Service) FromDesktopJSON(body []byte) (*DesktopSession, error) {
	cfg, err := parseDesktopConfig(body)
	if err != nil {
		return nil, err
	}
	return &DesktopSession{service: s, config: cfg}, nil
}

// Login signs in using a Desktop client file supplied through the CLI.
func (s Service) Login(ctx context.Context, path string, prompt func(string) error) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	session, err := s.fromDesktopFile(path)
	if err != nil {
		return err
	}
	return session.login(ctx, prompt, "consent")
}

// Login saves the session only after Gmail accepts it.
func (d DesktopSession) Login(ctx context.Context, prompt func(string) error) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	return d.login(ctx, prompt, "consent select_account")
}

func (d DesktopSession) login(ctx context.Context, prompt func(string) error, providerPrompt string) error {
	s := d.service
	// The callback writes a per-attempt RedirectURL. Do not mutate shared config.
	cfg := *d.config
	code, verifier, err := s.authorize(ctx, &cfg, prompt, providerPrompt)
	if err != nil {
		return err
	}
	token, err := cfg.Exchange(s.tokenContext(ctx), code, oauth2.VerifierOption(verifier))
	if errors.Is(err, errInvalidTokenScope) || (err == nil && !usableToken(token)) {
		return errors.New("Google did not return a complete read-only session")
	}
	if err != nil {
		return errors.New("Google token exchange failed")
	}

	if _, err := s.reader(token).ListInbox(ctx, ""); err != nil {
		return fmt.Errorf("could not validate Gmail inbox access: %w", err)
	}
	address, _, err := s.reader(token).InboxProfile(ctx)
	if err != nil {
		return fmt.Errorf("could not validate Gmail inbox access: %w", err)
	}
	if ctx.Err() != nil {
		return errors.New("Google authorization was canceled or timed out")
	}
	return s.saveAccount(&cfg, address, token)
}

// Inbox returns the first Inbox page count without writing to the keyring.
// A refresh belongs to this invocation only, so it cannot undo a concurrent logout.
func (s Service) Inbox(ctx context.Context, path string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	session, err := s.fromDesktopFile(path)
	if err != nil {
		return 0, err
	}
	items, err := session.inboxPage(ctx)
	return len(items), err
}

// InboxPage reads the first page of messages using a saved session.
func (d DesktopSession) InboxPage(ctx context.Context) ([]google.InboxMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return d.inboxPage(ctx)
}

func (d DesktopSession) inboxPage(ctx context.Context) ([]google.InboxMessage, error) {
	reader, err := d.savedReader(ctx)
	if err != nil {
		return nil, err
	}
	page, err := reader.ListInbox(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("could not read Gmail inbox: %w", err)
	}
	return page.Items, nil
}

// InboxHeaders lee los encabezados de la primera página con una sola sesión.
// Una entrada nula indica que no fue posible obtener esos encabezados.
func (d DesktopSession) InboxHeaders(ctx context.Context) ([]*google.MessageMetadata, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	reader, err := d.savedReader(ctx)
	if err != nil {
		return nil, err
	}
	page, err := reader.ListInbox(ctx, "")
	if err != nil {
		return nil, err
	}
	headers := make([]*google.MessageMetadata, len(page.Items))
	for i, item := range page.Items {
		if ctx.Err() != nil {
			break
		}
		if metadata, err := reader.MessageMetadata(ctx, item.ID); err == nil {
			metadata.ID = item.ID
			headers[i] = &metadata
		}
	}
	return headers, nil
}

// MessageMetadata reads one message's headers using a saved session.
func (d DesktopSession) MessageMetadata(ctx context.Context, id string) (google.MessageMetadata, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	reader, err := d.savedReader(ctx)
	if err != nil {
		return google.MessageMetadata{}, err
	}
	return reader.MessageMetadata(ctx, id)
}

// MessageBody lee el texto de un mensaje sin cambiar su estado en Gmail.
func (d DesktopSession) MessageBody(ctx context.Context, id string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	reader, err := d.savedReader(ctx)
	if err != nil {
		return "", err
	}
	return reader.MessageBody(ctx, id)
}

// savedReader may refresh in memory but never writes to the keyring.
func (d DesktopSession) savedReader(ctx context.Context) (*google.Reader, error) {
	return d.readerFor(ctx, "")
}

// readerFor usa la cuenta indicada; vacío significa la cuenta seleccionada.
func (d DesktopSession) readerFor(ctx context.Context, address string) (*google.Reader, error) {
	s, cfg := d.service, d.config
	previous, err := s.tokenFor(cfg, address)
	if err != nil {
		return nil, err
	}
	if previous.RefreshToken == "" || previous.Expiry.IsZero() {
		return nil, errors.New("saved Google sign-in is invalid; run google login again")
	}
	token, err := cfg.TokenSource(s.tokenContext(ctx), previous).Token()
	if err != nil || !usableToken(token) {
		return nil, errors.New("could not refresh Google sign-in; run google login again")
	}
	return s.reader(token), nil
}

func (s Service) reader(token *oauth2.Token) *google.Reader {
	return google.NewReader(&oauth2.Transport{
		Base:   s.transport,
		Source: oauth2.StaticTokenSource(token),
	})
}

// adoptLegacy mueve la sesión única anterior a la lista de cuentas usando la
// identidad que Google confirma para ese token.
func (d DesktopSession) adoptLegacy(ctx context.Context) {
	s, cfg := d.service, d.config
	stored, err := s.Store.Get(profileKey(cfg))
	if err != nil {
		return
	}
	var previous oauth2.Token
	if json.Unmarshal([]byte(stored), &previous) != nil || previous.RefreshToken == "" {
		return
	}
	token, err := cfg.TokenSource(s.tokenContext(ctx), &previous).Token()
	if err != nil || !usableToken(token) {
		return
	}
	address, _, err := s.reader(token).InboxProfile(ctx)
	if err != nil {
		return
	}
	address = strings.ToLower(strings.TrimSpace(address))
	book, err := readBook(s.Store, cfg)
	if err != nil || address == "" {
		return
	}
	if _, exists := book.Sessions[address]; !exists {
		data, err := json.Marshal(token)
		if err != nil {
			return
		}
		book.Sessions[address] = json.RawMessage(data)
		if book.Selected == "" {
			book.Selected = address
		}
		if writeBook(s.Store, cfg, book) != nil {
			return
		}
	}
	_ = s.Store.Delete(profileKey(cfg))
}

// Accounts enumera las cuentas de Gmail guardadas, sin usar la red.
func (d DesktopSession) Accounts() []string { return d.service.savedAccounts(d.config) }

// UseAccount elige la cuenta activa para las próximas lecturas.
func (d DesktopSession) UseAccount(address string) error {
	return d.service.selectAccount(d.config, address)
}

// Logout removes only the local session. It does not revoke Google's grant.
func (s Service) Logout(path string) error {
	session, err := s.fromDesktopFile(path)
	if err != nil {
		return err
	}
	book, err := readBook(s.Store, session.config)
	if err != nil {
		return err
	}
	if book.Selected != "" {
		if err := s.removeAccount(session.config, book.Selected); err != nil {
			return err
		}
	}
	if err := s.Store.Delete(profileKey(session.config)); err != nil && !errors.Is(err, credentials.ErrNotFound) {
		return errors.New("could not remove Google sign-in from the system keyring")
	}
	return nil
}

func profileKey(cfg *oauth2.Config) string { return "google:" + cfg.ClientID }

func usableToken(token *oauth2.Token) bool {
	return token != nil && token.Valid() && !token.Expiry.IsZero() && token.RefreshToken != "" &&
		strings.EqualFold(token.Type(), "Bearer") && bearerPattern.MatchString(token.AccessToken)
}

func (s Service) tokenContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, &http.Client{
		Transport:     tokenResponseTransport{base: s.transport},
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	})
}

func (s Service) fromDesktopFile(path string) (*DesktopSession, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("could not open Google Desktop app OAuth client file")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("could not read Google Desktop app OAuth client file")
	}
	body, err := io.ReadAll(io.LimitReader(file, maxClientFile+1))
	if err != nil || len(body) > maxClientFile {
		return nil, errors.New("could not read Google Desktop app OAuth client file")
	}

	return s.FromDesktopJSON(body)
}

func parseDesktopConfig(body []byte) (*oauth2.Config, error) {
	var document struct {
		Installed *struct {
			ClientID     string `json:"client_id"`
			ClientSecret string `json:"client_secret"`
		} `json:"installed"`
	}
	if len(body) > maxClientFile || json.Unmarshal(body, &document) != nil || document.Installed == nil ||
		!clientIDPattern.MatchString(document.Installed.ClientID) ||
		strings.TrimSpace(document.Installed.ClientSecret) == "" {
		return nil, errors.New("expected a Google Desktop app OAuth client file")
	}
	return &oauth2.Config{
		ClientID:     document.Installed.ClientID,
		ClientSecret: document.Installed.ClientSecret,
		Scopes:       []string{readonlyScope},
		Endpoint:     oauth2.Endpoint{AuthURL: authURL, TokenURL: tokenURL, AuthStyle: oauth2.AuthStyleInParams},
	}, nil
}
