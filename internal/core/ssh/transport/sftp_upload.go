package transport

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

var (
	errUploadConflict = i18n.NewError("backend.remoteUploadConflict")
	errUploadSkipped  = i18n.NewError("backend.remoteUploadSkipped")
)

func (p *FileService) uploadSFTP(ctx context.Context, client fileClient, target string, request ipc.RemoteTool, job *remoteTransfer) error {
	info, err := os.Lstat(request.LocalPath)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return i18n.NewError("backend.uploadRegularOnly")
	}
	p.tools.mu.Lock()
	job.state.Directory = info.IsDir()
	p.tools.mu.Unlock()
	if _, _, err := sftpUploadDestination(client.Lstat, target, request.Conflict, info.IsDir()); err != nil {
		return err
	}
	partial := path.Join(path.Dir(target), ".ohtty-upload-"+rand.Text())
	defer func() {
		if err := removeSFTPStaging(client, partial); err != nil && ctx.Err() != nil {
			cleanup, cancel := context.WithTimeout(p.ctx, 8*time.Second)
			defer cancel()
			if replacement, err := p.open(cleanup); err == nil {
				defer replacement.Close()
				_ = removeSFTPStaging(replacement, partial)
			}
		}
	}()
	if info.IsDir() {
		err = p.stageSFTPDirectory(ctx, client, request.LocalPath, partial, job)
	} else {
		input, openErr := os.Open(request.LocalPath)
		if openErr != nil {
			return openErr
		}
		defer input.Close()
		p.beginTransfer(job, info.Size())
		err = p.stageSFTPFile(ctx, client, partial, input, job)
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.tools.uploadMu.Lock()
	defer p.tools.uploadMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	destination, replace, err := sftpUploadDestination(client.Lstat, target, request.Conflict, info.IsDir())
	if err != nil {
		return err
	}
	if replace && !info.IsDir() {
		err = client.PosixRename(partial, destination)
	} else if replace {
		err = replaceSFTPDirectory(client, partial, destination)
	} else {
		err = client.Rename(partial, destination)
	}
	if err == nil {
		p.tools.mu.Lock()
		job.state.Path = destination
		p.tools.mu.Unlock()
	}
	return err
}

func sftpUploadDestination(stat func(string) (os.FileInfo, error), target, policy string, directory bool) (string, bool, error) {
	info, err := stat(target)
	if errors.Is(err, os.ErrNotExist) {
		return target, false, nil
	}
	if err != nil {
		return "", false, err
	}
	switch policy {
	case "ask":
		return "", false, errUploadConflict
	case "skip":
		return "", false, errUploadSkipped
	case "overwrite":
		if info.Mode().IsRegular() && !directory || info.IsDir() && directory {
			return target, true, nil
		}
		return "", false, i18n.NewError("backend.conflictTypeMismatch")
	case "rename":
		ext := ""
		if !directory {
			ext = path.Ext(target)
			if len(ext) == len(path.Base(target)) {
				ext = ""
			}
		}
		base := target[:len(target)-len(ext)]
		for n := 2; n <= 1000; n++ {
			candidate := fmt.Sprintf("%s (%d)%s", base, n, ext)
			if _, err := stat(candidate); errors.Is(err, os.ErrNotExist) {
				return candidate, false, nil
			} else if err != nil {
				return "", false, err
			}
		}
		return "", false, i18n.NewError("backend.fileNameUnavailable")
	default:
		return "", false, errUploadConflict
	}
}

func replaceSFTPDirectory(client fileClient, partial, target string) error {
	backup := path.Join(path.Dir(target), ".ohtty-replaced-"+rand.Text())
	if err := client.Rename(target, backup); err != nil {
		return err
	}
	if err := client.Rename(partial, target); err != nil {
		if restoreErr := client.Rename(backup, target); restoreErr != nil {
			return i18n.WrapError(err, "backend.restoreDirectoryFailed", "error", err, "path", backup, "restore", restoreErr)
		}
		return err
	}
	if err := removeSFTPStaging(client, backup); err != nil {
		return i18n.WrapError(err, "backend.removeOldUploadFailed", "path", backup, "error", err)
	}
	return nil
}

func removeSFTPStaging(client fileClient, target string) error {
	info, err := client.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return client.Remove(target)
	}
	entries, err := client.ReadDir(target)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == "" || name == "." || name == ".." || path.Base(name) != name {
			return i18n.NewError("backend.remoteDirectoryEntryInvalid")
		}
		if err := removeSFTPStaging(client, path.Join(target, name)); err != nil {
			return err
		}
	}
	return client.RemoveDirectory(target)
}

func (p *FileService) stageSFTPDirectory(ctx context.Context, client fileClient, local, partial string, job *remoteTransfer) error {
	root, err := os.OpenRoot(local)
	if err != nil {
		return err
	}
	defer root.Close()
	var total int64
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Type().IsRegular() {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			total += info.Size()
		}
		return nil
	})
	if err != nil {
		return err
	}
	p.beginTransfer(job, total)
	return fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		target := path.Join(partial, name)
		if entry.IsDir() {
			return client.Mkdir(target)
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		input, err := root.Open(name)
		if err != nil {
			return err
		}
		defer input.Close()
		return p.stageSFTPFile(ctx, client, target, input, job)
	})
}

func (p *FileService) stageSFTPFile(ctx context.Context, client fileClient, target string, input io.Reader, job *remoteTransfer) error {
	return client.Store(target, transferReader{ctx: ctx, input: input, advance: func(n int) {
		p.tools.mu.Lock()
		job.state.Bytes += int64(n)
		p.tools.mu.Unlock()
	}})
}

type transferReader struct {
	ctx     context.Context
	input   io.Reader
	advance func(int)
}

func (r transferReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.input.Read(data)
	r.advance(n)
	return n, err
}
