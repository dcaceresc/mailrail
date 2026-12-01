package googleauth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"mailrail/internal/google"
	"mailrail/internal/mailprofile"
)

// CachedDesktopSession amplía la sesión de terminal con copias locales por cuenta.
type CachedDesktopSession struct {
	*DesktopSession
	root       string
	mu         sync.Mutex
	generation uint64
	binding    *mailBinding
}

type mailBinding struct {
	disk    *mailprofile.Account
	address string
	reader  *google.Reader
	mu      sync.Mutex
	pending map[string]chan struct{}
}

// WithMailProfile conecta la sesión de terminal con el directorio del perfil.
func (d *DesktopSession) WithMailProfile(root string) *CachedDesktopSession {
	return &CachedDesktopSession{DesktopSession: d, root: root}
}

func (d *CachedDesktopSession) retire(ctx context.Context) (uint64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	d.generation++
	d.binding = nil
	return d.generation, nil
}

func (d *CachedDesktopSession) Login(ctx context.Context, prompt func(string) error) error {
	if _, err := d.retire(ctx); err != nil {
		return err
	}
	return d.DesktopSession.Login(ctx, prompt)
}

func (d *CachedDesktopSession) bind(ctx context.Context, gen uint64, b *mailBinding) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.generation != gen || ctx.Err() != nil {
		return false
	}
	d.binding = b
	return true
}

// WalkInbox restaura el índice local y reconcilia los IDs con Gmail antes de descargar cuerpos faltantes.
func (d *CachedDesktopSession) WalkInbox(ctx context.Context, yield func(google.InboxUpdate) bool) error {
	gen, err := d.retire(ctx)
	if err != nil {
		return err
	}
	d.DesktopSession.adoptLegacy(ctx)
	reader, err := d.savedReader(ctx)
	if err != nil {
		return err
	}
	profile, identityErr := request(ctx, func() (mailProfile, error) { return readMailProfile(ctx, reader) })
	address := profile.address
	var disk *mailprofile.Account
	var previous []*google.MessageMetadata
	if identityErr == nil {
		disk, err = mailprofile.Open(d.root, profileKey(d.config)+"\x00"+strings.ToLower(address), d.service.Store)
		if err == nil {
			err = disk.RecordIdentity("gmail", strings.ToLower(address))
		}
		if err == nil {
			previous, err = disk.LoadHeaders()
		}
	}
	if identityErr != nil || err != nil || disk == nil {
		if !yield(google.InboxUpdate{Account: address, CacheIssue: true}) {
			return ctx.Err()
		}
		return walkResult(ctx, walkHeaderPages(ctx, reader, nil, func(page, _ []*google.MessageMetadata) bool { return yield(google.InboxUpdate{Headers: page}) }))
	}
	b := &mailBinding{disk: disk, address: address, reader: reader, pending: make(map[string]chan struct{})}
	if !d.bind(ctx, gen, b) {
		return ctx.Err()
	}
	if !yield(google.InboxUpdate{Account: address, Headers: previous, Replace: true, Restored: len(previous)}) {
		return ctx.Err()
	}
	known := make(map[string]*google.MessageMetadata, len(previous))
	for _, m := range previous {
		known[m.ID] = m
	}
	// Con un historial guardado, solo se piden los correos nuevos o borrados.
	state, stateErr := disk.LoadSyncState()
	if stateErr != nil {
		state = ""
	}
	// La marca se guarda antes de recorrer: aunque el recorrido se corte, el
	// próximo arranque consulta solo los cambios y no toda la bandeja.
	if state == "" && profile.history != "" {
		_ = disk.SaveSyncState(profile.history)
	}
	if state != "" {
		handled, syncErr := d.syncIncremental(ctx, reader, disk, b, previous, known, state, yield)
		if syncErr != nil {
			return walkResult(ctx, syncErr)
		}
		if handled {
			return ctx.Err()
		}
	}
	var current []*google.MessageMetadata
	checkpoint := append([]*google.MessageMetadata(nil), previous...)
	progress := bodySyncProgress{}
	err = walkHeaderPages(ctx, reader, known, func(page, added []*google.MessageMetadata) bool {
		if ctx.Err() != nil {
			return false
		}
		current = append(current, page...)
		if len(added) > 0 {
			checkpoint = append(checkpoint, added...)
			if disk.SaveHeaders(checkpoint) != nil {
				progress.issue = true
			}
			if !yield(google.InboxUpdate{Headers: added, CacheIssue: progress.issue}) {
				return false
			}
		}
		return d.syncBodyPage(ctx, b, page, &progress, yield)
	})
	if err != nil {
		return walkResult(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !sameInboxOrder(checkpoint, current) && disk.SaveHeaders(current) != nil {
		progress.issue = true
	}
	if profile.history != "" {
		_ = disk.SaveSyncState(profile.history)
	}
	yield(google.InboxUpdate{Headers: current, Replace: true, CacheIssue: progress.issue})
	return ctx.Err()
}

type mailProfile struct {
	address, history string
}

func readMailProfile(ctx context.Context, reader *google.Reader) (mailProfile, error) {
	address, history, err := reader.InboxProfile(ctx)
	return mailProfile{address: address, history: history}, err
}

// syncIncremental aplica cambios del historial; devuelve handled=false si
// Gmail ya no conserva ese historial y hace falta recorrer la bandeja.
func (d *CachedDesktopSession) syncIncremental(ctx context.Context, reader *google.Reader, disk *mailprofile.Account, b *mailBinding, previous []*google.MessageMetadata, known map[string]*google.MessageMetadata, start string, yield func(google.InboxUpdate) bool) (bool, error) {
	changes, err := request(ctx, func() (google.InboxChanges, error) { return reader.InboxChanges(ctx, start) })
	if errors.Is(err, google.ErrHistoryExpired) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	removed := make(map[string]bool, len(changes.Deleted))
	for _, id := range changes.Deleted {
		removed[id] = true
	}
	var added []*google.MessageMetadata
	for _, id := range changes.Added {
		if known[id] != nil || removed[id] {
			continue
		}
		metadata, err := request(ctx, func() (google.MessageMetadata, error) { return reader.MessageMetadata(ctx, id) })
		if err != nil {
			if ctx.Err() != nil {
				return true, ctx.Err()
			}
			continue
		}
		metadata.ID = id
		known[id] = &metadata
		added = append(added, &metadata)
	}
	current := make([]*google.MessageMetadata, 0, len(previous)+len(added))
	for i := len(added) - 1; i >= 0; i-- {
		current = append(current, added[i])
	}
	for _, m := range previous {
		if !removed[m.ID] {
			current = append(current, m)
		}
	}
	issue := false
	if disk.SaveHeaders(current) != nil {
		issue = true
	}
	if changes.HistoryID != "" && disk.SaveSyncState(changes.HistoryID) != nil {
		issue = true
	}
	if !yield(google.InboxUpdate{Headers: current, Replace: true, CacheIssue: issue}) {
		return true, ctx.Err()
	}
	progress := bodySyncProgress{issue: issue}
	if !d.syncMissingBodies(ctx, b, current, added, &progress, yield) {
		return true, ctx.Err()
	}
	return true, ctx.Err()
}

// syncMissingBodies completa solo los cuerpos que faltan en disco: primero los
// mensajes nuevos y luego los ya conocidos que nunca se descargaron.
func (d *CachedDesktopSession) syncMissingBodies(ctx context.Context, b *mailBinding, current, added []*google.MessageMetadata, p *bodySyncProgress, yield func(google.InboxUpdate) bool) bool {
	p.total = len(current)
	queued := make(map[string]bool, len(current))
	var pending []string
	for _, group := range [][]*google.MessageMetadata{added, current} {
		for _, m := range group {
			if ctx.Err() != nil {
				return false
			}
			if queued[m.ID] {
				continue
			}
			queued[m.ID] = true
			if b.disk.HasBody(m.ID) {
				p.saved++
				continue
			}
			pending = append(pending, m.ID)
		}
	}
	emit := func() bool {
		return yield(google.InboxUpdate{BodiesTotal: p.total, BodiesSaved: p.saved, CacheIssue: p.issue})
	}
	if !emit() {
		return false
	}
	for i, id := range pending {
		if ctx.Err() != nil || p.blocked {
			return false
		}
		_, saved, err := d.loadLocalOrRemote(ctx, b, id)
		if ctx.Err() != nil {
			return false
		}
		if saved {
			p.saved++
		} else {
			p.issue = true
		}
		var status *google.StatusError
		if errors.As(err, &status) && (status.Code == http.StatusUnauthorized || status.Code == http.StatusForbidden || status.Code == http.StatusTooManyRequests || status.Code >= 500) {
			p.blocked = true
			return emit()
		}
		if i == len(pending)-1 || (i+1)%10 == 0 {
			if !emit() {
				return false
			}
		}
	}
	return true
}

func sameInboxOrder(a, b []*google.MessageMetadata) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID {
			return false
		}
	}
	return true
}

type bodySyncProgress struct {
	total, saved   int
	issue, blocked bool
}

// syncBodyPage guarda cada cuerpo antes de avanzar a otra página de Gmail.
func (d *CachedDesktopSession) syncBodyPage(ctx context.Context, b *mailBinding, page []*google.MessageMetadata, p *bodySyncProgress, yield func(google.InboxUpdate) bool) bool {
	if len(page) == 0 {
		return ctx.Err() == nil
	}
	p.total += len(page)
	var missing []string
	for _, m := range page {
		if ctx.Err() != nil {
			return false
		}
		if b.disk.HasBody(m.ID) {
			p.saved++
		} else if !p.blocked {
			missing = append(missing, m.ID)
		}
	}
	emit := func() bool {
		return yield(google.InboxUpdate{BodiesTotal: p.total, BodiesSaved: p.saved, CacheIssue: p.issue})
	}
	if !emit() {
		return false
	}
	for i, id := range missing {
		if ctx.Err() != nil {
			return false
		}
		_, saved, err := d.loadLocalOrRemote(ctx, b, id)
		if ctx.Err() != nil {
			return false
		}
		if saved {
			p.saved++
		} else {
			p.issue = true
		}
		var status *google.StatusError
		if errors.As(err, &status) && (status.Code == http.StatusUnauthorized || status.Code == http.StatusForbidden || status.Code == http.StatusTooManyRequests || status.Code >= 500) {
			p.blocked = true
			return emit()
		}
		if i == len(missing)-1 || (i+1)%10 == 0 {
			if !emit() {
				return false
			}
		}
	}
	return true
}

// RefreshBody vuelve a leer un único mensaje desde Gmail y actualiza su copia local.
func (d *CachedDesktopSession) RefreshBody(ctx context.Context, id string) (google.FormattedMessage, error) {
	d.mu.Lock()
	b := d.binding
	d.mu.Unlock()
	if b == nil {
		return google.FormattedMessage{}, errors.New("mail account is not verified")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, err := request(ctx, func() (google.FormattedMessage, error) { return b.reader.ReadFormattedMessage(ctx, id) })
	if err != nil {
		return google.FormattedMessage{}, err
	}
	_ = b.disk.SaveBody(id, body)
	return body, nil
}

// ReadFormattedMessage prefiere el cuerpo local de la cuenta verificada en esta sesión.
func (d *CachedDesktopSession) ReadFormattedMessage(ctx context.Context, id string) (google.FormattedMessage, error) {
	d.mu.Lock()
	b := d.binding
	d.mu.Unlock()
	if b == nil {
		return d.DesktopSession.ReadFormattedMessage(ctx, id)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, _, err := d.loadLocalOrRemote(ctx, b, id)
	return body, err
}

func (d *CachedDesktopSession) loadLocalOrRemote(ctx context.Context, b *mailBinding, id string) (google.FormattedMessage, bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return google.FormattedMessage{}, false, err
		}
		if body, ok, err := b.disk.LoadBody(id); err == nil && ok {
			return body, true, nil
		}
		b.mu.Lock()
		if active := b.pending[id]; active != nil {
			b.mu.Unlock()
			select {
			case <-ctx.Done():
				return google.FormattedMessage{}, false, ctx.Err()
			case <-active:
				continue
			}
		}
		active := make(chan struct{})
		b.pending[id] = active
		reader := b.reader
		b.mu.Unlock()
		defer func() { b.mu.Lock(); delete(b.pending, id); close(active); b.mu.Unlock() }()
		// Un lector paralelo pudo terminar entre la verificación y la reserva.
		if body, ok, err := b.disk.LoadBody(id); err == nil && ok {
			return body, true, nil
		}
		body, err := request(ctx, func() (google.FormattedMessage, error) { return reader.ReadFormattedMessage(ctx, id) })
		var status *google.StatusError
		if errors.As(err, &status) && status.Code == http.StatusUnauthorized && ctx.Err() == nil {
			if fresh, freshErr := d.savedReader(ctx); freshErr == nil {
				if address, identityErr := fresh.InboxAccount(ctx); identityErr == nil && strings.EqualFold(address, b.address) {
					b.mu.Lock()
					b.reader = fresh
					b.mu.Unlock()
					body, err = request(ctx, func() (google.FormattedMessage, error) { return fresh.ReadFormattedMessage(ctx, id) })
				}
			}
		}
		if err != nil {
			return google.FormattedMessage{}, false, err
		}
		if err := ctx.Err(); err != nil {
			return google.FormattedMessage{}, false, err
		}
		return body, b.disk.SaveBody(id, body) == nil, nil
	}
}
