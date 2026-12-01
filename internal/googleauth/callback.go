package googleauth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"golang.org/x/oauth2"
)

const callbackPath = "/oauth2/callback"

type callbackResult struct {
	code string
	err  error
}

func (s Service) authorize(ctx context.Context, cfg *oauth2.Config, prompt func(string) error, providerPrompt string) (string, string, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", "", errors.New("could not generate Google OAuth state")
	}
	state := base64.RawURLEncoding.EncodeToString(random[:])
	verifier := oauth2.GenerateVerifier()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return "", "", errors.New("could not start Google loopback callback")
	}
	defer listener.Close()
	host := listener.Addr().String()
	cfg.RedirectURL = "http://" + host + callbackPath

	result := make(chan callbackResult, 1)
	server := &http.Server{
		Handler:           newCallback(host, state, result),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = server.Serve(listener)
	}()
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
		}
		<-stopped
	}()

	authorizationURL := cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier),
		oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", providerPrompt))
	open := s.open
	if open == nil {
		open = openBrowser
	}
	if err := open(ctx, authorizationURL); err != nil && ctx.Err() == nil {
		if err := prompt(authorizationURL); err != nil {
			return "", "", errors.New("could not display Google authorization URL")
		}
	}

	select {
	case <-ctx.Done():
		return "", "", errors.New("Google authorization was canceled or timed out")
	case <-stopped:
		return "", "", errors.New("Google loopback callback stopped")
	case callback := <-result:
		return callback.code, verifier, callback.err
	}
}

func newCallback(host, state string, result chan<- callbackResult) http.Handler {
	var once sync.Once
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.URL.EscapedPath() != callbackPath {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || r.Host != host || len(q["state"]) != 1 ||
			subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			http.Error(w, "Invalid Google authorization callback", http.StatusBadRequest)
			return
		}

		var response callbackResult
		if len(q["code"]) == 1 && q.Get("code") != "" && len(q["error"]) == 0 {
			response.code = q.Get("code")
		} else if len(q["error"]) == 1 && q.Get("error") != "" && len(q["code"]) == 0 {
			response.err = errors.New("Google authorization was denied")
		} else {
			http.Error(w, "Invalid Google authorization callback", http.StatusBadRequest)
			return
		}

		accepted := false
		once.Do(func() {
			accepted = true
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, "Google authorization response received. Return to Mailrail for the result.\n")
			result <- response
		})
		if !accepted {
			http.Error(w, "Google authorization callback already received", http.StatusBadRequest)
		}
	})
}

func openBrowser(ctx context.Context, authorizationURL string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.CommandContext(ctx, "rundll32.exe", "url.dll,FileProtocolHandler", authorizationURL)
	case "darwin":
		cmd = exec.CommandContext(ctx, "open", authorizationURL)
	case "linux", "freebsd", "openbsd", "netbsd", "dragonfly":
		cmd = exec.CommandContext(ctx, "xdg-open", authorizationURL)
	default:
		return errors.New("browser launcher unavailable")
	}
	return cmd.Run()
}
