package agenthook

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

const pendingTTL = 10 * time.Minute
const pendingLimit = 128

// Queue only the bounded, parsed hook report. It never saves hook input or
// terminal output, and is scoped to the same private profile as the daemon.
func queuePending(profile ipc.Profile, request ipc.Control) {
	if ipc.Prepare(profile) != nil {
		return
	}
	dir := filepath.Join(profile.Root, "pending-hooks")
	if ipc.Prepare(ipc.Profile{Root: dir}) != nil {
		return
	}
	items, _ := os.ReadDir(dir)
	if len(items) >= pendingLimit {
		for _, item := range items {
			if item.Type().IsRegular() {
				if info, err := item.Info(); err == nil && time.Since(info.ModTime()) >= pendingTTL {
					_ = os.Remove(filepath.Join(dir, item.Name()))
				}
			}
		}
		items, _ = os.ReadDir(dir)
		if len(items) >= pendingLimit {
			return
		}
	}
	request.Hook.Summary = ""
	file, err := os.CreateTemp(dir, ".hook-")
	if err != nil {
		return
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(request)
	if errors.Join(err, file.Close()) == nil {
		_ = os.Rename(file.Name(), file.Name()+".json")
	}
}

func DrainPending(profile ipc.Profile, apply func(ipc.Control)) {
	dir := filepath.Join(profile.Root, "pending-hooks")
	items, err := os.ReadDir(dir)
	if err != nil || ipc.Prepare(ipc.Profile{Root: dir}) != nil {
		return
	}
	type pending struct {
		path     string
		modified time.Time
	}
	var ready []pending
	for _, item := range items {
		if !item.Type().IsRegular() || filepath.Ext(item.Name()) != ".json" {
			continue
		}
		info, err := item.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(dir, item.Name())
		if info.Size() > 4096 || time.Since(info.ModTime()) >= pendingTTL {
			_ = os.Remove(path)
			continue
		}
		ready = append(ready, pending{path, info.ModTime()})
	}
	slices.SortStableFunc(ready, func(a, b pending) int { return a.modified.Compare(b.modified) })
	for _, entry := range ready {
		data, err := os.ReadFile(entry.path)
		var request ipc.Control
		if err == nil && len(data) <= 4096 && json.Unmarshal(data, &request) == nil && request.Op == "notifyEvent" {
			apply(request)
		}
		_ = os.Remove(entry.path)
	}
}
