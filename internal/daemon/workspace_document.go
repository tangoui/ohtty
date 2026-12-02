package daemon

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
)

func readWorkspaceDocument(root *os.Root, path string) (ipc.FilePreview, error) {
	file, info, err := openPreviewFile(root, path)
	if err != nil {
		return ipc.FilePreview{}, err
	}
	if file == nil {
		return ipc.FilePreview{Size: info.Size(), Special: specialFileType(info.Mode()), ReadOnly: "special"}, nil
	}
	defer file.Close()
	if info.Size() > ipc.FileDocumentMax {
		result, err := readFilePreview(root, path)
		result.ReadOnly = "size"
		result.Revision = documentRevision(info, result.Data)
		return result, err
	}
	data, err := io.ReadAll(io.LimitReader(file, ipc.FileDocumentMax+1))
	if err != nil {
		return ipc.FilePreview{}, err
	}
	if len(data) > ipc.FileDocumentMax {
		result, err := readFilePreview(root, path)
		result.ReadOnly = "size"
		result.Revision = documentRevision(info, result.Data)
		return result, err
	}
	result := ipc.FilePreview{
		Data: data, Size: int64(len(data)), MIME: http.DetectContentType(data),
		Revision: documentRevision(info, data), Binary: isBinary(data),
	}
	if result.Binary {
		result.ReadOnly = "binary"
		if !isPreviewImage(result.MIME) || len(data) > ipc.FilePreviewMax {
			result.Data = nil
		}
	} else if current, err := editPathInfo(root, path); err != nil || !os.SameFile(info, current) {
		result.ReadOnly = "link"
	} else if !documentCanWrite(root, path, info) {
		result.ReadOnly = "permission"
	}
	return result, nil
}

func documentCanWrite(root *os.Root, path string, info os.FileInfo) bool {
	if info.Mode().Perm()&0222 == 0 {
		return false
	}
	parent, err := root.Stat(filepath.Dir(path))
	if err != nil || parent.Mode().Perm()&0222 == 0 {
		return false
	}
	file, err := root.OpenFile(path, os.O_WRONLY|nonBlockingRead, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	current, err := file.Stat()
	return err == nil && os.SameFile(info, current)
}

func documentRevision(info os.FileInfo, data []byte) string {
	sum := sha256.New()
	fmt.Fprintf(sum, "%s %d %d\n", info.ModTime().Format(time.RFC3339Nano), info.Size(), info.Mode())
	sum.Write(data)
	return hex.EncodeToString(sum.Sum(nil))
}

func saveWorkspaceDocument(ctx context.Context, root *os.Root, raw, revision string, data []byte) (ipc.FilePreview, bool, error) {
	var empty ipc.FilePreview
	if err := ctx.Err(); err != nil {
		return empty, false, err
	}
	path, err := inspectionPath([]byte(raw), false)
	if err != nil {
		return empty, false, err
	}
	if revision == "" || len(data) > ipc.FileDocumentMax || !utf8.Valid(data) || isBinary(data) {
		return empty, false, i18n.NewError("fileWorkspace.invalidDocument")
	}
	info, err := editPathInfo(root, path)
	if err != nil {
		return empty, false, err
	}
	parent, err := root.OpenRoot(filepath.Dir(path))
	if err != nil {
		return empty, false, err
	}
	defer parent.Close()
	name := filepath.Base(path)
	disk, err := readWorkspaceDocument(parent, name)
	if err != nil {
		return empty, false, err
	}
	if disk.ReadOnly != "" {
		return empty, false, i18n.NewError("fileWorkspace.readOnlyDocument")
	}
	if disk.Revision != revision {
		return disk, true, nil
	}

	temp := ".ohtty-save-" + rand.Text()
	file, err := parent.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return empty, false, err
	}
	defer parent.Remove(temp)
	_, err = file.Write(data)
	if err == nil {
		err = file.Chmod(info.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky))
	}
	if err == nil {
		err = file.Sync()
	}
	written, statErr := file.Stat()
	if err = errors.Join(err, statErr, file.Close()); err != nil {
		return empty, false, err
	}
	if err := ctx.Err(); err != nil {
		return empty, false, err
	}
	current, err := readWorkspaceDocument(parent, name)
	if err != nil {
		return empty, false, err
	}
	if current.Revision != revision || current.ReadOnly != "" {
		return current, true, nil
	}
	original, err := editPathInfo(root, path)
	if err != nil || !os.SameFile(info, original) {
		if err == nil {
			err = i18n.NewError("fileWorkspace.changedWhileSaving")
		}
		return empty, false, err
	}
	if err := parent.Rename(temp, name); err != nil {
		return empty, false, err
	}
	return ipc.FilePreview{
		Data: data, Size: int64(len(data)), MIME: http.DetectContentType(data), Revision: documentRevision(written, data),
	}, false, nil
}
