//go:build darwin || linux

package ipc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func socketPath(p Profile) string {
	if p.Socket != "" {
		return filepath.Join(p.Root, p.Socket)
	}
	return filepath.Join(p.Root, "d.sock")
}

func Prepare(p Profile) error {
	if err := checkProfileCreation(p); err != nil {
		return err
	}
	if err := os.Mkdir(p.Root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return private(p)
}

func private(p Profile) error {
	info, err := os.Lstat(p.Root)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 || !owned(info) {
		return fmt.Errorf("%s must be a directory owned by this user with permissions 0700", p.Root)
	}
	return nil
}

func owned(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid()
}

func checkSocket(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 || !owned(info) {
		return fmt.Errorf("%s is not an ohtty socket", path)
	}
	return nil
}

func Listen(p Profile) (net.Listener, error) {
	if err := Prepare(p); err != nil {
		return nil, err
	}
	path := socketPath(p)
	if err := checkSocket(path); err == nil {
		conn, err := net.DialTimeout("unix", path, 250*time.Millisecond)
		if err == nil {
			conn.Close()
			return nil, fmt.Errorf("%s is already listening", path)
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, err
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

func Dial(ctx context.Context, p Profile) (net.Conn, error) {
	if err := private(p); err != nil {
		return nil, err
	}
	path := socketPath(p)
	if err := checkSocket(path); err != nil {
		return nil, err
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", path)
}
