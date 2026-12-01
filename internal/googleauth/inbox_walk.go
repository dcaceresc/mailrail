package googleauth

import (
	"context"
	"errors"
	"net/http"

	"mailrail/internal/google"
)

var errInboxStopped = errors.New("inbox consumer stopped")

// WalkInbox entrega la cuenta y cada página del Inbox sin guardar cambios en la sesión.
func (d DesktopSession) WalkInbox(ctx context.Context, yield func(google.InboxUpdate) bool) error {
	reader, err := d.savedReader(ctx)
	if err != nil {
		return err
	}
	if addr, err := reader.InboxAccount(ctx); err == nil && !yield(google.InboxUpdate{Account: addr}) {
		return ctx.Err()
	}
	return walkResult(ctx, walkHeaderPages(ctx, reader, nil, func(page, _ []*google.MessageMetadata) bool { return yield(google.InboxUpdate{Headers: page}) }))
}

func walkResult(ctx context.Context, err error) error {
	if errors.Is(err, errInboxStopped) {
		return ctx.Err()
	}
	return err
}

// walkHeaderPages reutiliza encabezados ya conocidos y entrega el orden actual de Gmail.
func walkHeaderPages(ctx context.Context, reader *google.Reader, known map[string]*google.MessageMetadata, emit func(page, added []*google.MessageMetadata) bool) error {
	seenTokens := map[string]bool{}
	seenMessages := map[string]bool{}
	for token := ""; ; {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := request(ctx, func() (google.Page[google.InboxMessage], error) { return reader.ListInbox(ctx, token) })
		if err != nil {
			return err
		}
		headers := make([]*google.MessageMetadata, 0, len(page.Items))
		var added []*google.MessageMetadata
		var interrupted error
		for _, item := range page.Items {
			if seenMessages[item.ID] {
				continue
			}
			seenMessages[item.ID] = true
			if old := known[item.ID]; old != nil {
				headers = append(headers, old)
				continue
			}
			metadata, err := request(ctx, func() (google.MessageMetadata, error) { return reader.MessageMetadata(ctx, item.ID) })
			if err != nil {
				var status *google.StatusError
				if errors.As(err, &status) && status.Code == http.StatusNotFound {
					continue
				}
				interrupted = err
				break
			}
			metadata.ID = item.ID
			headers = append(headers, &metadata)
			added = append(added, &metadata)
		}
		if interrupted == nil || len(headers) > 0 {
			if !emit(headers, added) {
				return errInboxStopped
			}
		}
		if interrupted != nil {
			return interrupted
		}
		if page.NextToken == "" {
			return nil
		}
		if seenTokens[page.NextToken] {
			return errors.New("Gmail returned a repeated inbox page token")
		}
		token = page.NextToken
		seenTokens[token] = true
	}
}
