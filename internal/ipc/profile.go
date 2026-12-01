package ipc

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
)

type Profile struct {
	Root   string
	Scope  string
	Socket string
}

func HostProfile(profile Profile, pane string) Profile {
	sum := sha256.Sum256([]byte(profile.Root + "\x00" + pane))
	id := hex.EncodeToString(sum[:8])
	return Profile{Root: profile.Root, Scope: "pty-" + id, Socket: "p-" + id + ".sock"}
}

func ChatHostProfile(profile Profile, conversation string) Profile {
	sum := sha256.Sum256([]byte(profile.Root + "\x00chat\x00" + conversation))
	id := hex.EncodeToString(sum[:8])
	return Profile{Root: profile.Root, Scope: "chat-" + id, Socket: "c-" + id + ".sock"}
}

func NewProfile(root string) (Profile, error) {
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Profile{}, err
		}
		return Profile{Root: filepath.Join(home, ".ohssh")}, nil
	}
	path, err := filepath.Abs(root)
	if err != nil {
		return Profile{}, err
	}
	hash := sha256.Sum256([]byte(path))
	return Profile{Root: path, Scope: hex.EncodeToString(hash[:8])}, nil
}
