package migrate

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/tangoui/ohtty/internal/core/legacyapp"
	"golang.org/x/sys/unix"
)

const shimPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key><string>ohssh</string>
  <key>CFBundleIdentifier</key><string>` + legacyapp.BundleID + `</string>
  <key>CFBundleName</key><string>ohtty 兼容入口</string>
  <key>CFBundleDisplayName</key><string>ohtty 兼容入口</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleVersion</key><string>1</string>
  <key>LSUIElement</key><true/>
</dict>
</plist>
`

const shimScript = `#!/bin/sh
case "${1-}" in
  notify|notify-chain)
    base=$(/usr/bin/dirname -- "$0")
    exec "$base/../../../ohtty.app/Contents/MacOS/ohtty" "$@"
    ;;
esac
exit 0
`

func InstallCompat(args []string) error {
	if len(args) != 1 || !filepath.IsAbs(args[0]) {
		return errors.New("install-compat requires an absolute Applications directory")
	}
	dir := filepath.Clean(args[0])
	dest := filepath.Join(dir, legacyapp.BundleName)
	if legacyapp.Installed(dest) {
		return nil
	}
	info, err := os.Lstat(dest)
	if err == nil {
		if !info.IsDir() {
			return fmt.Errorf("invalid bundle at %s", dest)
		}
		id, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleIdentifier", "raw", "-expect", "string", filepath.Join(dest, "Contents", "Info.plist")).Output()
		if err != nil || string(id) != "com.ohssh.desktop\n" {
			return fmt.Errorf("unexpected bundle identity at %s", dest)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	stage, err := os.MkdirTemp(dir, ".ohtty-previous-")
	if err != nil {
		return err
	}
	saved := false
	defer func() {
		if !saved {
			_ = os.RemoveAll(stage)
		}
	}()
	bundle := filepath.Join(stage, legacyapp.BundleName)
	contents := filepath.Join(bundle, "Contents")
	if err := os.MkdirAll(filepath.Join(contents, "MacOS"), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(shimPlist), 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(contents, "MacOS", "ohssh"), []byte(shimScript), 0755); err != nil {
		return err
	}
	if output, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", bundle).CombinedOutput(); err != nil {
		return fmt.Errorf("sign compatibility bundle: %w: %s", err, output)
	}
	if info == nil {
		return os.Rename(bundle, dest)
	}
	if err := unix.RenamexNp(bundle, dest, unix.RENAME_SWAP); err != nil {
		return err
	}
	saved = true
	fmt.Printf("旧应用包已保存在 %s\n", bundle)
	return nil
}
