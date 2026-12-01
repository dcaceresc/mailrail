// Package google provides read-only Gmail and Google Chat API requests.
package google

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	gmailInbox       = "https://gmail.googleapis.com/gmail/v1/users/me/messages"
	chatSpaces       = "https://chat.googleapis.com/v1/spaces"
	pageSize         = "25"
	maxResponseBytes = 4 << 20
)

var (
	spaceName = regexp.MustCompile(`^spaces/[A-Za-z0-9_-]+$`)
	messageID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)
)

// Reader reads pages on behalf of a signed-in user. OAuth is supplied by the caller.
type Reader struct{ client *http.Client }

// NewReader accepts a transport that authenticates requests with the required
// read-only scopes. The reader does not follow redirects or accept custom API hosts.
func NewReader(transport http.RoundTripper) *Reader {
	return &Reader{client: &http.Client{
		Transport:     transport,
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type InboxMessage struct {
	ID       string `json:"id"`
	ThreadID string `json:"threadId"`
}

// MessageMetadata contains only selected headers. It does not load message bodies.
type MessageMetadata struct {
	ID      string
	Subject string
	From    string
	Date    string
}

// MessageMetadata reads selected headers from one Gmail message, without changing its state.
func (r *Reader) MessageMetadata(ctx context.Context, id string) (MessageMetadata, error) {
	var result MessageMetadata
	if !messageID.MatchString(id) {
		return result, errors.New("invalid Gmail message ID")
	}
	query := url.Values{
		"format":          {"metadata"},
		"metadataHeaders": {"Subject", "From", "Date"},
		"fields":          {"id,payload(headers(name,value))"},
	}
	data, err := r.get(ctx, gmailInbox+"/"+id, query)
	if err != nil {
		return result, err
	}
	var message struct {
		ID      string
		Payload struct {
			Headers []struct{ Name, Value string }
		}
	}
	if json.Unmarshal(data, &message) != nil || message.ID != id {
		return result, errors.New("invalid Gmail message metadata")
	}
	for _, h := range message.Payload.Headers {
		switch strings.ToLower(h.Name) {
		case "subject":
			result.Subject = h.Value
		case "from":
			result.From = h.Value
		case "date":
			result.Date = h.Value
		}
	}
	return result, nil
}

type Space struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Type        string `json:"spaceType"`
}

type ChatMessage struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

type Page[T any] struct {
	Items     []T
	NextToken string
}

// StatusError reports a provider failure without including its response body.
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("Google API returned HTTP %d", e.Code) }

// ListInbox returns Gmail message and thread IDs, not message bodies.
func (r *Reader) ListInbox(ctx context.Context, token string) (Page[InboxMessage], error) {
	query := url.Values{"labelIds": {"INBOX"}, "maxResults": {pageSize}}
	return readPage[InboxMessage](ctx, r, gmailInbox, query, token, "messages")
}

// ListSpaces returns existing spaces and direct conversations accessible to the user.
func (r *Reader) ListSpaces(ctx context.Context, token string) (Page[Space], error) {
	return readPage[Space](ctx, r, chatSpaces, url.Values{"pageSize": {pageSize}}, token, "spaces")
}

// ListChatMessages reads one page of history in an existing space or conversation.
func (r *Reader) ListChatMessages(ctx context.Context, name, token string) (Page[ChatMessage], error) {
	if !spaceName.MatchString(name) {
		return Page[ChatMessage]{}, errors.New("invalid Google Chat space name")
	}
	endpoint := "https://chat.googleapis.com/v1/" + name + "/messages"
	return readPage[ChatMessage](ctx, r, endpoint, url.Values{"pageSize": {pageSize}}, token, "messages")
}

func readPage[T any](ctx context.Context, r *Reader, endpoint string, query url.Values, token, collection string) (Page[T], error) {
	var page Page[T]
	if token != "" {
		query.Set("pageToken", token)
	}
	data, err := r.get(ctx, endpoint, query)
	if err != nil {
		return page, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return page, errors.New("invalid Google API response")
	}
	var parsed Page[T]
	if items, ok := fields[collection]; ok && json.Unmarshal(items, &parsed.Items) != nil {
		return page, errors.New("invalid Google API collection")
	}
	if next, ok := fields["nextPageToken"]; ok && json.Unmarshal(next, &parsed.NextToken) != nil {
		return page, errors.New("invalid Google API page token")
	}
	return parsed, nil
}

func (r *Reader) get(ctx context.Context, endpoint string, query url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return nil, errors.New("could not build Google API request")
	}
	resp, err := r.client.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("Google API request interrupted: %w", ctxError(err))
		}
		return nil, errors.New("Google API request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{Code: resp.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || len(data) > maxResponseBytes {
		return nil, errors.New("could not read Google API response")
	}
	return data, nil
}

func ctxError(err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	return context.DeadlineExceeded
}
