package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

const gitUndoMaximum = 20
const gitUndoAge = 7 * 24 * time.Hour

type gitFileSnapshot struct {
	Exists                      bool
	Mode                        uint32
	Digest, Identity, TrashPath string
	Modified                    int64
	Data                        io.Reader `json:"-"`
}

func (s gitFileSnapshot) matches(other gitFileSnapshot) bool {
	return s.Exists == other.Exists && (!s.Exists ||
		s.Mode == other.Mode && s.Digest == other.Digest &&
			s.Identity == other.Identity && s.Modified == other.Modified)
}

type gitUndoRecord struct {
	ipc.GitUndoEntry
	Repo          string
	Before, After gitFileSnapshot
}

type gitUndoStore struct {
	dir string
	now func() time.Time
	mu  sync.Mutex
}

func newGitUndoStore(dataDir string, now func() time.Time) *gitUndoStore {
	return &gitUndoStore{dir: filepath.Join(dataDir, "git-undo", "v1"), now: now}
}

func syncGitDirectory(dir *os.Root) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func writeGitUndoData(root *os.Root, name string, src io.Reader) error {
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := io.Copy(f, src)
	return errors.Join(writeErr, f.Sync(), f.Close())
}

func (s *gitUndoStore) open() (*os.Root, error) {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return nil, err
	}
	return os.OpenRoot(s.dir)
}

func (s *gitUndoStore) prepare(repoKey string, path []byte, before gitFileSnapshot) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := s.open()
	if err != nil {
		return "", err
	}
	defer root.Close()
	id := rand.Text()
	temp := "preparing-" + id
	if err := root.Mkdir(temp, 0700); err != nil {
		return "", err
	}
	defer root.RemoveAll(temp)
	if before.Exists && before.TrashPath == "" {
		if before.Data == nil {
			return "", errors.New("missing preimage for Git undo")
		}
		sum := sha256.New()
		if err := writeGitUndoData(root, filepath.Join(temp, "content"), io.TeeReader(before.Data, sum)); err != nil {
			return "", err
		}
		if hex.EncodeToString(sum.Sum(nil)) != before.Digest {
			return "", errors.New("Git worktree changed while taking a snapshot")
		}
	}
	record := gitUndoRecord{
		GitUndoEntry: ipc.GitUndoEntry{ID: id, Path: path, CreatedAt: s.now(), Pending: true},
		Repo:         repoKey, Before: before,
	}
	meta, err := json.Marshal(record)
	if err != nil {
		return "", err
	}
	if err := writeGitUndoData(root, filepath.Join(temp, "entry.json"), bytes.NewReader(meta)); err != nil {
		return "", err
	}
	tempRoot, err := root.OpenRoot(temp)
	if err != nil {
		return "", err
	}
	err = syncGitDirectory(tempRoot)
	_ = tempRoot.Close()
	if err != nil {
		return "", err
	}
	if err := root.Rename(temp, id); err != nil {
		return "", err
	}
	return id, syncGitDirectory(root)
}

func gitUndoID(id string) bool {
	return len(id) == 26 && strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7')
	}) == -1
}

func readGitUndoRecord(root *os.Root, id string) (gitUndoRecord, error) {
	var record gitUndoRecord
	if !gitUndoID(id) {
		return record, os.ErrNotExist
	}
	data, err := root.ReadFile(filepath.Join(id, "entry.json"))
	if err != nil {
		return record, err
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return record, err
	}
	if record.ID != id {
		return record, ipc.ErrProtocol
	}
	return record, nil
}

func (s *gitUndoStore) finish(id string, after gitFileSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := s.open()
	if err != nil {
		return err
	}
	defer root.Close()
	record, err := readGitUndoRecord(root, id)
	if err != nil {
		return err
	}
	record.Pending, record.After = false, after
	meta, err := json.Marshal(record)
	if err != nil {
		return err
	}
	entry, err := root.OpenRoot(id)
	if err != nil {
		return err
	}
	defer entry.Close()
	temp := "entry-" + rand.Text()
	defer entry.Remove(temp)
	if err := writeGitUndoData(entry, temp, bytes.NewReader(meta)); err != nil {
		return err
	}
	if err := entry.Rename(temp, "entry.json"); err != nil {
		return err
	}
	if err := syncGitDirectory(entry); err != nil {
		return err
	}
	_, err = s.retain(root)
	return err
}

func (s *gitUndoStore) retain(root *os.Root) ([]gitUndoRecord, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	names, err := dir.Readdirnames(-1)
	_ = dir.Close()
	if err != nil {
		return nil, err
	}
	cutoff := s.now().Add(-gitUndoAge)
	var records []gitUndoRecord
	for _, name := range names {
		record, err := readGitUndoRecord(root, name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !record.CreatedAt.After(cutoff) {
			if err := root.RemoveAll(name); err != nil {
				return nil, err
			}
			continue
		}
		records = append(records, record)
	}
	slices.SortFunc(records, func(a, b gitUndoRecord) int {
		if order := b.CreatedAt.Compare(a.CreatedAt); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	for _, record := range records[min(len(records), gitUndoMaximum):] {
		if err := root.RemoveAll(record.ID); err != nil {
			return nil, err
		}
	}
	return records[:min(len(records), gitUndoMaximum)], nil
}

func (s *gitUndoStore) list(repoKey string) ([]ipc.GitUndoEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := s.open()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	records, err := s.retain(root)
	var entries []ipc.GitUndoEntry
	for _, record := range records {
		if record.Repo == repoKey {
			entries = append(entries, record.GitUndoEntry)
		}
	}
	return entries, err
}

// captureGitFile hashes bytes opened beneath the repository root and checks
// that the named file still identifies the snapshot. Symlinks are captured
// as link text.
func captureGitFile(root *os.Root, name string, keep bool) (gitFileSnapshot, func(), error) {
	noop := func() {}
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return gitFileSnapshot{}, noop, nil
	}
	if err != nil {
		return gitFileSnapshot{}, noop, err
	}
	snapshot := gitFileSnapshot{Exists: true, Mode: uint32(info.Mode()), Identity: gitFileIdentity(info, nil), Modified: info.ModTime().UnixNano()}
	sum := sha256.New()
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		link, err := root.Readlink(name)
		if err != nil {
			return gitFileSnapshot{}, noop, err
		}
		_, _ = io.WriteString(sum, link)
		snapshot.Data = strings.NewReader(link)
	case info.Mode().IsRegular():
		file, err := root.Open(name)
		if err != nil {
			return gitFileSnapshot{}, noop, err
		}
		opened, err := file.Stat()
		if err != nil || !os.SameFile(info, opened) {
			_ = file.Close()
			return gitFileSnapshot{}, noop, errors.New("Git worktree file changed")
		}
		snapshot.Identity = gitFileIdentity(info, file)
		_, err = io.Copy(sum, file)
		if err != nil {
			_ = file.Close()
			return gitFileSnapshot{}, noop, err
		}
		if keep {
			if _, err = file.Seek(0, io.SeekStart); err != nil {
				_ = file.Close()
				return gitFileSnapshot{}, noop, err
			}
			snapshot.Data = file
			noop = func() { _ = file.Close() }
		} else {
			_ = file.Close()
		}
	default:
		return gitFileSnapshot{}, noop, errors.New("unsupported Git worktree file type")
	}
	current, err := root.Lstat(name)
	if err != nil || !os.SameFile(info, current) || current.Mode() != info.Mode() || current.ModTime() != info.ModTime() || current.Size() != info.Size() {
		noop()
		return gitFileSnapshot{}, func() {}, errors.New("Git worktree file changed")
	}
	snapshot.Digest = hex.EncodeToString(sum.Sum(nil))
	return snapshot, noop, nil
}

func (repo *gitWriteRepo) undoKey() string {
	return repo.dir
}

func (repo *gitWriteRepo) discard(ctx context.Context, req ipc.GitWriteRequest) ipc.GitWriteResult {
	if len(req.Paths) == 0 || len(req.Paths) > 2 || (req.Action == ipc.GitDiscardSelection && len(req.Paths) != 1) {
		return gitWriteError(ctx, "invalid-paths", ipc.ErrProtocol)
	}
	read, err := openGit(ctx, repo.inspectionDir)
	if err != nil {
		return gitWriteError(ctx, "repository-unavailable", err)
	}
	status, err := read.status(ctx)
	if err != nil {
		return gitWriteError(ctx, "git-status", err)
	}
	untracked := make(map[string]bool)
	available := make(map[string]bool)
	for _, change := range status.Changes {
		if change.Worktree == "" || change.Worktree == "U" || change.Submodule != "" {
			continue
		}
		available[string(change.Path)] = true
		untracked[string(change.Path)] = change.Worktree == "?"
		if len(change.Previous) > 0 && change.Worktree == "R" {
			available[string(change.Previous)] = true
		}
	}

	root, err := os.OpenRoot(repo.dir)
	if err != nil {
		return gitWriteError(ctx, "invalid-root", err)
	}
	defer root.Close()
	type preimage struct {
		id, path string
		file     gitFileSnapshot
	}
	var prepared []preimage
	var remoteTrash string
	for _, raw := range req.Paths {
		name, err := gitWorktreePath(raw)
		if err != nil || !available[string(raw)] {
			return gitWriteError(ctx, "path-changed", errors.New("Git change is unavailable"))
		}
		if len(req.Paths) > 1 && untracked[string(raw)] {
			return gitWriteError(ctx, "invalid-paths", ipc.ErrProtocol)
		}
		delete(available, string(raw))
		path := filepath.FromSlash(read.relative(name))
		before, closeFile, err := captureGitFile(root, path, true)
		if err != nil {
			return gitWriteError(ctx, "undo-snapshot", err)
		}
		var id string
		if repo.remotePrepare == nil {
			id, err = repo.undo.prepare(repo.undoKey(), []byte(path), before)
		} else {
			var size int64
			if before.Exists {
				info, statErr := root.Lstat(path)
				if statErr != nil {
					closeFile()
					return gitWriteError(ctx, "undo-snapshot", statErr)
				}
				size = info.Size()
			}
			token := gitPatchToken(req.Diff, []byte(path), []byte(before.Identity), []byte(before.Digest))
			if size > ipc.GitRemoteBackupMax && (!req.Confirmed || req.ConfirmToken != token) {
				closeFile()
				return ipc.GitWriteResult{Status: ipc.GitWriteConflict, Code: "undo-confirm-large", Token: token}
			}
			if untracked[string(raw)] && req.Action == ipc.GitDiscardFile {
				remoteTrash, err = newRemoteGitTrashPath()
				before.TrashPath = remoteTrash
				size = 0
			}
			if err == nil && (size <= ipc.GitRemoteBackupMax || remoteTrash != "") {
				err = repo.remotePrepare(ipc.GitUndoPreparation{
					Path: []byte(path), Size: size, Exists: before.Exists, Mode: before.Mode,
					Digest: before.Digest, Identity: before.Identity, Modified: before.Modified,
					Token: token, TrashPath: remoteTrash,
				}, before.Data)
				id = path
			}
		}
		closeFile()
		if err != nil {
			return gitWriteError(ctx, "undo-prepare", err)
		}
		prepared = append(prepared, preimage{id: id, path: path, file: before})
	}
	for _, entry := range prepared {
		actual, closeFile, err := captureGitFile(root, entry.path, false)
		closeFile()
		if err != nil || !entry.file.matches(actual) {
			return ipc.GitWriteResult{Status: ipc.GitWriteConflict, Code: "file-changed"}
		}
	}
	var result ipc.GitWriteResult
	var trashPath string
	switch {
	case req.Action == ipc.GitDiscardSelection:
		result = gitApplySelection(ctx, repo, req)
	case untracked[string(req.Paths[0])]:
		trash := repo.trash
		if trash == nil {
			trash = trashInspectionPath
		}
		absolute := filepath.Join(repo.dir, prepared[0].path)
		parent, err := filepath.EvalSymlinks(filepath.Dir(absolute))
		if err != nil || parent != filepath.Dir(absolute) {
			return gitWriteError(ctx, "invalid-paths", errors.New("Git worktree directory changed"))
		}
		if repo.onStart != nil {
			repo.onStart()
		}
		if ctx.Err() != nil {
			return gitWriteError(ctx, "git-trash", ctx.Err())
		}
		if remoteTrash != "" {
			err = os.Rename(absolute, remoteTrash)
			trashPath = remoteTrash
		} else {
			trashPath, err = trash(ctx, absolute)
		}
		if err != nil {
			return gitWriteError(ctx, "git-trash", err)
		}
		result.Status = ipc.GitWriteSuccess
	default:
		var paths bytes.Buffer
		for _, entry := range prepared {
			paths.WriteString(filepath.ToSlash(entry.path))
			paths.WriteByte(0)
		}
		result = repo.run(ctx, &paths, "restore", "--worktree", "--pathspec-from-file=-", "--pathspec-file-nul")
	}
	if result.Status != ipc.GitWriteSuccess {
		return result
	}
	for _, entry := range prepared {
		if entry.id == "" {
			continue
		}
		after, closeFile, err := captureGitFile(root, entry.path, false)
		closeFile()
		if err == nil {
			after.TrashPath = trashPath
			if repo.remotePrepare != nil {
				result.UndoPost = append(result.UndoPost, gitSnapshotPost([]byte(entry.path), after))
			} else {
				err = repo.undo.finish(entry.id, after)
			}
		}
		if err != nil {
			result.Status, result.Code = ipc.GitWriteIndeterminate, "undo-pending"
			result.Stderr = []byte(err.Error())
			return result
		}
	}
	if repo.remotePrepare == nil {
		result.UndoID = prepared[0].id
	}
	return result
}

func (s *gitUndoStore) restore(ctx context.Context, repo *gitWriteRepo, id string) ipc.GitWriteResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	storeRoot, err := s.open()
	if err != nil {
		return gitWriteError(ctx, "undo-unavailable", err)
	}
	defer storeRoot.Close()
	record, err := readGitUndoRecord(storeRoot, id)
	if err != nil || record.Repo != repo.undoKey() || !record.CreatedAt.After(s.now().Add(-gitUndoAge)) {
		return gitWriteError(ctx, "undo-unavailable", errors.New("Git undo entry is unavailable"))
	}
	var payload io.Reader
	if record.Before.Exists {
		f, err := storeRoot.Open(filepath.Join(id, "content"))
		if err != nil {
			return gitWriteError(ctx, "undo-content", err)
		}
		defer f.Close()
		payload = f
	}
	result := repo.restoreGitPreimage(ctx, record, payload)
	if result.Status != ipc.GitWriteSuccess {
		return result
	}
	if err := storeRoot.RemoveAll(id); err != nil {
		return gitWriteError(ctx, "undo-consume", err)
	}
	if err := syncGitDirectory(storeRoot); err != nil {
		return gitWriteError(ctx, "undo-consume", err)
	}
	return result
}

func (s *gitUndoStore) consume(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := s.open()
	if err != nil {
		return err
	}
	defer root.Close()
	if !gitUndoID(id) {
		return ipc.ErrProtocol
	}
	if err := root.RemoveAll(id); err != nil {
		return err
	}
	return syncGitDirectory(root)
}

func (repo *gitWriteRepo) restoreGitPreimage(ctx context.Context, record gitUndoRecord, payload io.Reader) ipc.GitWriteResult {
	path, err := gitWorktreePath(record.Path)
	if err != nil {
		return gitWriteError(ctx, "invalid-paths", err)
	}
	root, err := os.OpenRoot(repo.dir)
	if err != nil {
		return gitWriteError(ctx, "invalid-root", err)
	}
	defer root.Close()
	parent, err := root.OpenRoot(filepath.Dir(path))
	if err != nil {
		return gitWriteError(ctx, "invalid-root", err)
	}
	defer parent.Close()
	name := filepath.Base(path)
	verify := func() error {
		actual, closeFile, err := captureGitFile(parent, name, false)
		closeFile()
		if err != nil {
			return err
		}
		if record.Pending {
			if !actual.Exists && record.Before.Exists {
				return nil
			}
		} else if record.After.matches(actual) {
			return nil
		}
		return errGitUndoConflict
	}
	if err := verify(); err != nil {
		return gitUndoRestoreError(ctx, err)
	}
	if record.Before.Exists {
		if payload == nil {
			return gitWriteError(ctx, "undo-content", ipc.ErrProtocol)
		}
		sum := sha256.New()
		payload = io.TeeReader(payload, sum)
		temp := ".ohtty-restore-" + rand.Text()
		defer parent.Remove(temp)
		mode := os.FileMode(record.Before.Mode)
		if mode&os.ModeSymlink != 0 {
			target, err := io.ReadAll(io.LimitReader(payload, 64<<10))
			if err != nil {
				return gitWriteError(ctx, "undo-content", err)
			}
			err = parent.Symlink(string(target), temp)
			if err != nil {
				return gitWriteError(ctx, "undo-restore", err)
			}
		} else {
			f, err := parent.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return gitWriteError(ctx, "undo-restore", err)
			}
			_, copyErr := io.Copy(f, payload)
			if err := errors.Join(copyErr, f.Chmod(mode.Perm()), f.Sync(), f.Close()); err != nil {
				return gitWriteError(ctx, "undo-restore", err)
			}
		}
		if hex.EncodeToString(sum.Sum(nil)) != record.Before.Digest {
			return gitWriteError(ctx, "undo-content", errors.New("Git undo content changed"))
		}
		if err := verify(); err != nil {
			return gitUndoRestoreError(ctx, err)
		}
		if err := ctx.Err(); err != nil {
			return gitWriteError(ctx, "undo-restore", err)
		}
		if repo.onStart != nil {
			repo.onStart()
		}
		if record.After.Exists && !record.Pending {
			err = parent.Rename(temp, name)
		} else {
			err = renameInspectionFile(parent, temp, name)
		}
		if err != nil {
			return gitUndoRestoreError(ctx, err)
		}
	} else if record.After.Exists {
		if repo.onStart != nil {
			repo.onStart()
		}
		if err := parent.Remove(name); err != nil {
			return gitUndoRestoreError(ctx, err)
		}
	}
	if err := syncGitDirectory(parent); err != nil {
		return gitWriteError(ctx, "undo-restore", err)
	}
	return ipc.GitWriteResult{Status: ipc.GitWriteSuccess}
}

var errGitUndoConflict = errors.New("Git worktree file changed since discard")

func gitUndoRestoreError(ctx context.Context, err error) ipc.GitWriteResult {
	if errors.Is(err, errGitUndoConflict) || errors.Is(err, os.ErrExist) {
		return ipc.GitWriteResult{Status: ipc.GitWriteConflict, Code: "file-changed"}
	}
	return gitWriteError(ctx, "undo-restore", err)
}
