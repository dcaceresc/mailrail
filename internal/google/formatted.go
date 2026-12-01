package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

// FormattedMessage contiene las alternativas de texto y HTML incorporadas al mensaje.
type FormattedMessage struct {
	HTML string `json:"html"`
	Text string `json:"text"`
}

// ReadFormattedMessage lee las alternativas del cuerpo sin solicitar adjuntos.
func (r *Reader) ReadFormattedMessage(ctx context.Context, id string) (FormattedMessage, error) {
	if !messageID.MatchString(id) {
		return FormattedMessage{}, errors.New("invalid Gmail message ID")
	}
	data, err := r.get(ctx, gmailInbox+"/"+id, url.Values{"format": {"full"}, "fields": {"id,payload"}})
	if err != nil {
		return FormattedMessage{}, err
	}
	var message struct {
		ID      string
		Payload *bodyPart
	}
	if json.Unmarshal(data, &message) != nil || message.ID != id || message.Payload == nil {
		return FormattedMessage{}, errors.New("invalid Gmail message body")
	}
	plain, rich := findBody(*message.Payload)
	decode := func(p *bodyPart) (string, error) {
		if p == nil {
			return "", nil
		}
		b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(p.Body.Data, "="))
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	text, textErr := decode(plain)
	styled, htmlErr := decode(rich)
	if (textErr != nil || htmlErr != nil) && strings.TrimSpace(text) == "" && strings.TrimSpace(styled) == "" {
		return FormattedMessage{}, errors.New("invalid Gmail body encoding")
	}
	if htmlErr != nil {
		styled = ""
	}
	if textErr != nil {
		text = ""
	}
	return FormattedMessage{HTML: styled, Text: text}, nil
}
