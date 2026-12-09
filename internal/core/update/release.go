package update

import (
	"context"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/tango/service/updater"
	"howett.net/plist"
)

const AppID = "com.ohtty.desktop"

// The E2E build overlays these literals with its own release server and key.
const ManifestURL = "https://github.com/tangoui/ohtty/releases/latest/download/latest.json"
const PublicKey = "ynQoAWisEWWPpFYH3QB56bImYIII5OvtjgsQMzEprzU="

const (
	appExecutable    = "Contents/MacOS/ohtty"
	daemonExecutable = "Contents/Helpers/ohtty.app/Contents/MacOS/ohtty"
)

type bundleInfo struct {
	ID      string `plist:"CFBundleIdentifier"`
	Version string `plist:"CFBundleShortVersionString"`
}

func readBundleInfo(bundle string) (bundleInfo, error) {
	var info bundleInfo
	data, err := os.ReadFile(filepath.Join(bundle, "Contents", "Info.plist"))
	if err != nil {
		return info, err
	}
	_, err = plist.Unmarshal(data, &info)
	return info, err
}

// Installation finds the enclosing app from either of its launchers.
func Installation(exe string) (bundle, version string) {
	for _, relative := range []string{daemonExecutable, appExecutable} {
		path, found := strings.CutSuffix(filepath.ToSlash(exe), "/"+relative)
		if !found || filepath.Ext(path) != ".app" {
			continue
		}
		info, err := readBundleInfo(path)
		if err == nil && info.ID == AppID && releaseVersion(info.Version) {
			return path, info.Version
		}
	}
	return "", "dev"
}

func releaseVersion(version string) bool {
	if version == "" || version[0] < '0' || version[0] > '9' {
		return false
	}
	_, err := updater.CompareVersions(version, "0.0.0")
	return err == nil
}

func newSource(url, key, version, stateDir string) *updater.Updater {
	return &updater.Updater{
		ManifestURL: url, PublicKey: key, AppID: AppID, Version: version,
		StateDir: stateDir,
	}
}

func checkRelease(ctx context.Context, source *updater.Updater) (*updater.Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	release, err := source.Check(ctx)
	if err != nil || release == nil {
		return release, err
	}
	if release.Format != updater.FormatApp || !strings.HasSuffix(strings.SplitN(release.Full.URL, "?", 2)[0], ".zip") {
		return nil, i18n.NewError("updateErrors.noMacPackage")
	}
	release.Patch = nil
	return release, nil
}
