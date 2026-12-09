package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func RunGitWriteHelper(ctx context.Context, input io.Reader, output io.Writer) error {
	caps, err := ipc.GitHelperWelcome(input, output)
	if err != nil || caps&ipc.SSHGitWriteV1 == 0 {
		return err
	}
	read := func() (ipc.Frame, error) { return ipc.ReadFrame(input, ipc.MaxFrame) }
	first, err := read()
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	return ipc.ServeRemoteGitWrite(ctx, first, read, func(f ipc.Frame) error { return ipc.WriteFrame(output, f) }, runRemoteGitWrite)
}

func runRemoteGitWrite(ctx context.Context, tool ipc.RemoteTool, content io.Reader, prepare ipc.GitWritePrepare) ipc.GitWriteResult {
	ctx, cancel := context.WithTimeout(ctx, gitWriteTimeout)
	defer cancel()
	if !filepath.IsAbs(tool.Directory) || tool.GitWrite == nil {
		return gitWriteError(ctx, "invalid-root", ipc.ErrProtocol)
	}
	repo, err := openGitWriteRepo(ctx, tool.Directory)
	if err != nil {
		return gitWriteError(ctx, "repository-unavailable", err)
	}
	unlock, err := repo.lock(ctx)
	if err != nil {
		return gitWriteError(ctx, "repository-lock", err)
	}
	defer unlock()
	current, err := openGitWriteRepo(ctx, tool.Directory)
	if err != nil || current.dir != repo.dir || current.commonDir != repo.commonDir {
		return gitWriteError(ctx, "repository-changed", errors.New("Git worktree changed"))
	}
	req := *tool.GitWrite
	repo.remotePrepare = prepare
	if req.Action == ipc.GitRestoreUndo {
		return repo.restoreRemoteUndo(ctx, req, content)
	}
	return repo.write(ctx, req, content)
}

func gitSnapshotPost(path []byte, file gitFileSnapshot) ipc.GitUndoPostimage {
	return ipc.GitUndoPostimage{
		Path: path, Exists: file.Exists, Mode: file.Mode, Digest: file.Digest,
		Identity: file.Identity, Modified: file.Modified, TrashPath: file.TrashPath,
	}
}

func gitSnapshotFromPost(post ipc.GitUndoPostimage) gitFileSnapshot {
	return gitFileSnapshot{
		Exists: post.Exists, Mode: post.Mode, Digest: post.Digest, Identity: post.Identity,
		Modified: post.Modified, TrashPath: post.TrashPath,
	}
}

func remoteGitUndoKey(host, directory string) string { return "ssh:" + host + "\x00" + directory }

func remoteGitTrashDirectory() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".ohtty", "trash"), nil
}

func newRemoteGitTrashPath() (string, error) {
	dir, err := remoteGitTrashDirectory()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if actual != dir {
		return "", errors.New("remote Git trash directory changed")
	}
	return filepath.Join(dir, rand.Text()), nil
}

func (repo *gitWriteRepo) restoreRemoteUndo(ctx context.Context, req ipc.GitWriteRequest, content io.Reader) ipc.GitWriteResult {
	if req.Restore == nil {
		return gitWriteError(ctx, "undo-unavailable", ipc.ErrProtocol)
	}
	restore := req.Restore
	record := gitUndoRecord{
		GitUndoEntry: ipc.GitUndoEntry{Path: restore.Path, Pending: restore.Pending},
		Before:       gitSnapshotFromPost(restore.Before), After: gitSnapshotFromPost(restore.After),
	}
	if locator := record.Before.TrashPath; locator != "" {
		trash, err := remoteGitTrashDirectory()
		if err != nil || filepath.Dir(locator) != trash || !gitUndoID(filepath.Base(locator)) {
			return gitWriteError(ctx, "undo-unavailable", ipc.ErrProtocol)
		}
		root, err := os.OpenRoot(trash)
		if err != nil {
			return gitWriteError(ctx, "undo-unavailable", err)
		}
		defer root.Close()
		file, closeFile, err := captureGitFile(root, filepath.Base(locator), true)
		defer closeFile()
		if err != nil || !file.matches(record.Before) {
			return ipc.GitWriteResult{Status: ipc.GitWriteConflict, Code: "trash-changed"}
		}
		content = file.Data
	}
	if record.Before.Exists && content == nil {
		content = bytes.NewReader(nil)
	}
	return repo.restoreGitPreimage(ctx, record, content)
}

func (d *Daemon) remoteGitWrite(ctx context.Context, scope ipc.Control, term *terminal, host, directory string, req ipc.GitWriteRequest, content io.Reader) ipc.GitWriteResult {
	if term == nil || term.host == nil || term.host.client.Welcome.Capabilities&ipc.SSHGitWriteV1 == 0 {
		return ipc.GitWriteResult{Status: ipc.GitWriteReadOnly, Code: "remote-write-unavailable"}
	}
	if !path.IsAbs(directory) || req.Restore != nil {
		return gitWriteError(ctx, "invalid-root", ipc.ErrProtocol)
	}
	repo, err := remoteRepository(ctx, term, directory)
	if err != nil || !repo.exists || scope.Inspect.Root != repo.dir {
		return gitWriteError(ctx, "repository-changed", errors.New("Git worktree changed"))
	}
	directory = repo.dir
	key := remoteGitUndoKey(host, directory)
	var record gitUndoRecord
	if req.Action == ipc.GitListUndo {
		entries, err := d.gitUndo.list(key)
		if err != nil {
			return gitWriteError(ctx, "undo-unavailable", err)
		}
		return ipc.GitWriteResult{Status: ipc.GitWriteSuccess, Undo: entries}
	}
	if req.Action == ipc.GitRestoreUndo {
		store, err := d.gitUndo.open()
		if err != nil {
			return gitWriteError(ctx, "undo-unavailable", err)
		}
		defer store.Close()
		record, err = readGitUndoRecord(store, req.UndoID)
		if err != nil || record.Repo != key || !record.CreatedAt.After(d.gitUndo.now().Add(-gitUndoAge)) {
			return gitWriteError(ctx, "undo-unavailable", os.ErrNotExist)
		}
		req.Restore = &ipc.GitUndoRestoreRequest{
			Path: record.Path, Pending: record.Pending,
			Before: gitSnapshotPost(record.Path, record.Before), After: gitSnapshotPost(record.Path, record.After),
		}
		if record.Before.Exists && record.Before.TrashPath == "" {
			f, err := store.Open(filepath.Join(record.ID, "content"))
			if err != nil {
				return gitWriteError(ctx, "undo-content", err)
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				return gitWriteError(ctx, "undo-content", err)
			}
			content, req.ContentBytes = f, info.Size()
		}
	}
	conn, err := openRemoteGitConnection(ctx, term)
	if err != nil {
		return gitWriteError(ctx, "remote-connect", err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	prepared := make(map[string]string)
	result, err := ipc.CallRemoteGitWrite(conn, conn, ipc.Marshal(ipc.Request, 2, 0, 0, ipc.Control{
		Op: "sshTool", Name: "gitWrite", RemoteTool: ipc.RemoteTool{Directory: directory, GitWrite: &req},
	}), directory, req, content, func(meta ipc.GitUndoPreparation, input io.Reader) error {
		if len(prepared) >= 2 {
			return ipc.ErrProtocol
		}
		if _, err := gitWorktreePath(meta.Path); err != nil || prepared[string(meta.Path)] != "" {
			return ipc.ErrProtocol
		}
		if input == nil && meta.Exists && meta.TrashPath == "" {
			input = bytes.NewReader(nil)
		}
		preimage := gitFileSnapshot{Exists: meta.Exists, Mode: meta.Mode, Digest: meta.Digest,
			Identity: meta.Identity, Modified: meta.Modified, TrashPath: meta.TrashPath, Data: input}
		id, err := d.gitUndo.prepare(key, meta.Path, preimage)
		if err == nil {
			prepared[string(meta.Path)] = id
		}
		return err
	})
	d.refreshRemoteGitWrite(scope.SessionID, host, directory)
	if err != nil {
		return gitWriteError(ctx, "remote-write", err)
	}
	if result.Status != ipc.GitWriteSuccess {
		return result
	}
	if req.Action == ipc.GitRestoreUndo {
		if err := d.gitUndo.consume(record.ID); err != nil {
			return ipc.GitWriteResult{Status: ipc.GitWriteIndeterminate, Code: "undo-pending"}
		}
	}
	for _, post := range result.UndoPost {
		id := prepared[string(post.Path)]
		if id == "" || d.gitUndo.finish(id, gitSnapshotFromPost(post)) != nil {
			return ipc.GitWriteResult{Status: ipc.GitWriteIndeterminate, Code: "undo-pending"}
		}
		delete(prepared, string(post.Path))
		if result.UndoID == "" {
			result.UndoID = id
		}
	}
	if len(prepared) != 0 {
		return ipc.GitWriteResult{Status: ipc.GitWriteIndeterminate, Code: "undo-pending"}
	}
	result.UndoPost = nil
	return result
}

func openRemoteGitConnection(ctx context.Context, term *terminal) (net.Conn, error) {
	credential, err := remoteToolCredential(term)
	if err != nil {
		return nil, err
	}
	conn, err := ipc.Dial(ctx, term.host.endpoint)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	welcome, err := ipc.ClientHandshake(conn, ipc.LocalHello())
	if err == nil && welcome.Capabilities&ipc.SSHGitWriteV1 == 0 {
		err = ipc.ErrGitHelperUnavailable
	}
	if err == nil {
		err = ipc.WriteFrame(conn, ipc.Marshal(ipc.Request, 1, 0, 0, ipc.Control{
			Op: "hostAuth", PaneID: term.paneID, SessionID: term.sessionID, HostToken: credential.Token,
		}))
	}
	if err == nil {
		var reply ipc.Frame
		reply, err = ipc.ReadFrame(conn, ipc.MaxFrame)
		var result ipc.Result
		if err == nil && (reply.Kind != ipc.Response || reply.ID != 1 || ipc.Decode(reply.Payload, &result) != nil || result.Host == nil) {
			err = ipc.ErrProtocol
		}
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func (d *Daemon) refreshRemoteGitWrite(sessionID, host, directory string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, session := range d.state.Sessions {
		if session.ID == sessionID {
			d.gitVersions[session.ID]++
			continue
		}
		for _, tab := range session.Tabs {
			if tab.HostID == host && (tab.Directory == directory || strings.HasPrefix(tab.Directory, directory+"/")) {
				d.gitVersions[session.ID]++
				break
			}
		}
	}
	if len(d.gitWatchers) > 0 {
		frame := ipc.Marshal(ipc.GitUpdates, 0, 0, 0, d.gitVersions)
		for peer := range d.gitWatchers {
			peer.Send(frame)
		}
	}
}
