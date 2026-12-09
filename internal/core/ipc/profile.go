package ipc

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
)

type Profile struct {
	Root       string
	Scope      string
	Socket     string
	LegacyRoot string
	legacyPipe bool
}

const canonicalHostIdentity = ".canonical-host-identity"

func HostProfile(profile Profile, pane string) Profile {
	sum := sha256.Sum256([]byte(profile.IdentityRoot() + "\x00" + pane))
	id := hex.EncodeToString(sum[:8])
	return Profile{Root: profile.Root, Scope: "pty-" + id, Socket: "p-" + id + ".sock", legacyPipe: profile.LegacyRoot != ""}
}

func ChatHostProfile(profile Profile, conversation string) Profile {
	sum := sha256.Sum256([]byte(profile.IdentityRoot() + "\x00chat\x00" + conversation))
	id := hex.EncodeToString(sum[:8])
	return Profile{Root: profile.Root, Scope: "chat-" + id, Socket: "c-" + id + ".sock", legacyPipe: profile.LegacyRoot != ""}
}

// IdentityRoot is the spelling used to derive persistent host filenames.
func (p Profile) IdentityRoot() string {
	if p.LegacyRoot != "" {
		return p.LegacyRoot
	}
	return p.Root
}

func NewProfile(root string) (Profile, error) {
	isDefault := root == ""
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Profile{}, err
		}
		root = filepath.Join(home, ".ohtty")
	}
	path, err := filepath.Abs(root)
	if err != nil {
		return Profile{}, err
	}
	profile := Profile{Root: path}
	if next := siblingProfile(path, ".ohssh", ".ohtty"); next != "" && migratedAlias(path, next) {
		profile.Root = next
	}
	if legacy := siblingProfile(profile.Root, ".ohtty", ".ohssh"); legacy != "" {
		profile.LegacyRoot = legacyHostRoot(legacy, profile.Root)
	}
	if !isDefault {
		profile.Scope = profileScope(profile.Root)
	}
	return profile, nil
}

// OpenHookProfile resolves old endpoint spellings before hooks can queue writes.
func OpenHookProfile(endpoint string) (Profile, error) {
	if next := siblingProfile(endpoint, ".ohssh", ".ohtty"); next != "" && endpoint != "" {
		endpoint = next
	}
	return NewProfile(endpoint)
}

func legacyHostRoot(legacy, root string) string {
	if _, err := os.Lstat(filepath.Join(root, canonicalHostIdentity)); err == nil {
		return ""
	}
	if migratedAlias(legacy, root) || previousMigration(root) {
		return legacy
	}
	return ""
}

func previousMigration(root string) bool {
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return false
	}
	items, err := os.ReadDir(filepath.Dir(root))
	if err != nil {
		return false
	}
	prefix := filepath.Base(root) + "-migration-backup-"
	for _, item := range items {
		if item.IsDir() && strings.HasPrefix(item.Name(), prefix) {
			return true
		}
	}
	return false
}

func profileScope(root string) string {
	hash := sha256.Sum256([]byte(root))
	return hex.EncodeToString(hash[:8])
}

func siblingProfile(path, from, to string) string {
	suffix, ok := strings.CutPrefix(filepath.Base(path), from)
	if !ok || (suffix != "" && !strings.HasPrefix(suffix, "-")) {
		return ""
	}
	return filepath.Join(filepath.Dir(path), to+suffix)
}

func migratedAlias(legacy, root string) bool {
	target, err := os.Readlink(legacy)
	if err != nil || target != filepath.Base(root) {
		return false
	}
	info, err := os.Lstat(root)
	return err == nil && info.IsDir()
}

func checkProfileCreation(p Profile) error {
	legacy := siblingProfile(p.Root, ".ohtty", ".ohssh")
	if legacy == "" || p.LegacyRoot != "" {
		return nil
	}
	if _, err := os.Lstat(p.Root); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if _, err := os.Lstat(legacy); !errors.Is(err, os.ErrNotExist) {
		return i18n.NewError("system.startMigration", "path", legacy)
	}
	return nil
}
