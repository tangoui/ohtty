package window

import (
	"os/exec"

	"github.com/ebitengine/purego/cstrings"
	"github.com/ebitengine/purego/objc"
)

func installedFileEditors() []fileApplication {
	workspace := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace"))
	lookup := objc.RegisterName("URLForApplicationWithBundleIdentifier:")
	var result []fileApplication
	for _, app := range []fileApplication{{"VS Code", "com.microsoft.VSCode"}, {"Cursor", "com.todesktop.230313mzl4w4u92"}, {"Zed", "dev.zed.Zed"}} {
		if workspace.Send(lookup, fileAppNSString(app.target)) != 0 {
			result = append(result, app)
		}
	}
	return result
}

func fileDefaultBrowser() string {
	workspace := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace"))
	url := objc.ID(objc.GetClass("NSURL")).Send(objc.RegisterName("URLWithString:"), fileAppNSString("https://example.invalid"))
	app := workspace.Send(objc.RegisterName("URLForApplicationToOpenURL:"), url)
	bundle := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("bundleWithURL:"), app)
	return cstrings.NSStringToString(bundle.Send(objc.RegisterName("bundleIdentifier")))
}

func fileAppNSString(content string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), content)
}

func fileApplicationCommand(target, path string) *exec.Cmd {
	return exec.Command("/usr/bin/open", "-b", target, "--", path)
}
