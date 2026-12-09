package ipc

import (
	"io"
	"os"
	"time"
)

const (
	GitWriteV1    uint64 = 1 << 25
	SSHGitWriteV1 uint64 = 1 << 26
)

type GitWriteMode string

const (
	GitWriteLocal    GitWriteMode = "local"
	GitWriteSSH      GitWriteMode = "ssh"
	GitWriteTerminal GitWriteMode = "terminal"
)

type GitWriteAction string
type GitWriteStatus string

const (
	GitWriteSuccess             GitWriteStatus = "success"
	GitWriteFailure             GitWriteStatus = "failure"
	GitWriteCredentialsRequired GitWriteStatus = "credentialsRequired"
	GitWriteHookRejected        GitWriteStatus = "hookRejected"
	GitWriteCancelled           GitWriteStatus = "cancelled"
	GitWriteConflict            GitWriteStatus = "conflict"
	GitWriteReadOnly            GitWriteStatus = "readOnly"
	GitWriteIndeterminate       GitWriteStatus = "indeterminate"
)

type GitWriteRequest struct {
	ConfirmToken                string                 `json:",omitempty"`
	Restore                     *GitUndoRestoreRequest `json:",omitempty"`
	Action                      GitWriteAction
	Paths                       [][]byte       `json:",omitempty"`
	Diff                        DiffKind       `json:",omitempty"`
	Token                       string         `json:",omitempty"`
	Lines                       []GitPatchLine `json:",omitempty"`
	Hunk                        int            `json:",omitempty"`
	Message                     string         `json:",omitempty"`
	Amend, SkipHooks, Confirmed bool           `json:",omitempty"`
	UndoID                      string         `json:",omitempty"`
	ContentBytes                int64          `json:",omitempty"`
}

type GitPatchLine struct{ Hunk, Line int }

type GitWriteResult struct {
	Data                         []byte             `json:",omitempty"`
	Mode                         uint32             `json:",omitempty"`
	Exists                       bool               `json:",omitempty"`
	UndoPost                     []GitUndoPostimage `json:",omitempty"`
	Status                       GitWriteStatus
	Code                         string         `json:",omitempty"`
	ExitCode                     int            `json:",omitempty"`
	Stdout, Stderr, HookOutput   []byte         `json:",omitempty"`
	Truncated                    bool           `json:",omitempty"`
	Token, Head, Message, UndoID string         `json:",omitempty"`
	Undo                         []GitUndoEntry `json:",omitempty"`
}

type GitUndoEntry struct {
	ID        string
	Path      []byte
	CreatedAt time.Time
	Pending   bool `json:",omitempty"`
}

// GitWriteBody receives a bounded upload into a private file. An empty
// frame terminates the body after the declared number of bytes has arrived.
type GitWriteBody struct {
	file      *os.File
	remaining int64
	next      uint64
	complete  bool
}

func NewGitWriteBody(dir string, size int64) (*GitWriteBody, error) {
	if size <= 0 || size > MaxInspection {
		return nil, ErrFrameSize
	}
	file, err := os.CreateTemp(dir, "ohtty-git-write-*")
	if err != nil {
		return nil, err
	}
	return &GitWriteBody{file: file, remaining: size}, nil
}

func (b *GitWriteBody) Accept(f Frame) (bool, error) {
	if b.complete || f.Kind != GitWriteData || f.Stream != 0 || f.Sequence != b.next {
		return false, ErrProtocol
	}
	size := len(f.Payload)
	if size > InspectionChunk || int64(size) > b.remaining {
		return false, ErrFrameSize
	}
	if size == 0 {
		if b.remaining != 0 {
			return false, io.ErrUnexpectedEOF
		}
		_, err := b.file.Seek(0, io.SeekStart)
		b.complete = err == nil
		return b.complete, err
	}
	if err := writeFull(b.file, f.Payload); err != nil {
		return false, err
	}
	b.remaining -= int64(size)
	b.next++
	return false, nil
}

func (b *GitWriteBody) Read(dst []byte) (int, error) {
	if !b.complete {
		return 0, io.ErrUnexpectedEOF
	}
	return b.file.Read(dst)
}

func (b *GitWriteBody) Close() {
	_ = b.file.Close()
	_ = os.Remove(b.file.Name())
}

const (
	GitStage            GitWriteAction = "stage"
	GitUnstage          GitWriteAction = "unstage"
	GitStageAll         GitWriteAction = "stageAll"
	GitUnstageAll       GitWriteAction = "unstageAll"
	GitStageSelection   GitWriteAction = "stageSelection"
	GitUnstageSelection GitWriteAction = "unstageSelection"
	GitDiscardSelection GitWriteAction = "discardSelection"
)

const (
	GitDiscardFile GitWriteAction = "discardFile"
	GitListUndo    GitWriteAction = "listUndo"
	GitRestoreUndo GitWriteAction = "restoreUndo"
)

const (
	GitReadWorktree GitWriteAction = "readWorktree"
	GitSaveWorktree GitWriteAction = "saveWorktree"
	GitIgnorePath   GitWriteAction = "ignorePath"
)

const (
	GitCommitChanges  GitWriteAction = "commit"
	GitCommitMessage  GitWriteAction = "commitMessage"
	GitSoftUndoCommit GitWriteAction = "softUndoCommit"
)
