//go:build !darwin

package main

import "github.com/tangoui/ohtty/internal/ipc"

func removeOldLoginItem() error                { return nil }
func notifyAfterMigration(ipc.Profile, func()) {}
