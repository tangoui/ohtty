package daemon

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func remoteGitFixture(t *testing.T) net.Conn {
	t.Helper()
	server, client := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	go func() {
		defer server.Close()
		_ = RunGitWriteHelper(t.Context(), server, server)
	}()
	if caps, err := ipc.GitHelperHandshake(client, client); err != nil || caps&ipc.SSHGitWriteV1 == 0 {
		t.Fatalf("remote handshake: %d, %v", caps, err)
	}
	return client
}

func remoteGitRequest(t *testing.T, dir string, req ipc.GitWriteRequest, prepare func(ipc.GitUndoPreparation, io.Reader) error) ipc.GitWriteResult {
	t.Helper()
	conn := remoteGitFixture(t)
	_ = conn.SetDeadline(time.Now().Add(gitWriteTimeout + 5*time.Second))
	result, err := ipc.CallRemoteGitWrite(conn, conn, ipc.Frame{}, dir, req, nil, prepare)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestSSHGitWriteRoundTrip(t *testing.T) {
	dir := gitFixture(t)
	path := "-literal [file]"
	fixtureFile(t, dir, path, "initial")
	paths := [][]byte{[]byte(path)}
	expectGitWriteSuccess(t, remoteGitRequest(t, dir, ipc.GitWriteRequest{Action: ipc.GitStage, Paths: paths}, nil))
	if got := readGitIndex(t, dir, path); got != "initial" {
		t.Fatalf("staged bytes = %q", got)
	}
	expectGitWriteSuccess(t, remoteGitRequest(t, dir, ipc.GitWriteRequest{Action: ipc.GitUnstage, Paths: paths}, nil))
	if got := fixtureGit(t, dir, "ls-files"); got != "" {
		t.Fatalf("remote index after unstage = %q", got)
	}
	fixtureGit(t, dir, "add", "--", path)
	fixtureGit(t, dir, "commit", "-m", "Initial")
	fixtureFile(t, dir, path, "edit")
	var backup bytes.Buffer
	expectGitWriteSuccess(t, remoteGitRequest(t, dir, ipc.GitWriteRequest{Action: ipc.GitDiscardFile, Paths: paths}, func(prep ipc.GitUndoPreparation, data io.Reader) error {
		if string(prep.Path) != path || prep.Size != 4 {
			t.Errorf("preparation = %+v", prep)
		}
		_, err := io.Copy(&backup, data)
		return err
	}))
	if got := readGitFixture(t, dir, path); got != "initial" || backup.String() != "edit" {
		t.Fatalf("worktree = %q, backup = %q", got, backup.String())
	}
	for _, size := range []int{ipc.GitRemoteBackupMax, ipc.GitRemoteBackupMax + 1} {
		fixtureFile(t, dir, path, strings.Repeat("z", size))
		request := ipc.GitWriteRequest{Action: ipc.GitDiscardFile, Paths: paths}
		prepared := false
		result := remoteGitRequest(t, dir, request, func(meta ipc.GitUndoPreparation, content io.Reader) error {
			prepared = true
			written, err := io.Copy(io.Discard, content)
			if written != int64(size) || meta.Size != int64(size) {
				t.Errorf("remote payload = %d, declared %d, want %d", written, meta.Size, size)
			}
			return err
		})
		if size == ipc.GitRemoteBackupMax {
			expectGitWriteSuccess(t, result)
			if !prepared {
				t.Fatal("boundary payload was not backed up")
			}
		} else {
			if prepared || result.Status != ipc.GitWriteConflict || result.Token == "" {
				t.Fatalf("oversized reply = %+v", result)
			}
			info, err := os.Stat(filepath.Join(dir, path))
			if err != nil || info.Size() != int64(size) {
				t.Fatalf("unconfirmed discard changed remote file: %v, %v", info, err)
			}
			request.Confirmed, request.ConfirmToken = true, result.Token
			expectGitWriteSuccess(t, remoteGitRequest(t, dir, request, nil))
		}
	}

	t.Setenv("HOME", t.TempDir())
	fixtureFile(t, dir, "new", "untracked")
	var before ipc.GitUndoPostimage
	result := remoteGitRequest(t, dir, ipc.GitWriteRequest{Action: ipc.GitDiscardFile, Paths: [][]byte{[]byte("new")}}, func(meta ipc.GitUndoPreparation, data io.Reader) error {
		if meta.TrashPath == "" || data != nil {
			t.Errorf("trash preparation = %+v", meta)
		}
		before = ipc.GitUndoPostimage{Path: meta.Path, Exists: true, Mode: meta.Mode, Digest: meta.Digest,
			Identity: meta.Identity, Modified: meta.Modified, TrashPath: meta.TrashPath}
		return nil
	})
	expectGitWriteSuccess(t, result)
	if len(result.UndoPost) != 1 {
		t.Fatalf("trash postimage = %+v", result)
	}
	restore := ipc.GitWriteRequest{Action: ipc.GitRestoreUndo, Restore: &ipc.GitUndoRestoreRequest{
		Path: []byte("new"), Before: before, After: result.UndoPost[0],
	}}
	fixtureFile(t, dir, "new", "occupied")
	if result := remoteGitRequest(t, dir, restore, nil); result.Status != ipc.GitWriteConflict {
		t.Fatalf("restored over occupied remote path: %+v", result)
	}
	if err := os.Remove(filepath.Join(dir, "new")); err != nil {
		t.Fatal(err)
	}
	expectGitWriteSuccess(t, remoteGitRequest(t, dir, restore, nil))
	if got := readGitFixture(t, dir, "new"); got != "untracked" {
		t.Fatalf("restored trash bytes = %q", got)
	}
}

func TestSSHGitUndoDisconnect(t *testing.T) {
	dir := gitFixture(t)
	fixtureFile(t, dir, "file", "initial")
	fixtureGit(t, dir, "add", "file")
	fixtureGit(t, dir, "commit", "-m", "Initial")
	fixtureFile(t, dir, "file", "edit")
	req := ipc.GitWriteRequest{Action: ipc.GitDiscardFile, Paths: [][]byte{[]byte("file")}}
	conn := remoteGitFixture(t)
	_, err := ipc.CallRemoteGitWrite(conn, conn, ipc.Frame{}, dir, req, nil, func(_ ipc.GitUndoPreparation, data io.Reader) error {
		_, _ = io.Copy(io.Discard, data)
		_ = conn.Close()
		return errors.New("fixture disconnected before ack")
	})
	if err == nil || readGitFixture(t, dir, "file") != "edit" {
		t.Fatalf("pre-ack disconnect error %v, file changed", err)
	}
	conn = remoteGitFixture(t)
	cutReply := &discardRemoteFinal{source: conn}
	result, err := ipc.CallRemoteGitWrite(cutReply, conn, ipc.Frame{}, dir, req, nil, func(_ ipc.GitUndoPreparation, data io.Reader) error {
		_, err := io.Copy(io.Discard, data)
		return err
	})
	if err != nil || result.Status != ipc.GitWriteIndeterminate || readGitFixture(t, dir, "file") != "initial" {
		t.Fatalf("post-write disconnect = %+v, %v", result, err)
	}
}

type discardRemoteFinal struct {
	source io.Reader
	buffer *bytes.Reader
}

func (d *discardRemoteFinal) Read(p []byte) (int, error) {
	if d.buffer == nil || d.buffer.Len() == 0 {
		frame, err := ipc.ReadFrame(d.source, ipc.MaxFrame)
		if err != nil {
			return 0, err
		}
		if frame.Kind == ipc.Response {
			return 0, io.EOF
		}
		var b bytes.Buffer
		if err := ipc.WriteFrame(&b, frame); err != nil {
			return 0, err
		}
		d.buffer = bytes.NewReader(b.Bytes())
	}
	return d.buffer.Read(p)
}

func TestSSHGitWriteCapability(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	go func() {
		defer server.Close()
		_, _ = ipc.ReadFrame(server, ipc.MaxFrame)
		_ = ipc.WriteFrame(server, ipc.Marshal(ipc.GreetingAck, 0, 0, 0, ipc.Welcome{Version: 2, Capabilities: ipc.GitV1}))
	}()
	if caps, err := ipc.GitHelperHandshake(client, client); err != nil || caps&ipc.SSHGitWriteV1 != 0 {
		t.Fatalf("legacy helper capability = %d, %v", caps, err)
	}
	dir := gitFixture(t)
	if result := (&Daemon{}).remoteGitWrite(context.Background(), ipc.Control{}, nil, "legacy", dir, ipc.GitWriteRequest{}, nil); result.Status != ipc.GitWriteReadOnly {
		t.Fatalf("legacy host write = %+v", result)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
}
