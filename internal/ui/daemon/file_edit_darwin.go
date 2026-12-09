package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego/cstrings"
	"github.com/ebitengine/purego/objc"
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
	return unix.RenameatxNp(fd, filepath.Base(from), fd, filepath.Base(to), unix.RENAME_EXCL)
}

func trashInspectionPath(ctx context.Context, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	url := objc.ID(objc.GetClass("NSURL")).Send(objc.RegisterName("fileURLWithFileSystemRepresentation:isDirectory:relativeToURL:"), path, false, objc.ID(0))
	manager := objc.ID(objc.GetClass("NSFileManager")).Send(objc.RegisterName("defaultManager"))
	var result, failure objc.ID
	ok := objc.Send[bool](manager, objc.RegisterName("trashItemAtURL:resultingItemURL:error:"), url, unsafe.Pointer(&result), unsafe.Pointer(&failure))
	if !ok {
		if failure != 0 {
			return "", errors.New(cstrings.NSStringToString(failure.Send(objc.RegisterName("localizedDescription"))))
		}
		return "", i18n.NewError("backend.trashFailed")
	}
	return cstrings.NSStringToString(result.Send(objc.RegisterName("path"))), nil
}
