package ipc

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
)

type Profile struct {
	Root  string
	Scope string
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
