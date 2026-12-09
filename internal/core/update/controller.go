package update

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/service/updater"
)

const checkInterval = 4 * time.Hour
const idleInterval = 5 * time.Minute

type Mode string

const (
	Notify Mode = "notify"
	Auto   Mode = "auto"
	Off    Mode = "off"
)

type Snapshot struct {
	Mode    Mode
	Version string
	Notes   string
	Error   string
	Phase   string
	Checked bool
	Skipped bool
}

type prefs struct {
	Mode Mode   `json:"mode"`
	Skip string `json:"skip,omitempty"`
}

type installFailure struct {
	Version        string
	Message        string
	MessageEnglish string `json:",omitempty"`
}

func (f installFailure) text() string {
	if f.MessageEnglish != "" && i18n.Current() == i18n.English {
		return f.MessageEnglish
	}
	return f.Message
}

type command struct {
	action string
	mode   Mode
}

type Controller struct {
	view     atomic.Pointer[Snapshot]
	commands chan command
	wake     chan struct{}
	cancel   context.CancelFunc
}

func NewController(bundle, version string, profile ipc.Profile, notify, quit func()) *Controller {
	if runtime.GOOS != "darwin" || bundle == "" {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &Controller{commands: make(chan command, 8), wake: make(chan struct{}, 1), cancel: cancel}
	c.view.Store(&Snapshot{Mode: Notify})
	go c.run(ctx, bundle, version, profile, notify, quit)
	return c
}

func (c *Controller) Close()             { c.cancel() }
func (c *Controller) Snapshot() Snapshot { return *c.view.Load() }
func (c *Controller) Check()             { c.send(command{action: "check"}) }
func (c *Controller) Install()           { c.send(command{action: "install"}) }
func (c *Controller) Later()             { c.send(command{action: "later"}) }
func (c *Controller) Skip()              { c.send(command{action: "skip"}) }
func (c *Controller) SetMode(mode Mode)  { c.send(command{action: "mode", mode: mode}) }

func (c *Controller) send(cmd command) {
	select {
	case c.commands <- cmd:
	default:
	}
}

func (c *Controller) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func checkDue(last, now time.Time) bool {
	// Use wall time. macOS monotonic timers can stop during sleep.
	return last.IsZero() || now.Round(0).Sub(last.Round(0)) >= checkInterval || now.Before(last)
}

type operation struct {
	release *updater.Release
	stage   string
	err     error
}

func (c *Controller) run(ctx context.Context, bundle, version string, profile ipc.Profile, notify, quit func()) {
	dir := filepath.Join(profile.Root, "updates")
	prefPath := filepath.Join(dir, "preferences.json")
	var settings prefs
	if data, err := os.ReadFile(prefPath); err == nil {
		_ = json.Unmarshal(data, &settings)
	}
	if settings.Mode != Off && settings.Mode != Auto {
		settings.Mode = Notify
	}
	var report installFailure
	if data, err := os.ReadFile(filepath.Join(dir, "failure")); err == nil {
		_ = json.Unmarshal(data, &report)
	}
	view := Snapshot{Mode: settings.Mode, Error: report.text()}
	publish := func() {
		state := view
		c.view.Store(&state)
		notify()
	}
	publish()
	var release *updater.Release
	var last time.Time
	var stage string
	var paused, manualInstall, retry, failed bool
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	defer func() { discardStage(stage) }()
	results := make(chan operation)
	var stop context.CancelFunc
	start := func(phase string, work func(context.Context) operation) {
		var workCtx context.Context
		workCtx, stop = context.WithCancel(ctx)
		view.Phase, view.Error = phase, ""
		publish()
		go func() {
			result := work(workCtx)
			select {
			case results <- result:
			case <-ctx.Done():
				discardStage(result.stage)
			}
		}()
	}
	clearStage := func() {
		discardStage(stage)
		stage = ""
	}
	save := func(next prefs) {
		data, err := json.Marshal(next)
		if err == nil {
			err = writeState(prefPath, data)
		}
		if err != nil {
			view.Error = i18n.ErrorText(i18n.Current(), err)
			return
		}
		settings = next
		view.Mode = settings.Mode
		view.Skipped = settings.Skip != "" && settings.Skip == view.Version
	}
	for {
		if view.Phase == "" {
			switch {
			case settings.Mode != Off && (retry || checkDue(last, time.Now())):
				if !retry {
					paused = false
				}
				last, retry = time.Now(), false
				start("checking", func(ctx context.Context) operation {
					source := newSource(ManifestURL, PublicKey, version, dir)
					found, err := checkRelease(ctx, source)
					return operation{release: found, err: err}
				})
			case release != nil && !view.Skipped && !failed &&
				(manualInstall || (settings.Mode == Auto && !paused && release.Version != report.Version)):
				found := release
				if stage == "" {
					start("downloading", func(ctx context.Context) operation {
						source := newSource(ManifestURL, PublicKey, version, dir)
						path, err := downloadBundle(ctx, source, found, bundle)
						return operation{stage: path, err: err}
					})
				} else if manualInstall || systemIdle() >= idleInterval {
					view.Phase = "installing"
					publish()
					err := beginInstall(ctx, stage, bundle, version, release.Version, profile)
					if err == nil {
						stage = "" // The detached installer now owns the staged bundle.
						quit()
						return
					}
					view.Phase, view.Error, failed, manualInstall = "", i18n.ErrorText(i18n.Current(), err), true, false
					publish()
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-c.wake:
		case cmd := <-c.commands:
			switch cmd.action {
			case "check":
				retry = settings.Mode != Off && view.Phase != "checking"
			case "install":
				if settings.Mode != Off && release != nil && !view.Skipped {
					manualInstall, failed = true, false
				}
			case "later":
				paused, manualInstall = true, false
			case "skip":
				if view.Version != "" {
					next := settings
					next.Skip = view.Version
					save(next)
					manualInstall = false
					if view.Skipped {
						if view.Phase == "downloading" {
							stop()
						}
						clearStage()
					}
				}
			case "mode":
				if cmd.mode != settings.Mode {
					next := settings
					next.Mode = cmd.mode
					save(next)
					if settings.Mode == cmd.mode {
						paused, failed, manualInstall = false, false, false
						if settings.Mode != Auto && view.Phase == "downloading" || settings.Mode == Off && view.Phase == "checking" {
							stop()
						}
						if settings.Mode == Off {
							release, last = nil, time.Time{}
							view.Version, view.Notes, view.Skipped, view.Checked = "", "", false, false
							clearStage()
						}
					}
				}
			}
			publish()
		case result := <-results:
			stop()
			phase := view.Phase
			view.Phase = ""
			if result.err != nil && !errors.Is(result.err, context.Canceled) {
				view.Error = i18n.ErrorText(i18n.Current(), result.err)
				failed = phase == "downloading"
				manualInstall = false
			}
			if settings.Mode != Off && result.err == nil {
				switch phase {
				case "checking":
					if release == nil || result.release == nil || release.Version != result.release.Version {
						clearStage()
						paused = false
					}
					failed = false
					release = result.release
					view.Checked = true
					view.Version, view.Notes, view.Skipped = "", "", false
					if release != nil {
						view.Version, view.Notes = release.Version, release.Notes
						view.Skipped = settings.Skip == release.Version
						if release.Version == report.Version {
							view.Error = report.text()
						}
					}
				case "downloading":
					if settings.Mode == Auto && !view.Skipped || manualInstall {
						stage = result.stage
						result.stage = ""
					}
				}
			}
			discardStage(result.stage)
			publish()
		}
	}
}

func writeState(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".state-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
