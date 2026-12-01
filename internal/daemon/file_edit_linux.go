package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func renameInspectionFile(root *os.Root, from, to string) error {
	dir, err := root.Open(filepath.Dir(from))
	if err != nil {
		return err
	}
	defer dir.Close()
	fd := int(dir.Fd())
	return unix.Renameat2(fd, filepath.Base(from), fd, filepath.Base(to), unix.RENAME_NOREPLACE)
}

func trashInspectionPath(ctx context.Context, path string) (string, error) {
	gio, err := exec.LookPath("gio")
	if err != nil {
		return "", errors.New("找不到桌面废纸篓工具 gio")
	}
	output, err := exec.CommandContext(ctx, gio, "trash", "--", path).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("移到废纸篓失败 (%w): %s", err, strings.TrimSpace(string(output)))
	}
	return "", nil
}
