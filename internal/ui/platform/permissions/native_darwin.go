//go:build darwin && !ios

package permissions

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/cstrings"
	"github.com/ebitengine/purego/objc"
	"github.com/tangoui/ohtty/internal/core/platform/permissions"
	"golang.org/x/sys/unix"
)

const Available = true

var darwinMajor = sync.OnceValue(func() int {
	release, err := unix.Sysctl("kern.osrelease")
	if err != nil {
		return 0
	}
	major, _, _ := strings.Cut(release, ".")
	version, _ := strconv.Atoi(major)
	return version
})

func HasLocalNetworkPanel() bool { return darwinMajor() >= 24 } // macOS 15

func OpenSettings(ctx context.Context, panel Panel) error {
	target := string(panel)
	if version := darwinMajor(); version > 0 && version < 22 {
		// Monterey and Big Sur use the older System Preferences pane IDs.
		switch panel {
		case Notifications:
			target = "com.apple.preference.notifications"
		case FullDisk, Automation:
			_, anchor, _ := strings.Cut(target, "?")
			target = "com.apple.preference.security?" + anchor
		case LoginItems:
			target = "com.apple.preferences.users?LoginItems"
		}
	}
	return exec.CommandContext(ctx, "/usr/bin/open", "x-apple.systempreferences:"+target).Run()
}

var loadNotifications = sync.OnceValue(func() bool {
	_, err := purego.Dlopen("/System/Library/Frameworks/UserNotifications.framework/UserNotifications", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	return err == nil
})

func NotificationBundleID() string {
	var id string
	withPool(func() {
		bundle := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("mainBundle"))
		id = cstrings.NSStringToString(bundle.Send(objc.RegisterName("bundleIdentifier")))
	})
	return id
}

func NotificationStatus(ctx context.Context) permissions.Status {
	if !loadNotifications() {
		return permissions.Unknown
	}
	answer := make(chan permissions.Status, 1)
	started := false
	withPool(func() {
		bundle := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("mainBundle"))
		if bundle.Send(objc.RegisterName("bundleIdentifier")) == 0 {
			return // UNUserNotificationCenter requires an app bundle.
		}
		center := objc.ID(objc.GetClass("UNUserNotificationCenter")).Send(objc.RegisterName("currentNotificationCenter"))
		if center == 0 {
			return
		}
		block := objc.NewBlock(func(_ objc.Block, settings objc.ID) {
			status := permissions.Unknown
			if settings != 0 {
				raw := objc.Send[int](settings, objc.RegisterName("authorizationStatus"))
				status = notificationStatus(raw)
			}
			answer <- status
		})
		defer block.Release()
		started = true
		center.Send(objc.RegisterName("getNotificationSettingsWithCompletionHandler:"), block)
	})
	if !started {
		return permissions.Unknown
	}
	select {
	case status := <-answer:
		return status
	case <-ctx.Done():
		return permissions.Unknown
	}
}

func FullDiskStatus() permissions.Status {
	home, err := os.UserHomeDir()
	if err != nil {
		return permissions.Unknown
	}
	// TCC's own database requires Full Disk Access and does not prompt for a
	// narrower Files and Folders grant. Opening it suffices for the probe.
	file, err := os.Open(filepath.Join(home, "Library", "Application Support", "com.apple.TCC", "TCC.db"))
	if err == nil {
		file.Close()
	}
	return diskStatus(err)
}

func AutomationStatus() []permissions.AutomationTarget {
	if !loadAppKit() {
		return nil
	}
	terminals := []permissions.AutomationTarget{
		{Name: "Terminal", BundleID: "com.apple.Terminal"},
		{Name: "iTerm2", BundleID: "com.googlecode.iterm2"},
	}
	var installed []permissions.AutomationTarget
	withPool(func() {
		workspace := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace"))
		for _, target := range terminals {
			bundleID := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), target.BundleID)
			if workspace.Send(objc.RegisterName("URLForApplicationWithBundleIdentifier:"), bundleID) == 0 {
				continue
			}
			target.Status = checkAutomation(target.BundleID)
			installed = append(installed, target)
		}
	})
	return installed
}

var loadAppKit = sync.OnceValue(func() bool {
	_, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	return err == nil
})

// AEAddressDesc is an OSType followed by an aligned handle.
type addressDesc struct {
	kind uint32
	data uintptr
}

type appleEventsAPI struct {
	create    func(uint32, *byte, int, *addressDesc) int32
	dispose   func(*addressDesc) int32
	determine func(*addressDesc, uint32, uint32, bool) int32
}

var appleEvents = sync.OnceValue(func() *appleEventsAPI {
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreServices.framework/Frameworks/AE.framework/AE", purego.RTLD_LAZY)
	if err != nil {
		return nil
	}
	api := &appleEventsAPI{}
	purego.RegisterLibFunc(&api.create, lib, "AECreateDesc")
	purego.RegisterLibFunc(&api.dispose, lib, "AEDisposeDesc")
	purego.RegisterLibFunc(&api.determine, lib, "AEDeterminePermissionToAutomateTarget")
	return api
})

func checkAutomation(bundleID string) permissions.Status {
	api := appleEvents()
	if api == nil {
		return permissions.Unknown
	}
	const bundleIDType = 0x62756e64 // 'bund'
	const wildcard = 0x2a2a2a2a     // '****'
	data := []byte(bundleID)
	var target addressDesc
	if api.create(bundleIDType, &data[0], len(data), &target) != 0 {
		return permissions.Unknown
	}
	defer api.dispose(&target)
	return automationStatus(api.determine(&target, wildcard, wildcard, false))
}

func withPool(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	fn()
}
