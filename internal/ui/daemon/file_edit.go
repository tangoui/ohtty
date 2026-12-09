package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

func inspectionFileName(raw []byte) (string, error) {
	name, err := inspectionPath(raw, false)
	if err != nil || len(strings.TrimSpace(string(raw))) == 0 || strings.ContainsAny(string(raw), "/\\") || name != string(raw) {
		return "", i18n.NewError("backend.fileNameInvalid")
	}
	return name, nil
}

func editInspectionFile(ctx context.Context, root *os.Root, op string, req ipc.InspectionRequest) (ipc.ResolvedFilePath, error) {
	var result ipc.ResolvedFilePath
	if err := ctx.Err(); err != nil {
		return result, err
	}
	path, err := inspectionPath(req.Path, op != "renameFile" && op != "trashFile")
	if err != nil {
		return result, err
	}
	info, err := editPathInfo(root, path)
	if err != nil {
		return result, err
	}
	if op == "trashFile" {
		target, err := resolveInspectionPath(root, req.Path)
		if err != nil {
			return result, err
		}
		current, err := os.Lstat(string(target.Absolute))
		if err != nil || !os.SameFile(info, current) {
			return result, i18n.NewError("backend.projectChanged")
		}
		_, err = trashInspectionPath(ctx, string(target.Absolute))
		return target, err
	}
	if op == "copyFile" {
		if !info.IsDir() {
			return result, i18n.NewError("backend.destinationFolderRequired")
		}
		return copyInspectionFile(ctx, root, path, req.Previous)
	}
	name, err := inspectionFileName(req.Name)
	if err != nil {
		return result, err
	}
	target := filepath.Join(path, name)
	directory := op == "createDirectory"
	if op == "renameFile" {
		target = filepath.Join(filepath.Dir(path), name)
		directory = info.IsDir()
		if target != path {
			err = renameInspectionFile(root, path, target)
		}
	} else if !info.IsDir() {
		return result, i18n.NewError("backend.destinationFolderRequired")
	} else if directory {
		err = root.Mkdir(target, 0755)
	} else {
		var file *os.File
		file, err = root.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err == nil {
			err = file.Close()
		}
	}
	if errors.Is(err, fs.ErrExist) {
		err = i18n.WrapError(err, "backend.localNameExists", "error", err)
	}
	return ipc.ResolvedFilePath{Relative: []byte(filepath.ToSlash(target)), Directory: directory}, err
}

// File edits operate on the tree shown to the user. Refuse links in the edited
// path, including aliases for metadata directories such as .git.
func editPathInfo(root *os.Root, path string) (os.FileInfo, error) {
	var info os.FileInfo
	var err error
	name := "."
	for part := range strings.SplitSeq(filepath.ToSlash(path), "/") {
		name = filepath.Join(name, part)
		info, err = root.Lstat(name)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, i18n.NewError("backend.fileSymlinkUnsupported")
		}
	}
	return info, nil
}

func copyInspectionFile(ctx context.Context, root *os.Root, destination string, raw []byte) (ipc.ResolvedFilePath, error) {
	var result ipc.ResolvedFilePath
	source, err := inspectionPath(raw, false)
	if err != nil {
		return result, err
	}
	info, err := editPathInfo(root, source)
	if err != nil {
		return result, err
	}
	if info.IsDir() {
		for dir := destination; ; dir = filepath.Dir(dir) {
			parent, err := root.Stat(dir)
			if err != nil {
				return result, err
			}
			if os.SameFile(parent, info) {
				return result, i18n.NewError("backend.copyIntoSelf")
			}
			if dir == "." {
				break
			}
		}
	}
	base := filepath.Base(source)
	extension := ""
	if !info.IsDir() && !strings.HasPrefix(base, ".") {
		extension = filepath.Ext(base)
	}
	stem := strings.TrimSuffix(base, extension)
	for number := 1; number <= 10000; number++ {
		name := stem + " copy"
		if number > 1 {
			name = fmt.Sprintf("%s %d", name, number)
		}
		target := filepath.Join(destination, name+extension)
		created, err := copyInspectionEntry(ctx, root, source, target, info)
		if !created && errors.Is(err, fs.ErrExist) {
			continue
		}
		if created && err != nil {
			err = errors.Join(err, root.RemoveAll(target))
		}
		return ipc.ResolvedFilePath{Relative: []byte(filepath.ToSlash(target)), Directory: info.IsDir()}, err
	}
	return result, i18n.NewError("backend.copyNameUnavailable")
}

func copyInspectionEntry(ctx context.Context, root *os.Root, from, to string, info os.FileInfo) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if info.IsDir() {
		if err := root.Mkdir(to, 0755); err != nil {
			return false, err
		}
		files, err := fs.ReadDir(root.FS(), filepath.ToSlash(from))
		if err != nil {
			return true, err
		}
		for _, child := range files {
			if strings.EqualFold(child.Name(), ".git") {
				continue
			}
			childInfo, err := child.Info()
			if err == nil {
				_, err = copyInspectionEntry(ctx, root, filepath.Join(from, child.Name()), filepath.Join(to, child.Name()), childInfo)
			}
			if err != nil {
				return true, err
			}
		}
		return true, nil
	}
	if !info.Mode().IsRegular() {
		return false, i18n.NewError("backend.copyNonRegularFile", "path", fmt.Sprintf("%q", from))
	}
	source, err := root.Open(from)
	if err != nil {
		return false, err
	}
	defer source.Close()
	current, err := source.Stat()
	if err != nil || !os.SameFile(info, current) {
		return false, i18n.NewError("backend.sourceFileChanged")
	}
	out, err := root.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return false, err
	}
	_, err = io.Copy(out, inspectionCopyReader{ctx, source})
	return true, errors.Join(err, out.Close())
}

type inspectionCopyReader struct {
	ctx context.Context
	io.Reader
}

func (r inspectionCopyReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
