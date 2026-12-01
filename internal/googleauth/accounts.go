package googleauth

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"golang.org/x/oauth2"

	"mailrail/internal/credentials"
)

// sessionBook guarda una sesión por cuenta y la cuenta seleccionada.
type sessionBook struct {
	Sessions map[string]json.RawMessage `json:"sessions"`
	Selected string                     `json:"selected"`
}

func accountsKey(cfg *oauth2.Config) string { return profileKey(cfg) + ":accounts" }

func readBook(store credentials.Store, cfg *oauth2.Config) (sessionBook, error) {
	book := sessionBook{Sessions: map[string]json.RawMessage{}}
	raw, err := store.Get(accountsKey(cfg))
	if errors.Is(err, credentials.ErrNotFound) {
		return book, nil
	}
	if err != nil {
		return sessionBook{}, errors.New("could not read Google sign-in from the system keyring")
	}
	if json.Unmarshal([]byte(raw), &book) != nil || book.Sessions == nil {
		return sessionBook{}, errors.New("saved Google sign-in is invalid; run google login again")
	}
	return book, nil
}

func writeBook(store credentials.Store, cfg *oauth2.Config, book sessionBook) error {
	if len(book.Sessions) == 0 {
		if err := store.Delete(accountsKey(cfg)); err != nil && !errors.Is(err, credentials.ErrNotFound) {
			return errors.New("could not remove Google sign-in from the system keyring")
		}
		return nil
	}
	data, err := json.Marshal(book)
	if err != nil || store.Set(accountsKey(cfg), string(data)) != nil {
		return errors.New("could not save Google sign-in to the system keyring")
	}
	return nil
}

// saveAccount conserva la sesión de una cuenta y la deja seleccionada.
func (s Service) saveAccount(cfg *oauth2.Config, address string, token *oauth2.Token) error {
	address = strings.ToLower(strings.TrimSpace(address))
	if address == "" {
		return errors.New("could not identify the Google account")
	}
	book, err := readBook(s.Store, cfg)
	if err != nil {
		return err
	}
	data, err := json.Marshal(token)
	if err != nil {
		return errors.New("could not save Google sign-in to the system keyring")
	}
	book.Sessions[address] = json.RawMessage(data)
	book.Selected = address
	return writeBook(s.Store, cfg, book)
}

// tokenFor devuelve el token de una cuenta o de la seleccionada.
func (s Service) tokenFor(cfg *oauth2.Config, address string) (*oauth2.Token, error) {
	book, err := readBook(s.Store, cfg)
	if err != nil {
		return nil, err
	}
	if address == "" {
		address = book.Selected
	}
	raw, ok := book.Sessions[strings.ToLower(address)]
	if ok {
		var token oauth2.Token
		if json.Unmarshal(raw, &token) != nil {
			return nil, errors.New("saved Google sign-in is invalid; run google login again")
		}
		return &token, nil
	}
	// Sesión previa a las cuentas múltiples: se conserva hasta el próximo acceso.
	stored, err := s.Store.Get(profileKey(cfg))
	if errors.Is(err, credentials.ErrNotFound) {
		return nil, errors.New("no saved Google sign-in")
	}
	if err != nil {
		return nil, errors.New("could not read Google sign-in from the system keyring")
	}
	var token oauth2.Token
	if json.Unmarshal([]byte(stored), &token) != nil {
		return nil, errors.New("saved Google sign-in is invalid; run google login again")
	}
	return &token, nil
}

func (s Service) selectAccount(cfg *oauth2.Config, address string) error {
	book, err := readBook(s.Store, cfg)
	if err != nil {
		return err
	}
	address = strings.ToLower(strings.TrimSpace(address))
	if _, ok := book.Sessions[address]; !ok {
		return errors.New("that Google account is not saved")
	}
	book.Selected = address
	return writeBook(s.Store, cfg, book)
}

func (s Service) savedAccounts(cfg *oauth2.Config) []string {
	book, err := readBook(s.Store, cfg)
	if err != nil {
		return nil
	}
	addresses := make([]string, 0, len(book.Sessions))
	for address := range book.Sessions {
		addresses = append(addresses, address)
	}
	sort.Strings(addresses)
	return addresses
}

func (s Service) removeAccount(cfg *oauth2.Config, address string) error {
	book, err := readBook(s.Store, cfg)
	if err != nil {
		return err
	}
	delete(book.Sessions, address)
	if strings.EqualFold(book.Selected, address) {
		book.Selected = ""
		for remaining := range book.Sessions {
			book.Selected = remaining
			break
		}
	}
	return writeBook(s.Store, cfg, book)
}
