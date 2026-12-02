//go:build !darwin

package migrate

import "github.com/tangoui/ohtty/internal/ipc"

func RemoveOldLoginItem() error                { return nil }
func NotifyAfterMigration(ipc.Profile, func()) {}
