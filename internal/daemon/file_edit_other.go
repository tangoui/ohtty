//go:build !darwin && !linux && !windows

package daemon

import (
	"context"
	"errors"
	"os"
)

func renameInspectionFile(*os.Root, string, string) error {
	return errors.New("系统不支持无覆盖重命名")
}

func trashInspectionPath(context.Context, string) (string, error) {
	return "", errors.New("系统没有可用的废纸篓")
}
