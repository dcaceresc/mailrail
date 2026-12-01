package google_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"mailrail/internal/google"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func readerFor(t *testing.T, endpoint, query string, status int, body string) *google.Reader {
	t.Helper()
	return google.NewReader(transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Scheme+"://"+r.URL.Host+r.URL.Path != endpoint || r.URL.RawQuery != query || r.Body != nil {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL)
		}
		headers := make(http.Header)
		if status == http.StatusTemporaryRedirect {
			headers.Set("Location", "https://example.invalid/redirect")
		}
		return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
}

func TestListInbox(t *testing.T) {
	r := readerFor(t, "https://gmail.googleapis.com/gmail/v1/users/me/messages", "labelIds=INBOX&maxResults=25&pageToken=in%2B1", 200,
		`{"messages":[{"id":"a1","threadId":"thread-1"}],"nextPageToken":"next"}`)
	p, err := r.ListInbox(context.Background(), "in+1")
	if err != nil || len(p.Items) != 1 || p.Items[0].ID != "a1" || p.Items[0].ThreadID != "thread-1" || p.NextToken != "next" {
		t.Fatalf("page = %+v; error = %v", p, err)
	}
}

func TestMessageMetadata(t *testing.T) {
	r := readerFor(t, "https://gmail.googleapis.com/gmail/v1/users/me/messages/aB-1_2", "fields=id%2Cpayload%28headers%28name%2Cvalue%29%29&format=metadata&metadataHeaders=Subject&metadataHeaders=From&metadataHeaders=Date", 200,
		`{"id":"aB-1_2","payload":{"headers":[{"name":"sUbJeCt","value":"Review"},{"name":"From","value":"Sender"},{"name":"DATE","value":"Today"},{"name":"Bcc","value":"not returned"}]}}`)
	got, err := r.MessageMetadata(context.Background(), "aB-1_2")
	if err != nil || got != (google.MessageMetadata{Subject: "Review", From: "Sender", Date: "Today"}) {
		t.Fatalf("metadata = %+v; error = %v", got, err)
	}
}

func TestRejectInvalidMessageIDWithoutRequest(t *testing.T) {
	r := google.NewReader(transportFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid message ID triggered a request")
		return nil, nil
	}))
	for _, id := range []string{"", "../other", "%2F", "a?b", "a\x1b", strings.Repeat("a", 257)} {
		got, err := r.MessageMetadata(context.Background(), id)
		if err == nil || err.Error() != "invalid Gmail message ID" || got != (google.MessageMetadata{}) {
			t.Fatalf("metadata = %+v; error = %v", got, err)
		}
	}
}

func TestRejectMismatchedMessageMetadata(t *testing.T) {
	r := readerFor(t, "https://gmail.googleapis.com/gmail/v1/users/me/messages/a1", "fields=id%2Cpayload%28headers%28name%2Cvalue%29%29&format=metadata&metadataHeaders=Subject&metadataHeaders=From&metadataHeaders=Date", 200, `{"id":"different"}`)
	got, err := r.MessageMetadata(context.Background(), "a1")
	if err == nil || err.Error() != "invalid Gmail message metadata" || got != (google.MessageMetadata{}) {
		t.Fatalf("metadata = %+v; error = %v", got, err)
	}
}

func TestListSpaces(t *testing.T) {
	r := readerFor(t, "https://chat.googleapis.com/v1/spaces", "pageSize=25", 200,
		`{"spaces":[{"name":"spaces/abc","displayName":"Project","spaceType":"SPACE"}],"nextPageToken":"more"}`)
	p, err := r.ListSpaces(context.Background(), "")
	if err != nil || len(p.Items) != 1 || p.Items[0] != (google.Space{Name: "spaces/abc", DisplayName: "Project", Type: "SPACE"}) || p.NextToken != "more" {
		t.Fatalf("page = %+v; error = %v", p, err)
	}
}

func TestListChatMessages(t *testing.T) {
	r := readerFor(t, "https://chat.googleapis.com/v1/spaces/abc/messages", "pageSize=25&pageToken=older", 200,
		`{"messages":[{"name":"spaces/abc/messages/def","text":"Hello"}],"nextPageToken":"oldest"}`)
	p, err := r.ListChatMessages(context.Background(), "spaces/abc", "older")
	if err != nil || len(p.Items) != 1 || p.Items[0] != (google.ChatMessage{Name: "spaces/abc/messages/def", Text: "Hello"}) || p.NextToken != "oldest" {
		t.Fatalf("page = %+v; error = %v", p, err)
	}
}

func TestRejectInvalidSpaceWithoutRequest(t *testing.T) {
	r := google.NewReader(transportFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid name triggered a request")
		return nil, nil
	}))
	p, err := r.ListChatMessages(context.Background(), "spaces/../other", "")
	if err == nil || len(p.Items) != 0 || p.NextToken != "" {
		t.Fatalf("page = %+v; error = %v", p, err)
	}
}

func TestHTTPFailureReturnsStatusWithoutBody(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusForbidden} {
		r := readerFor(t, "https://chat.googleapis.com/v1/spaces", "pageSize=25", status, `{"detail":"private data"}`)
		p, err := r.ListSpaces(context.Background(), "")
		var httpErr *google.StatusError
		if !errors.As(err, &httpErr) || httpErr.Code != status || strings.Contains(err.Error(), "private data") || len(p.Items) != 0 || p.NextToken != "" {
			t.Fatalf("page = %+v; error = %v", p, err)
		}
	}
}
