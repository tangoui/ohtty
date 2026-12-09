//go:build !darwin && !linux && !windows

package daemon

import (
	"context"
	"os"

	"github.com/tangoui/ohtty/internal/core/i18n"
)

func renameInspectionFile(*os.Root, string, string) error {
	return i18n.NewError("backend.renameNoReplaceUnsupported")
}

func trashInspectionPath(context.Context, string) (string, error) {
	return "", i18n.NewError("backend.trashUnavailable")
}
