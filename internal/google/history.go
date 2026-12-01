package google

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"net/url"
)

// ErrHistoryExpired indica que Gmail ya no conserva el historial solicitado.
var ErrHistoryExpired = errors.New("Gmail history is no longer available")

// InboxChanges enumera los mensajes agregados y borrados del Inbox desde un historial.
type InboxChanges struct {
	Added     []string
	Deleted   []string
	HistoryID string
}

// InboxProfile devuelve la cuenta y el identificador de historial actual.
func (r *Reader) InboxProfile(ctx context.Context) (string, string, error) {
	data, err := r.get(ctx, "https://gmail.googleapis.com/gmail/v1/users/me/profile", url.Values{"fields": {"emailAddress,historyId"}})
	if err != nil {
		return "", "", err
	}
	var profile struct {
		Address   string `json:"emailAddress"`
		HistoryID string `json:"historyId"`
	}
	if json.Unmarshal(data, &profile) != nil || (profile.HistoryID != "" && !validHistoryID(profile.HistoryID)) {
		return "", "", errors.New("invalid Gmail profile")
	}
	address, err := mail.ParseAddress(profile.Address)
	if err != nil || address.Address != profile.Address {
		return "", "", errors.New("invalid Gmail profile address")
	}
	return address.Address, profile.HistoryID, nil
}

// InboxChanges enumera solo los mensajes del Inbox agregados o borrados
// desde un identificador de historial.
func (r *Reader) InboxChanges(ctx context.Context, start string) (InboxChanges, error) {
	changes := InboxChanges{}
	if !validHistoryID(start) {
		return changes, errors.New("invalid Gmail history ID")
	}
	seen := map[string]bool{}
	added := map[string]bool{}
	for token := ""; ; {
		query := url.Values{
			"startHistoryId": {start},
			"labelId":        {"INBOX"},
			"historyTypes":   {"messageAdded", "messageDeleted"},
			"maxResults":     {"500"},
		}
		if token != "" {
			query.Set("pageToken", token)
		}
		data, err := r.get(ctx, "https://gmail.googleapis.com/gmail/v1/users/me/history", query)
		if err != nil {
			var status *StatusError
			if errors.As(err, &status) && status.Code == http.StatusNotFound {
				return InboxChanges{}, ErrHistoryExpired
			}
			return InboxChanges{}, err
		}
		var page struct {
			HistoryID string `json:"historyId"`
			NextToken string `json:"nextPageToken"`
			History   []struct {
				Added   []struct{ Message InboxMessage } `json:"messagesAdded"`
				Deleted []struct{ Message InboxMessage } `json:"messagesDeleted"`
			}
		}
		if json.Unmarshal(data, &page) != nil {
			return InboxChanges{}, errors.New("invalid Gmail history")
		}
		if page.HistoryID != "" {
			if !validHistoryID(page.HistoryID) {
				return InboxChanges{}, errors.New("invalid Gmail history ID")
			}
			changes.HistoryID = page.HistoryID
		}
		for _, entry := range page.History {
			for _, item := range entry.Added {
				if validID(item.Message.ID) && !added[item.Message.ID] {
					added[item.Message.ID] = true
					changes.Added = append(changes.Added, item.Message.ID)
				}
			}
			for _, item := range entry.Deleted {
				if validID(item.Message.ID) && !seen[item.Message.ID] {
					seen[item.Message.ID] = true
					changes.Deleted = append(changes.Deleted, item.Message.ID)
				}
			}
		}
		if page.NextToken == "" || token == page.NextToken || len(seen) > 100000 {
			return changes, nil
		}
		token = page.NextToken
	}
}

func validID(id string) bool {
	return messageID.MatchString(id)
}

func validHistoryID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
