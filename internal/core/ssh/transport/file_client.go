package transport

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"

	"github.com/pkg/sftp"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

type FileService struct {
	ctx    context.Context
	cancel context.CancelFunc
	tools  *remoteTools
	open   func(context.Context) (fileClient, error)
}

func (files *FileService) Close() { files.cancel() }

type fileClient interface {
	ResolveDir(string) (string, error)
	RealPath(string) (string, error)
	ReadDir(string) ([]os.FileInfo, error)
	Stat(string) (os.FileInfo, error)
	Lstat(string) (os.FileInfo, error)
	Open(string) (io.ReadCloser, error)
	Store(string, io.Reader) error
	Mkdir(string) error
	Remove(string) error
	RemoveDirectory(string) error
	Rename(string, string) error
	PosixRename(string, string) error
	Chmod(string, os.FileMode) error
	Permission(string) (uint32, error)
	CanChmod() bool
	Close() error
}

type sftpFiles struct{ *sftp.Client }

func (c sftpFiles) ResolveDir(name string) (string, error) { return c.RealPath(name) }

func (c sftpFiles) Open(name string) (io.ReadCloser, error) { return c.Client.Open(name) }

func (c sftpFiles) Store(name string, input io.Reader) error {
	output, err := c.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		return err
	}
	_, err = io.Copy(output, input)
	return errors.Join(err, output.Close())
}

func (c sftpFiles) Permission(name string) (uint32, error) {
	info, err := c.Lstat(name)
	if err != nil {
		return 0, err
	}
	return uint32(info.Mode().Perm()), nil
}

func (c sftpFiles) CanChmod() bool { return true }

func validRemoteName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

func changeRemoteFile(client fileClient, op, name string, req ipc.RemoteTool) error {
	if !validRemoteName(string(req.Path)) {
		return i18n.NewError("backend.remoteFileNameInvalid")
	}
	switch op {
	case "mkdir":
		if err := requireMissing(client, name); err != nil {
			return err
		}
		return client.Mkdir(name)
	case "rename":
		if !validRemoteName(req.NewName) {
			return i18n.NewError("backend.remoteFileNameInvalid")
		}
		target := path.Join(path.Dir(name), req.NewName)
		if err := requireMissing(client, target); err != nil {
			return err
		}
		return client.Rename(name, target)
	case "delete":
		return removeSFTPStaging(client, name)
	case "chmod":
		if !client.CanChmod() || req.Permissions > 0o777 {
			return i18n.NewError("backend.remotePermissionSetFailed")
		}
		info, err := client.Lstat(name)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return i18n.NewError("backend.remotePermissionSetUnsupported")
		}
		return client.Chmod(name, os.FileMode(req.Permissions))
	}
	return ipc.ErrProtocol
}

func requireMissing(client fileClient, name string) error {
	_, err := client.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return i18n.NewError("backend.destinationExists")
}
