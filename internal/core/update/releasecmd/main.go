// Command releasecmd signs the update manifest for the Apple silicon and
// Intel macOS zips of a GitHub release.
package main

import (
	"debug/macho"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/update"
	"github.com/tangoui/tango/service/updater"
)

func main() {
	zipARM := flag.String("zip-arm64", "", "path to the Apple silicon macOS update zip")
	bundleARM := flag.String("bundle-arm64", "", "path to the unzipped signed Apple silicon app")
	zipIntel := flag.String("zip-amd64", "", "path to the Intel macOS update zip")
	bundleIntel := flag.String("bundle-amd64", "", "path to the unzipped signed Intel app")
	notes := flag.String("notes", "", "release notes Markdown")
	version := flag.String("version", "", "release version from tan.json")
	base := flag.String("base", "", "GitHub release asset URL prefix")
	out := flag.String("out", "", "path for latest.json")
	flag.Parse()
	builds := map[string]macBuild{
		"arm64": {*zipARM, *bundleARM},
		"amd64": {*zipIntel, *bundleIntel},
	}
	if err := run(builds, *notes, *version, *base, *out); err != nil {
		log.Fatal(err)
	}
}

// macBuild is one architecture's update zip and the signed app it unpacks to.
type macBuild struct{ archive, bundle string }

func run(builds map[string]macBuild, notes, version, base, out string) error {
	key := strings.TrimSpace(os.Getenv("TANGO_UPDATE_KEY"))
	public, err := updater.PublicKeyOf(key)
	if err != nil || public != update.PublicKey {
		return errors.New("TANGO_UPDATE_KEY does not match the public key embedded in ohtty")
	}
	platforms := make(map[string]updater.Asset, len(builds))
	for arch, build := range builds {
		asset, err := macAsset(arch, build, version, base)
		if err != nil {
			return fmt.Errorf("%s: %w", arch, err)
		}
		platforms["darwin-"+arch] = asset
	}
	body, err := os.ReadFile(notes)
	if err != nil {
		return err
	}
	manifest, err := updater.SignManifest(key, &updater.Manifest{
		App: update.AppID, Version: version, Notes: string(body), PubDate: time.Now().UTC(),
		Platforms: platforms,
	})
	if err != nil {
		return err
	}
	return os.WriteFile(out, manifest, 0o644)
}

// macAsset checks that a zip reproduces its signed app built for arch and
// describes it for the manifest.
func macAsset(arch string, build macBuild, version, base string) (updater.Asset, error) {
	executable := filepath.Join(build.bundle, "Contents/MacOS/ohtty")
	if err := checkArch(executable, arch); err != nil {
		return updater.Asset{}, err
	}
	if _, v := update.Installation(executable); v != version {
		return updater.Asset{}, errors.New("the archive's app version does not match tan.json")
	}
	file, err := updater.FileInfo(build.archive, strings.TrimSuffix(base, "/")+"/"+url.PathEscape(filepath.Base(build.archive)))
	if err != nil {
		return updater.Asset{}, err
	}
	scratch, err := os.MkdirTemp("", "ohtty-release-")
	if err != nil {
		return updater.Asset{}, err
	}
	defer os.RemoveAll(scratch)
	unpacked, err := updater.Unpack(build.archive, scratch)
	if err != nil {
		return updater.Asset{}, err
	}
	digest, err := updater.TreeDigest(unpacked)
	if err != nil {
		return updater.Asset{}, err
	}
	expected, err := updater.TreeDigest(build.bundle)
	if err != nil {
		return updater.Asset{}, err
	}
	if digest != expected {
		return updater.Asset{}, errors.New("the zip does not reproduce the signed bundle with the in-app extractor")
	}
	return updater.Asset{File: file, Format: updater.FormatApp, TreeSHA256: digest}, nil
}

// checkArch rejects an executable that is not a thin Mach-O for arch, so an
// Intel app is never offered to Apple silicon Macs or the reverse.
func checkArch(path, arch string) error {
	want := map[string]macho.Cpu{"arm64": macho.CpuArm64, "amd64": macho.CpuAmd64}[arch]
	if want == 0 {
		return fmt.Errorf("unknown architecture %q", arch)
	}
	f, err := macho.Open(path)
	if err != nil {
		return fmt.Errorf("%s is not a thin Mach-O executable: %w", path, err)
	}
	defer f.Close()
	if f.Cpu != want {
		return fmt.Errorf("%s is built for %v, not %s", path, f.Cpu, arch)
	}
	return nil
}
