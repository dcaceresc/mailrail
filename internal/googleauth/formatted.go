package googleauth

import (
	"context"
	"time"

	"mailrail/internal/google"
)

// ReadFormattedMessage lee un mensaje con la sesión de Gmail de solo lectura.
func (d DesktopSession) ReadFormattedMessage(ctx context.Context, id string) (google.FormattedMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	reader, err := d.savedReader(ctx)
	if err != nil {
		return google.FormattedMessage{}, err
	}
	return reader.ReadFormattedMessage(ctx, id)
}
