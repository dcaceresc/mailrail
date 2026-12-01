package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"mime"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

type bodyPart struct {
	MIMEType, Filename string
	Headers            []struct{ Name, Value string }
	Body               struct{ Data, AttachmentID string }
	Parts              []bodyPart
}

// MessageBody devuelve el texto legible del mensaje sin descargar adjuntos ni recursos externos.
func (r *Reader) MessageBody(ctx context.Context, id string) (string, error) {
	if !messageID.MatchString(id) {
		return "", errors.New("invalid Gmail message ID")
	}
	data, err := r.get(ctx, gmailInbox+"/"+id, url.Values{"format": {"full"}, "fields": {"id,payload"}})
	if err != nil {
		return "", err
	}
	var msg struct {
		ID      string
		Payload *bodyPart
	}
	if json.Unmarshal(data, &msg) != nil || msg.ID != id || msg.Payload == nil {
		return "", errors.New("invalid Gmail message body")
	}
	plain, rich := findBody(*msg.Payload)
	for _, choice := range []*bodyPart{plain, rich} {
		if choice == nil {
			continue
		}
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(choice.Body.Data, "="))
		if err != nil {
			return "", errors.New("invalid Gmail body encoding")
		}
		text := string(raw)
		if choice == rich {
			text = htmlText(text)
		}
		if strings.TrimSpace(text) != "" {
			return text, nil
		}
	}
	return "", nil
}

func findBody(part bodyPart) (plain, rich *bodyPart) {
	if part.Filename != "" || part.Body.AttachmentID != "" {
		return nil, nil
	}
	for _, h := range part.Headers {
		if strings.EqualFold(h.Name, "Content-Disposition") {
			disposition, _, _ := mime.ParseMediaType(h.Value)
			if disposition == "attachment" || strings.HasPrefix(strings.ToLower(strings.TrimSpace(h.Value)), "attachment") {
				return nil, nil
			}
		}
	}
	kind := strings.ToLower(part.MIMEType)
	switch {
	case kind == "text/plain" && part.Body.Data != "":
		return &part, nil
	case kind == "text/html" && part.Body.Data != "":
		return nil, &part
	case strings.HasPrefix(kind, "multipart/"):
		for i, child := range part.Parts {
			if kind == "multipart/related" && i > 0 {
				break
			}
			p, h := findBody(child)
			if plain == nil {
				plain = p
			}
			if rich == nil {
				rich = h
			}
			if plain != nil && rich != nil {
				break
			}
		}
	}
	return plain, rich
}

func htmlText(raw string) string {
	z := html.NewTokenizer(strings.NewReader(raw))
	var out, line strings.Builder
	var hidden string
	space := false
	breakLine := func() {
		if line.Len() != 0 {
			if out.Len() != 0 {
				out.WriteByte('\n')
			}
			out.WriteString(line.String())
			line.Reset()
		}
		space = false
	}
	for {
		kind := z.Next()
		switch kind {
		case html.ErrorToken:
			breakLine()
			return out.String()
		case html.TextToken:
			if hidden != "" {
				continue
			}
			raw := string(z.Text())
			words := strings.Fields(raw)
			if len(words) == 0 {
				space = space || raw != ""
				continue
			}
			if line.Len() != 0 && (space || !strings.HasPrefix(raw, words[0])) {
				line.WriteByte(' ')
			}
			line.WriteString(strings.Join(words, " "))
			space = !strings.HasSuffix(raw, words[len(words)-1])
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			tag, _ := z.TagName()
			name := string(tag)
			if hidden != "" {
				if name == hidden && kind == html.EndTagToken {
					hidden = ""
				}
				continue
			}
			if kind == html.StartTagToken {
				switch name {
				case "script", "style", "head", "template", "noscript":
					hidden = name
					continue
				}
			}
			switch name {
			case "p", "div", "br", "hr", "li", "tr", "table", "section", "article", "blockquote", "pre", "h1", "h2", "h3", "h4", "h5", "h6":
				breakLine()
			case "td", "th":
				space = true
			}
		}
	}
}
