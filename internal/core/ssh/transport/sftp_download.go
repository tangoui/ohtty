package transport

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path"
	"path/filepath"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

func (p *FileService) downloadFiles(ctx context.Context, client fileClient, target string, request ipc.RemoteTool, job *remoteTransfer) error {
	info, err := client.Lstat(target)
	if err != nil {
		return err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return i18n.NewError("backend.downloadRegularOnly")
	}
	stat := func(name string) (os.FileInfo, error) { return os.Lstat(filepath.FromSlash(name)) }
	localPath := filepath.ToSlash(request.LocalPath)
	if _, _, err := sftpUploadDestination(stat, localPath, request.Conflict, info.IsDir()); err != nil {
		return err
	}
	temporary, err := os.MkdirTemp(filepath.Dir(request.LocalPath), ".ohtty-download-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	staged := filepath.Join(temporary, "item")
	p.tools.mu.Lock()
	job.state.Directory = info.IsDir()
	p.tools.mu.Unlock()
	p.beginTransfer(job, 0)
	if err := p.stageDownload(ctx, client, target, staged, info, job); err != nil {
		return err
	}
	p.tools.uploadMu.Lock()
	defer p.tools.uploadMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	dest, replace, err := sftpUploadDestination(stat, localPath, request.Conflict, info.IsDir())
	if err != nil {
		return err
	}
	destination := filepath.FromSlash(dest)
	switch {
	case !replace && !info.IsDir():
		err = os.Link(staged, destination)
	case replace && info.IsDir():
		err = replaceLocalDirectory(staged, destination)
	default:
		err = os.Rename(staged, destination)
	}
	if err == nil {
		p.tools.mu.Lock()
		job.state.LocalPath = destination
		p.tools.mu.Unlock()
	}
	return err
}

func (p *FileService) stageDownload(ctx context.Context, client fileClient, remote, local string, info os.FileInfo, job *remoteTransfer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if info.IsDir() {
		if err := os.Mkdir(local, 0o700); err != nil {
			return err
		}
		entries, err := client.ReadDir(remote)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			if !validRemoteName(name) || !filepath.IsLocal(name) || filepath.Base(name) != name {
				return i18n.NewError("backend.remoteDirectoryEntryInvalid")
			}
			if err := p.stageDownload(ctx, client, path.Join(remote, name), filepath.Join(local, name), entry, job); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	input, err := client.Open(remote)
	if err != nil {
		return err
	}
	output, err := os.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		input.Close()
		return err
	}
	p.tools.mu.Lock()
	job.state.Total += info.Size()
	p.tools.mu.Unlock()
	return errors.Join(p.copyTransfer(ctx, output, input, job), output.Close(), input.Close())
}

func replaceLocalDirectory(staged, target string) error {
	backup := filepath.Join(filepath.Dir(target), ".ohtty-replaced-"+rand.Text())
	if err := os.Rename(target, backup); err != nil {
		return err
	}
	if err := os.Rename(staged, target); err != nil {
		if restoreErr := os.Rename(backup, target); restoreErr != nil {
			return i18n.WrapError(err, "backend.restoreDirectoryFailed", "error", err, "path", backup, "restore", restoreErr)
		}
		return err
	}
	return os.RemoveAll(backup)
}
