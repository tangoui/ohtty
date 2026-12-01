package credentials

import "errors"

var ErrUnavailable = errors.New("系统凭据库不可用")
var ErrMissing = errors.New("该主机尚未保存凭据")
var ErrAccess = errors.New("macOS 钥匙串拒绝访问")

type Store interface {
	Read(id string) (string, error)
	Save(id, value string) error
	Delete(id string) error
}
