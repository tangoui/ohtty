package window

import (
	"context"
	"os/exec"
	"time"

	"github.com/ebitengine/purego/objc"
	"github.com/tangoui/tango/sys/appctl"
)

func activateNotificationApp() {
	app := objc.ID(objc.GetClass("NSApplication")).Send(objc.RegisterName("sharedApplication"))
	if app.Send(objc.RegisterName("isActive")) != 0 {
		return
	}
	activate := objc.RegisterName("activate")
	if app.Send(objc.RegisterName("respondsToSelector:"), activate) != 0 {
		app.Send(activate)
	}
	// LaunchServices can activate an existing application even when AppKit
	// declines activation from a background process. Reopen the exact bundle
	// without -n so the short-lived argument relay is not launched again.
	if bundle, err := appctl.MainBundlePath(); err == nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = exec.CommandContext(ctx, "/usr/bin/open", bundle).Run()
		}()
	}
}
