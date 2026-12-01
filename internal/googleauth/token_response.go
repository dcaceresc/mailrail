package googleauth

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// Keep the same response limit as oauth2, but detect truncation before decoding.
const maxTokenResponse = 1 << 20

var (
	errInvalidTokenScope    = errors.New("invalid Google token scope")
	errInvalidTokenResponse = errors.New("invalid Google token response")
)

// tokenResponseTransport validates successful Google JSON responses before
// oauth2 decodes them: Token.Extra cannot tell an absent scope from JSON null.
type tokenResponseTransport struct{ base http.RoundTripper }

func (t tokenResponseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp, err
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponse+1))
	resp.Body.Close()
	if err != nil || len(body) > maxTokenResponse {
		return nil, errInvalidTokenResponse
	}

	var fields *struct {
		Scope tokenScope `json:"scope"`
	}
	if err := json.Unmarshal(body, &fields); errors.Is(err, errInvalidTokenScope) {
		return nil, errInvalidTokenScope
	} else if err != nil || fields == nil {
		return nil, errInvalidTokenResponse
	}

	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

// UnmarshalJSON runs for present fields, including null and duplicates.
type tokenScope struct{ seen bool }

func (s *tokenScope) UnmarshalJSON(body []byte) error {
	var value string
	if s.seen || json.Unmarshal(body, &value) != nil || value != readonlyScope {
		return errInvalidTokenScope
	}
	s.seen = true
	return nil
}
