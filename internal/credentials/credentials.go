// Package credentials stores Google sessions in the operating system keyring.
package credentials

import "github.com/zalando/go-keyring"

var ErrNotFound = keyring.ErrNotFound

type Store interface {
	Get(string) (string, error)
	Set(string, string) error
	Delete(string) error
}

type System struct{}

const service = "mailrail"

func (System) Get(id string) (string, error) { return keyring.Get(service, id) }
func (System) Set(id, value string) error    { return keyring.Set(service, id, value) }
func (System) Delete(id string) error        { return keyring.Delete(service, id) }
