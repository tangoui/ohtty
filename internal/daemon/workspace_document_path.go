package daemon

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
)

func openTrackedWorkspaceDocument(ctx context.Context, root *os.Root, req ipc.InspectionRequest) (ipc.InspectionResult, error) {
	var result ipc.InspectionResult
	name, err := inspectionPath(req.Path, false)
	if err != nil {
		return result, err
	}
	file, err := readWorkspaceDocumentIdentity(root, name, &result.DocumentIdentity)
	if err == nil && (req.DocumentIdentity == "" || req.DocumentIdentity == result.DocumentIdentity ||
		req.DocumentRevision != "" && req.DocumentRevision != file.Revision) {
		result.File = &file
		return result, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	if err != nil {
		if _, pathErr := root.Lstat(name); !errors.Is(pathErr, os.ErrNotExist) {
			return ipc.InspectionResult{}, err
		}
	}
	result = ipc.InspectionResult{DocumentStatus: "missing"}
	if req.DocumentIdentity == "" {
		return result, nil
	}
	target, err := findRenamedWorkspaceDocument(ctx, root, name, req)
	if target == "" || err != nil {
		return result, err
	}
	var identity string
	file, err = readWorkspaceDocumentIdentity(root, target, &identity)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return ipc.InspectionResult{}, err
	}
	if identity == req.DocumentIdentity {
		result.DocumentStatus, result.DocumentIdentity = "renamed", identity
		result.Path = &ipc.ResolvedFilePath{Relative: []byte(filepath.ToSlash(target))}
		result.File = &file
	}
	return result, nil
}

func findRenamedWorkspaceDocument(ctx context.Context, root *os.Root, name string, req ipc.InspectionRequest) (string, error) {
	parent := filepath.Dir(name)
	candidate, _ := inspectionPath(req.DocumentCandidate, false)
	var match string
	if candidate != "" && filepath.Dir(candidate) != parent && matchesWorkspaceIdentity(root, candidate, req.DocumentIdentity) {
		match = candidate
	}
	dir, err := root.Open(parent)
	if errors.Is(err, os.ErrNotExist) {
		return match, nil
	}
	if err != nil {
		return "", err
	}
	defer dir.Close()
	const limit = 1024
	names, err := dir.Readdirnames(limit + 1)
	if len(names) > limit {
		return "", nil
	}
	if err != nil && len(names) == 0 {
		// Readdirnames returns EOF for an empty directory.
		if !errors.Is(err, io.EOF) {
			return "", err
		}
	}
	for _, base := range names {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		target, err := inspectionPath([]byte(filepath.Join(parent, base)), false)
		if err == nil && target != name && matchesWorkspaceIdentity(root, target, req.DocumentIdentity) {
			if match != "" {
				return "", nil
			}
			match = target
		}
	}
	return match, nil
}

func matchesWorkspaceIdentity(root *os.Root, name, identity string) bool {
	info, err := editPathInfo(root, name)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	file, err := root.OpenFile(name, os.O_RDONLY|nonBlockingRead, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	current, err := file.Stat()
	return err == nil && os.SameFile(info, current) && workspaceFileIdentity(file, current) == identity
}

func createWorkspaceDocument(ctx context.Context, root *os.Root, raw []byte, data []byte) (ipc.FilePreview, error) {
	return createWorkspaceDocumentIdentity(ctx, root, raw, data, nil)
}

func createWorkspaceDocumentIdentity(ctx context.Context, root *os.Root, raw []byte, data []byte, identity *string) (ipc.FilePreview, error) {
	var empty ipc.FilePreview
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	name, err := inspectionPath(raw, false)
	if err != nil {
		return empty, err
	}
	if len(data) > ipc.FileDocumentMax || !utf8.Valid(data) || isBinary(data) {
		return empty, i18n.NewError("fileWorkspace.invalidDocument")
	}
	dir := filepath.Dir(name)
	original, err := editPathInfo(root, dir)
	if err != nil {
		return empty, err
	}
	parent, err := root.OpenRoot(dir)
	if err != nil {
		return empty, err
	}
	defer parent.Close()
	opened, err := parent.Stat(".")
	if err != nil {
		return empty, err
	}
	if !os.SameFile(original, opened) {
		return empty, i18n.NewError("backend.projectChanged")
	}
	temp := ".ohtty-save-" + rand.Text()
	file, err := parent.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return empty, err
	}
	defer parent.Remove(temp)
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	info, statErr := file.Stat()
	if statErr == nil && identity != nil {
		*identity = workspaceFileIdentity(file, info)
	}
	if err := errors.Join(err, statErr, file.Close(), ctx.Err()); err != nil {
		return empty, err
	}
	current, err := editPathInfo(root, dir)
	if err != nil || !os.SameFile(original, current) {
		return empty, i18n.NewError("backend.projectChanged")
	}
	if err := renameInspectionFile(parent, temp, filepath.Base(name)); err != nil {
		if errors.Is(err, os.ErrExist) {
			err = i18n.WrapError(err, "backend.localNameExists", "error", err)
		}
		return empty, err
	}
	return ipc.FilePreview{
		Data: data, Size: int64(len(data)), MIME: http.DetectContentType(data), Revision: documentRevision(info, data),
	}, nil
}
