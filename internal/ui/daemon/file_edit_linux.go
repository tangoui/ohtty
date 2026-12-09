package daemon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/tangoui/ohtty/internal/core/i18n"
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
		return "", i18n.NewError("backend.trashGioMissing")
	}
	output, err := exec.CommandContext(ctx, gio, "trash", "--", path).CombinedOutput()
	if err != nil {
		return "", i18n.WrapError(err, "backend.trashGioFailed", "error", err, "output", strings.TrimSpace(string(output)))
	}
	return "", nil
}
