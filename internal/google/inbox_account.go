package google

import (
	"context"
	"encoding/json"
	"errors"
	"net/mail"
	"net/url"
)

// InboxUpdate contiene la identidad de la cuenta o una página de encabezados.
type InboxUpdate struct {
	Account                  string
	Headers                  []*MessageMetadata
	Replace                  bool
	Restored                 int
	CacheIssue               bool
	BodiesTotal, BodiesSaved int
}

// InboxAccount lee solo la dirección del perfil de Gmail.
func (r *Reader) InboxAccount(ctx context.Context) (string, error) {
	data, err := r.get(ctx, "https://gmail.googleapis.com/gmail/v1/users/me/profile", url.Values{"fields": {"emailAddress"}})
	if err != nil {
		return "", err
	}
	var profile struct {
		Address string `json:"emailAddress"`
	}
	if json.Unmarshal(data, &profile) != nil {
		return "", errors.New("invalid Gmail profile")
	}
	address, err := mail.ParseAddress(profile.Address)
	if err != nil || address.Address != profile.Address {
		return "", errors.New("invalid Gmail profile address")
	}
	return address.Address, nil
}
