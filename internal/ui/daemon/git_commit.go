package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func gitCommit(ctx context.Context, repo *gitWriteRepo, req ipc.GitWriteRequest) ipc.GitWriteResult {
	read, err := openGit(ctx, repo.dir)
	if err != nil {
		return gitWriteError(ctx, "repository-unavailable", err)
	}
	head, err := gitCommitHead(ctx, read)
	if err != nil {
		return gitWriteError(ctx, "git-head-unavailable", err)
	}
	if (req.Amend || req.SkipHooks || req.Action == ipc.GitSoftUndoCommit || req.Token != "") && req.Token != head {
		return ipc.GitWriteResult{Status: ipc.GitWriteConflict, Code: "head-changed", Head: head}
	}
	switch req.Action {
	case ipc.GitCommitMessage:
		if head == "" {
			return gitWriteError(ctx, "git-head-unavailable", errors.New("repository has no commit"))
		}
		raw, err := read.run(ctx, nil, gitWriteOutputLimit, "cat-file", "commit", head)
		if err != nil {
			return gitWriteError(ctx, "commit-message", err)
		}
		_, message, ok := bytes.Cut(raw, []byte("\n\n"))
		if !ok {
			return gitWriteError(ctx, "commit-message", ipc.ErrProtocol)
		}
		return ipc.GitWriteResult{Status: ipc.GitWriteSuccess, Head: head, Message: string(message)}
	case ipc.GitSoftUndoCommit:
		return gitSoftUndo(ctx, repo, read, head)
	case ipc.GitCommitChanges:
	default:
		return gitWriteError(ctx, "unsupported-action", ipc.ErrProtocol)
	}
	if strings.TrimSpace(req.Message) == "" || strings.IndexByte(req.Message, 0) >= 0 {
		return gitWriteError(ctx, "commit-message-empty", errors.New("commit message is empty or invalid"))
	}
	if req.Amend && head == "" {
		return gitWriteError(ctx, "git-head-unavailable", errors.New("repository has no commit to amend"))
	}
	var args []string
	if req.SkipHooks {
		if !req.Confirmed {
			return gitWriteError(ctx, "hook-bypass-unconfirmed", ipc.ErrProtocol)
		}
		args = append(args, "-c", "core.hooksPath="+os.DevNull)
	}
	args = append(args, "commit", "-F", "-")
	if req.Amend {
		args = append(args, "--amend")
	}
	traceDir, err := os.MkdirTemp("", "ohtty-git-commit-*")
	if err != nil {
		return gitWriteError(ctx, "git-trace", err)
	}
	defer os.RemoveAll(traceDir)
	trace := filepath.Join(traceDir, "events")
	if f, err := os.OpenFile(trace, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600); err != nil {
		return gitWriteError(ctx, "git-trace", err)
	} else {
		_ = f.Close()
	}
	result := repo.runWithEnv(ctx, strings.NewReader(req.Message), []string{"GIT_TRACE2_EVENT=" + trace}, args...)
	result.Head = head
	if result.Status == ipc.GitWriteFailure {
		if hook := gitRejectedHook(trace); hook != "" {
			result.Status, result.Code = ipc.GitWriteHookRejected, hook
			result.HookOutput = append(bytes.Clone(result.Stdout), result.Stderr...)
		}
	}
	if result.Status == ipc.GitWriteSuccess {
		result.Head, _ = gitCommitHead(ctx, read)
	}
	return result
}

func gitCommitHead(ctx context.Context, repo gitRepository) (string, error) {
	raw, err := repo.run(ctx, nil, 256, "rev-parse", "--verify", "--quiet", "HEAD")
	if gitExitCode(err) == 1 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	head := strings.TrimSpace(string(raw))
	if !validGitID(head) {
		return "", ipc.ErrProtocol
	}
	return head, nil
}

func gitSoftUndo(ctx context.Context, repo *gitWriteRepo, read gitRepository, head string) ipc.GitWriteResult {
	if head == "" {
		return gitWriteError(ctx, "undo-root-commit", errors.New("repository has no commit to undo"))
	}
	for _, name := range []string{"MERGE_HEAD", "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD"} {
		raw, err := read.run(ctx, nil, 64<<10, "rev-parse", "--path-format=absolute", "--git-path", name)
		if err != nil {
			return gitWriteError(ctx, "git-operation-state", err)
		}
		_, err = os.Lstat(strings.TrimSuffix(string(raw), "\n"))
		if !errors.Is(err, os.ErrNotExist) {
			return gitWriteError(ctx, "git-operation-active", errors.New("another Git operation is active"))
		}
	}
	if _, err := read.run(ctx, nil, 256, "rev-parse", "--verify", "--quiet", head+"^1"); err != nil {
		return gitWriteError(ctx, "undo-root-commit", errors.New("commit does not have a parent"))
	}
	current, err := gitCommitHead(ctx, read)
	if err != nil || current != head {
		return ipc.GitWriteResult{Status: ipc.GitWriteConflict, Code: "head-changed", Head: current}
	}
	return repo.run(ctx, nil, "reset", "--soft", "HEAD~1")
}

func gitRejectedHook(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	type child struct {
		Event   string
		Session string `json:"sid"`
		ID      int    `json:"child_id"`
		Class   string `json:"child_class"`
		Hook    string `json:"hook_name"`
		Code    int
	}
	type childKey struct {
		session string
		id      int
	}
	active := make(map[childKey]string)
	scanner := bufio.NewScanner(io.LimitReader(file, 4<<20))
	scanner.Buffer(make([]byte, 4096), 512<<10)
	for scanner.Scan() {
		var event child
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			continue
		}
		key := childKey{event.Session, event.ID}
		switch event.Event {
		case "child_start":
			if event.Class == "hook" {
				switch event.Hook {
				case "pre-commit", "prepare-commit-msg", "commit-msg":
					active[key] = event.Hook
				}
			}
		case "child_exit":
			if hook := active[key]; hook != "" && event.Code != 0 {
				return hook
			}
			delete(active, key)
		}
	}
	return ""
}
