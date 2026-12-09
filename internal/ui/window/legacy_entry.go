package window

import (
	"os"
	"runtime"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/legacyapp"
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
	settingsGroup(c, i18n.Text("legacyEntry.section"),
		func() {
			message := i18n.Count("legacyEntry.activeSessions", entry.status.Sessions)
			if entry.err != "" {
				message = entry.err
			} else if entry.status.Sessions == 0 && !entry.status.CanRemove {
				message += i18n.Text("legacyEntry.migrateHooks")
			}
			settingsRow(c, i18n.Text("legacyEntry.label"), message, func() {
				if entry.status.CanRemove && ui.Button(c, i18n.Text("legacyEntry.remove")).Small().Danger().Disabled(entry.busy).Clicked() {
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
