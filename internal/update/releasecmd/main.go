// Command releasecmd signs the universal macOS zip for GitHub Releases.
package main

import (
	"errors"
	"flag"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/update"
	"github.com/tangoui/tango/service/updater"
)

func main() {
	archive := flag.String("zip", "", "path to the universal macOS update zip")
	bundle := flag.String("bundle", "", "path to the unzipped signed app")
	notes := flag.String("notes", "", "release notes Markdown")
	version := flag.String("version", "", "release version from tan.json")
	base := flag.String("base", "", "GitHub release asset URL prefix")
	out := flag.String("out", "", "path for latest.json")
	flag.Parse()
	if err := run(*archive, *bundle, *notes, *version, *base, *out); err != nil {
		log.Fatal(err)
	}
}

func run(archive, bundle, notes, version, base, out string) error {
	key := strings.TrimSpace(os.Getenv("TANGO_UPDATE_KEY"))
	public, err := updater.PublicKeyOf(key)
	if err != nil || public != update.PublicKey {
		return errors.New("TANGO_UPDATE_KEY does not match the public key embedded in ohtty")
	}
	if _, v := update.Installation(filepath.Join(bundle, "Contents/MacOS/ohtty")); v != version {
		return errors.New("the archive's app version does not match tan.json")
	}
	file, err := updater.FileInfo(archive, strings.TrimSuffix(base, "/")+"/"+url.PathEscape(filepath.Base(archive)))
	if err != nil {
		return err
	}
	scratch, err := os.MkdirTemp("", "ohtty-release-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	unpacked, err := updater.Unpack(archive, scratch)
	if err != nil {
		return err
	}
	digest, err := updater.TreeDigest(unpacked)
	if err != nil {
		return err
	}
	expected, err := updater.TreeDigest(bundle)
	if err != nil {
		return err
	}
	if digest != expected {
		return errors.New("the zip does not reproduce the signed bundle with the in-app extractor")
	}
	body, err := os.ReadFile(notes)
	if err != nil {
		return err
	}
	mac := updater.Asset{File: file, Format: updater.FormatApp, TreeSHA256: digest}
	manifest, err := updater.SignManifest(key, &updater.Manifest{
		App: update.AppID, Version: version, Notes: string(body), PubDate: time.Now().UTC(),
		Platforms: map[string]updater.Asset{"darwin-arm64": mac, "darwin-amd64": mac},
	})
	if err != nil {
		return err
	}
	return os.WriteFile(out, manifest, 0o644)
}
