// Package mailprofile conserva copias locales cifradas de la bandeja.
package mailprofile

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"mailrail/internal/credentials"
	"mailrail/internal/google"
)

const (
	identityFile  = "profile.gcm"
	envelope      = "MRP1"
	indexFile     = "inbox.gcm"
	maxIndexBytes = 64 << 20
	maxBodyBytes  = 8 << 20
)

type Account struct {
	root, account string
	aead          cipher.AEAD
}

// Open abre el espacio de una cuenta y obtiene su clave desde el llavero.
func Open(root, namespace string, keys credentials.Store) (*Account, error) {
	if root == "" || namespace == "" || keys == nil {
		return nil, errors.New("mail profile configuration is incomplete")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(root); err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("mail profile is not a regular directory")
	}
	id := digest(namespace)
	scope := filepath.Join("v1", id)
	parent, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if err = parent.MkdirAll(scope, 0700); err != nil {
		return nil, err
	}
	dir, err := parent.OpenRoot(scope)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	key, err := loadKey(dir, keys, "mailrail:mail-profile:v1:"+id)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Account{root: root, account: scope, aead: aead}, nil
}

func loadKey(dir *os.Root, keys credentials.Store, id string) ([]byte, error) {
	value, err := keys.Get(id)
	if errors.Is(err, credentials.ErrNotFound) {
		const lock = "key-setup.lock"
		file, lockErr := dir.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if lockErr != nil {
			return nil, errors.New("mail profile key setup is unavailable")
		}
		_ = file.Close()
		defer dir.Remove(lock)
		value, err = keys.Get(id)
		if errors.Is(err, credentials.ErrNotFound) {
			files, e := dir.Open(".")
			if e != nil {
				return nil, e
			}
			names, e := files.Readdirnames(-1)
			_ = files.Close()
			if e != nil {
				return nil, e
			}
			if len(names) != 1 || names[0] != lock {
				return nil, errors.New("existing mail profile has no credential-store key")
			}
			key := make([]byte, 32)
			if _, e = rand.Read(key); e != nil {
				return nil, e
			}
			defer clear(key)
			value = base64.RawStdEncoding.EncodeToString(key)
			err = keys.Set(id, value)
		}
	}
	if err != nil {
		return nil, errors.New("mail profile key is unavailable in the credential store")
	}
	key, err := base64.RawStdEncoding.DecodeString(value)
	if err != nil || len(key) != 32 {
		clear(key)
		return nil, errors.New("mail profile key is invalid")
	}
	return key, nil
}

func digest(s string) string    { hash := sha256.Sum256([]byte(s)); return hex.EncodeToString(hash[:]) }
func bodyFile(id string) string { return "b-" + digest(id) + ".gcm" }
func (a *Account) directory() (*os.Root, error) {
	base, err := os.OpenRoot(a.root)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	return base.OpenRoot(a.account)
}
func (a *Account) associated(name string) []byte {
	return []byte(envelope + "\x00" + filepath.ToSlash(a.account) + "\x00" + name)
}

// RecordIdentity guarda el proveedor y la dirección verificada, sin credenciales.
func (a *Account) RecordIdentity(provider, address string) error {
	if provider == "" || address == "" {
		return errors.New("incomplete mail profile identity")
	}
	type identity struct{ Provider, Address string }
	want := identity{provider, address}
	var old identity
	found, err := a.read(identityFile, 4096, &old)
	if err != nil {
		return err
	}
	if found {
		if old != want {
			return errors.New("mail profile identity mismatch")
		}
		return nil
	}
	return a.write(identityFile, 4096, want)
}

// SaveSyncState recuerda hasta qué historial de Gmail se sincronizó la cuenta.
func (a *Account) SaveSyncState(historyID string) error {
	return a.write("sync.gcm", 4096, struct{ HistoryID string }{historyID})
}

// LoadSyncState devuelve el historial guardado o vacío si aún no existe.
func (a *Account) LoadSyncState() (string, error) {
	var state struct{ HistoryID string }
	found, err := a.read("sync.gcm", 4096, &state)
	if err != nil || !found {
		return "", err
	}
	return state.HistoryID, nil
}

// LoadHeaders recupera el orden y los encabezados de la última sincronización.
func (a *Account) LoadHeaders() ([]*google.MessageMetadata, error) {
	var messages []*google.MessageMetadata
	_, err := a.read(indexFile, maxIndexBytes, &messages)
	if err == nil {
		err = validateHeaders(messages)
	}
	return messages, err
}

// SaveHeaders actualiza el índice sin exponer un archivo parcialmente escrito.
func (a *Account) SaveHeaders(messages []*google.MessageMetadata) error {
	if err := validateHeaders(messages); err != nil {
		return err
	}
	return a.write(indexFile, maxIndexBytes, messages)
}

func validateHeaders(messages []*google.MessageMetadata) error {
	seen := make(map[string]bool, len(messages))
	for _, m := range messages {
		if m == nil || !validID(m.ID) || seen[m.ID] {
			return errors.New("invalid cached inbox headers")
		}
		seen[m.ID] = true
	}
	return nil
}

func validID(id string) bool {
	if len(id) < 1 || len(id) > 256 {
		return false
	}
	return strings.IndexFunc(id, func(r rune) bool {
		return !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	}) < 0
}

// LoadBody recupera un cuerpo y verifica su autenticidad antes de devolverlo.
func (a *Account) LoadBody(id string) (google.FormattedMessage, bool, error) {
	var msg google.FormattedMessage
	if !validID(id) {
		return msg, false, errors.New("invalid cached message ID")
	}
	found, err := a.read(bodyFile(id), maxBodyBytes, &msg)
	return msg, found, err
}

// HasBody comprueba si ya existe un cuerpo local sin cargarlo entero.
func (a *Account) HasBody(id string) bool {
	if !validID(id) {
		return false
	}
	dir, err := a.directory()
	if err != nil {
		return false
	}
	defer dir.Close()
	info, err := dir.Lstat(bodyFile(id))
	return err == nil && info.Mode().IsRegular() && info.Size() >= int64(len(envelope)+a.aead.Overhead()) && info.Size() <= maxBodyBytes
}

// SaveBody persiste las alternativas de texto y HTML con autenticación por mensaje.
func (a *Account) SaveBody(id string, msg google.FormattedMessage) error {
	if !validID(id) {
		return errors.New("invalid cached message ID")
	}
	return a.write(bodyFile(id), maxBodyBytes, msg)
}

func (a *Account) read(name string, limit int, dst any) (bool, error) {
	dir, err := a.directory()
	if err != nil {
		return false, err
	}
	defer dir.Close()
	info, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return false, errors.New("invalid mail profile file size or type")
	}
	f, err := dir.Open(name)
	if err != nil {
		return false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return false, err
	}
	if len(data) > limit || !bytes.HasPrefix(data, []byte(envelope)) {
		return false, errors.New("invalid mail profile file")
	}
	plaintext, err := a.aead.Open(nil, nil, data[len(envelope):], a.associated(name))
	if err != nil {
		return false, errors.New("mail profile authentication failed")
	}
	defer clear(plaintext)
	if json.Unmarshal(plaintext, dst) != nil {
		return false, errors.New("invalid mail profile data")
	}
	return true, nil
}

func (a *Account) write(name string, limit int, value any) error {
	var plain bytes.Buffer
	encoder := json.NewEncoder(&plain)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return err
	}
	defer clear(plain.Bytes())
	if plain.Len()+len(envelope)+a.aead.Overhead() > limit {
		return errors.New("mail profile file exceeds its size limit")
	}
	encrypted := a.aead.Seal([]byte(envelope), nil, plain.Bytes(), a.associated(name))
	dir, err := a.directory()
	if err != nil {
		return err
	}
	defer dir.Close()
	temporary := "write-" + rand.Text() + ".tmp"
	f, err := dir.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(temporary)
	if _, err = f.Write(encrypted); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return dir.Rename(temporary, name)
}
