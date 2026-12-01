package ipc

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Profile struct {
	Root       string
	Scope      string
	Socket     string
	LegacyRoot string
	legacyPipe bool
}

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
		profile.Root, profile.LegacyRoot = next, path
	} else if previous := siblingProfile(path, ".ohtty", ".ohssh"); previous != "" && migratedAlias(previous, path) {
		profile.LegacyRoot = previous
	}
	if !isDefault {
		profile.Scope = profileScope(profile.Root)
	}
	return profile, nil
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
		return fmt.Errorf("请先启动 ohtty 后台服务迁移 %s", legacy)
	}
	return nil
}
