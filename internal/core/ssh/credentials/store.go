package credentials

import "github.com/tangoui/ohtty/internal/core/i18n"

var ErrUnavailable = i18n.NewError("backend.credentialStoreUnavailable")
var ErrMissing = i18n.NewError("backend.credentialMissing")
var ErrAccess = i18n.NewError("backend.keychainDenied")

type Store interface {
	Read(id string) (string, error)
	Save(id, value string) error
	Delete(id string) error
}
