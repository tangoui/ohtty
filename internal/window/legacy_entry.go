package window

import (
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/tangoui/ohtty/internal/legacyapp"
	"github.com/tangoui/tango/ui"
)

type legacyEntrySettings struct {
	status  legacyapp.Status
	checked time.Time
	busy    bool
	err     string
}

func (w *Window) legacyEntrySettings(c *ui.Context) {
	if runtime.GOOS != "darwin" || w.manager.profile.Scope != "" {
		return
	}
	entry := &w.legacyEntry
	if !entry.busy && time.Since(entry.checked) > time.Second {
		w.refreshLegacyEntry(false)
	}
	if !entry.status.Installed {
		return
	}
	settingsGroup(c, "旧版兼容",
		func() {
			message := fmt.Sprintf("旧入口仍被 %d 个旧会话使用", entry.status.Sessions)
			if entry.err != "" {
				message = entry.err
			} else if entry.status.Sessions == 0 && !entry.status.CanRemove {
				message += "。迁移 Claude 和 Codex 钩子后可移除。"
			}
			settingsRow(c, "旧入口", message, func() {
				if entry.status.CanRemove && ui.Button(c, "移除兼容入口").Small().Danger().Disabled(entry.busy).Clicked() {
					w.refreshLegacyEntry(true)
				}
			})
		},
	)
}

func (w *Window) refreshLegacyEntry(remove bool) {
	w.legacyEntry.busy = true
	go func() {
		home, homeErr := os.UserHomeDir()
		executable, exeErr := os.Executable()
		var status legacyapp.Status
		err := homeErr
		if err == nil {
			err = exeErr
		}
		if err == nil && remove {
			err = legacyapp.Remove(home, executable)
		}
		if homeErr == nil && exeErr == nil {
			var checkErr error
			status, checkErr = legacyapp.Check(home, executable)
			if err == nil {
				err = checkErr
			}
		}
		w.post(func() {
			w.legacyEntry = legacyEntrySettings{status: status, checked: time.Now()}
			if err != nil {
				w.legacyEntry.err = err.Error()
			}
			w.invalidate()
		})
	}()
}
