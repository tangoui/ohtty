//go:build !darwin

package migrate

import "errors"

func InstallCompat([]string) error { return errors.New("the compatibility bundle requires macOS") }
