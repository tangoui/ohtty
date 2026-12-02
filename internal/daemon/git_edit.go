package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/ipc"
)

// A 5 MiB payload leaves space below MaxInspection after base64 encoding.
const gitEditLimit = 5 << 20

var errGitEditOversized = errors.New("file exceeds the Git editor transfer limit")
var errGitEditUnsupported = errors.New("Git editor requires a regular UTF-8 text file")

func gitEditSnapshot(root *os.Root, name string, load bool) (gitFileSnapshot, []byte, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return gitFileSnapshot{}, nil, nil
	}
	if err != nil {
		return gitFileSnapshot{}, nil, err
	}
	if !info.Mode().IsRegular() {
		return gitFileSnapshot{}, nil, errGitEditUnsupported
	}
	if info.Size() > gitEditLimit {
		return gitFileSnapshot{}, nil, errGitEditOversized
	}
	file, closeFile, err := captureGitFile(root, name, load)
	defer closeFile()
	if err != nil {
		return gitFileSnapshot{}, nil, err
	}
	if !load {
		return file, nil, nil
	}
	data, err := readGitEditBytes(file.Data)
	if err != nil {
		return gitFileSnapshot{}, nil, err
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != file.Digest {
		return gitFileSnapshot{}, nil, errGitUndoConflict
	}
	return file, data, nil
}

func readGitEditBytes(content io.Reader) ([]byte, error) {
	if content == nil {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(content, gitEditLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > gitEditLimit {
		return nil, errGitEditOversized
	}
	if isBinary(data) || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, errGitEditUnsupported
	}
	return data, nil
}

func gitEditFingerprint(file gitFileSnapshot) string {
	details := fmt.Sprintf("%t:%d:%d", file.Exists, file.Mode, file.Modified)
	return gitPatchToken("edit", []byte(file.Identity), []byte(details), []byte(file.Digest))
}

func gitEditError(err error) ipc.GitWriteResult {
	ctx := context.Background()
	switch {
	case errors.Is(err, errGitEditOversized):
		return gitWriteError(ctx, "edit-too-large", err)
	case errors.Is(err, errGitEditUnsupported):
		return gitWriteError(ctx, "edit-not-text", err)
	case errors.Is(err, errGitUndoConflict):
		return ipc.GitWriteResult{Status: ipc.GitWriteConflict, Code: "file-changed"}
	default:
		return gitWriteError(ctx, "edit-file", err)
	}
}

func gitReadWorktree(root *os.Root, raw []byte) ipc.GitWriteResult {
	name, err := gitWorktreePath(raw)
	if err != nil {
		return gitEditError(err)
	}
	file, data, err := gitEditSnapshot(root, name, true)
	if err != nil {
		return gitEditError(err)
	}
	return ipc.GitWriteResult{Status: ipc.GitWriteSuccess, Token: gitEditFingerprint(file), Data: data, Exists: file.Exists, Mode: file.Mode}
}

func gitSaveWorktree(root *os.Root, path []byte, expected string, content io.Reader) ipc.GitWriteResult {
	return saveGitWorktree(context.Background(), root, path, expected, content, nil)
}

func saveGitWorktree(ctx context.Context, root *os.Root, raw []byte, expected string, content io.Reader, onStart func()) ipc.GitWriteResult {
	path, err := gitWorktreePath(raw)
	if err != nil || expected == "" {
		return gitWriteError(ctx, "edit-path", ipc.ErrProtocol)
	}
	dir, name := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	parent, err := root.OpenRoot(filepath.Clean(dir))
	if err != nil {
		return gitEditError(err)
	}
	defer parent.Close()
	verify := func() (gitFileSnapshot, ipc.GitWriteResult) {
		file, _, err := gitEditSnapshot(parent, name, true)
		if err != nil {
			return file, gitEditError(err)
		}
		fingerprint := gitEditFingerprint(file)
		if fingerprint != expected {
			return file, ipc.GitWriteResult{Status: ipc.GitWriteConflict, Code: "file-changed", Token: fingerprint, Exists: file.Exists, Mode: file.Mode}
		}
		return file, ipc.GitWriteResult{Status: ipc.GitWriteSuccess}
	}
	file, status := verify()
	if status.Status != ipc.GitWriteSuccess {
		return status
	}
	data, err := readGitEditBytes(content)
	if err != nil {
		return gitEditError(err)
	}
	temp := ".ohtty-edit-" + rand.Text()
	out, err := parent.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0666)
	if err != nil {
		return gitEditError(err)
	}
	defer parent.Remove(temp)
	_, writeErr := out.Write(data)
	if file.Exists {
		writeErr = errors.Join(writeErr, out.Chmod(os.FileMode(file.Mode).Perm()))
	}
	if err := errors.Join(writeErr, out.Sync(), out.Close()); err != nil {
		return gitEditError(err)
	}
	if _, status := verify(); status.Status != ipc.GitWriteSuccess {
		return status
	}
	actual, diskErr := root.Stat(filepath.Clean(dir))
	opened, openErr := parent.Stat(".")
	if diskErr != nil || openErr != nil || !os.SameFile(actual, opened) {
		return ipc.GitWriteResult{Status: ipc.GitWriteConflict, Code: "file-changed"}
	}
	if err := ctx.Err(); err != nil {
		return gitWriteError(ctx, "edit-file", err)
	}
	if onStart != nil {
		onStart()
	}
	if file.Exists {
		err = parent.Rename(temp, name)
	} else {
		err = renameInspectionFile(parent, temp, name)
	}
	if errors.Is(err, os.ErrExist) {
		_, result := verify()
		return result
	}
	if err != nil {
		return gitEditError(err)
	}
	if err := syncGitDirectory(parent); err != nil {
		return gitEditError(err)
	}
	written, _, err := gitEditSnapshot(parent, name, false)
	if err != nil {
		return gitEditError(err)
	}
	return ipc.GitWriteResult{Status: ipc.GitWriteSuccess, Token: gitEditFingerprint(written), Exists: true, Mode: written.Mode}
}

func gitIgnoreEntry(name string) (string, error) {
	if strings.ContainsAny(name, "\r\n") || !utf8.ValidString(name) {
		return "", errors.New("filename cannot be represented as one Git ignore pattern")
	}
	var pattern strings.Builder
	pattern.WriteByte('/')
	for _, r := range name {
		if strings.ContainsRune("\\# ![]*?", r) {
			pattern.WriteByte('\\')
		}
		pattern.WriteRune(r)
	}
	return pattern.String(), nil
}

func (repo *gitWriteRepo) editWorktree(ctx context.Context, req ipc.GitWriteRequest, content io.Reader) ipc.GitWriteResult {
	if len(req.Paths) != 1 || (req.Action != ipc.GitSaveWorktree && content != nil) {
		return gitWriteError(ctx, "edit-path", ipc.ErrProtocol)
	}
	name, err := gitWorktreePath(req.Paths[0])
	if err != nil {
		return gitEditError(err)
	}
	relative, err := filepath.Rel(repo.dir, repo.inspectionDir)
	if err != nil || !filepath.IsLocal(relative) {
		return gitWriteError(ctx, "edit-path", ipc.ErrProtocol)
	}
	name = filepath.Join(relative, name)
	root, err := os.OpenRoot(repo.dir)
	if err != nil {
		return gitEditError(err)
	}
	defer root.Close()
	switch req.Action {
	case ipc.GitReadWorktree:
		return gitReadWorktree(root, []byte(name))
	case ipc.GitSaveWorktree:
		return saveGitWorktree(ctx, root, []byte(name), req.Token, content, repo.onStart)
	case ipc.GitIgnorePath:
		pattern, err := gitIgnoreEntry(filepath.ToSlash(name))
		if err != nil {
			return gitWriteError(ctx, "ignore-unrepresentable", err)
		}
		ignore := []byte(".gitignore")
		current := gitReadWorktree(root, ignore)
		if current.Status != ipc.GitWriteSuccess {
			return current
		}
		for line := range bytes.SplitSeq(current.Data, []byte{'\n'}) {
			if strings.TrimSuffix(string(line), "\r") == pattern {
				return current
			}
		}
		newline := []byte("\n")
		if bytes.Contains(current.Data, []byte("\r\n")) {
			newline = []byte("\r\n")
		}
		if len(current.Data) > 0 && !bytes.HasSuffix(current.Data, []byte("\n")) {
			current.Data = append(current.Data, newline...)
		}
		current.Data = append(current.Data, pattern...)
		current.Data = append(current.Data, newline...)
		return saveGitWorktree(ctx, root, ignore, current.Token, bytes.NewReader(current.Data), repo.onStart)
	}
	return gitWriteError(ctx, "edit-path", ipc.ErrProtocol)
}
