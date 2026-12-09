package daemon

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/envscrub"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

const gitWriteTimeout = 30 * time.Second
const gitWriteOutputLimit = 1 << 20

type gitWriteRepo struct {
	remotePrepare              ipc.GitWritePrepare
	undo                       *gitUndoStore
	trash                      func(context.Context, string) (string, error)
	executable, dir, commonDir string
	inspectionDir              string
	onStart                    func()
}

func openGitWriteRepo(ctx context.Context, dir string) (*gitWriteRepo, error) {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	executable, err := exec.LookPath("git")
	if err != nil {
		return nil, err
	}
	readPath := func(arg string) (string, error) {
		cmd := exec.CommandContext(ctx, executable, "--no-pager", "-C", dir, "rev-parse", "--path-format=absolute", arg)
		cmd.Env = gitWriteEnv()
		path, err := cmd.Output()
		if err != nil {
			return "", err
		}
		name := strings.TrimSuffix(string(path), "\n")
		if !filepath.IsAbs(name) {
			return "", ipc.ErrProtocol
		}
		return filepath.EvalSymlinks(name)
	}
	worktree, err := readPath("--show-toplevel")
	if err != nil {
		return nil, err
	}
	common, err := readPath("--git-common-dir")
	if err != nil {
		return nil, err
	}
	return &gitWriteRepo{executable: executable, dir: worktree, commonDir: common, inspectionDir: dir}, nil
}

func (r *gitWriteRepo) lock(ctx context.Context) (func(), error) {
	retry := time.NewTicker(25 * time.Millisecond)
	defer retry.Stop()
	path := filepath.Join(r.commonDir, "ohtty-workbench.lock")
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		unlock, busy, err := tryGitWriteLock(path)
		if !busy || err != nil {
			return unlock, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-retry.C:
		}
	}
}

func gitWriteEnv() []string {
	env := envscrub.Environ()
	filtered := env[:0]
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE",
			"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_QUARANTINE_PATH",
			"GIT_NAMESPACE", "GIT_PREFIX", "GIT_INTERNAL_SUPER_PREFIX", "GIT_IMPLICIT_WORK_TREE",
			"GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS",
			"GIT_TERMINAL_PROMPT", "LC_ALL":
			continue
		}
		filtered = append(filtered, entry)
	}
	return append(filtered, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
}

type boundedGitOutput struct {
	buffer    bytes.Buffer
	truncated bool
}

func (out *boundedGitOutput) Write(data []byte) (int, error) {
	n := min(len(data), gitWriteOutputLimit-out.buffer.Len())
	_, _ = out.buffer.Write(data[:n])
	out.truncated = out.truncated || n != len(data)
	return len(data), nil
}

func (r *gitWriteRepo) run(ctx context.Context, stdin io.Reader, args ...string) ipc.GitWriteResult {
	return r.runWithEnv(ctx, stdin, nil, args...)
}

func (r *gitWriteRepo) runWithEnv(ctx context.Context, stdin io.Reader, env []string, args ...string) ipc.GitWriteResult {
	cmd := exec.CommandContext(ctx, r.executable, append([]string{"--no-pager", "--literal-pathspecs", "-C", r.dir}, args...)...)
	cmd.Env = append(gitWriteEnv(), env...)
	cmd.Stdin = stdin
	cmd.WaitDelay = 200 * time.Millisecond
	configureGitWriteProcess(cmd)
	var stdout, stderr boundedGitOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Start()
	if err == nil {
		if r.onStart != nil {
			r.onStart()
		}
		err = cmd.Wait()
	}
	result := ipc.GitWriteResult{
		Status: ipc.GitWriteSuccess, Stdout: stdout.buffer.Bytes(), Stderr: stderr.buffer.Bytes(),
		ExitCode: gitExitCode(err), Truncated: stdout.truncated || stderr.truncated,
	}
	if err == nil {
		return result
	}
	if ctx.Err() != nil {
		result.Status = ipc.GitWriteCancelled
		result.Code = "cancelled"
		return result
	}
	result.Status = ipc.GitWriteFailure
	result.Code = "git-failed"
	if cmd.Process == nil {
		result.Code, result.Stderr = "git-start", []byte(err.Error())
	}
	diagnostic := strings.ToLower(string(result.Stderr))
	if strings.Contains(diagnostic, "terminal prompts disabled") ||
		strings.Contains(diagnostic, "could not read username") ||
		strings.Contains(diagnostic, "permission denied (publickey") {
		result.Status, result.Code = ipc.GitWriteCredentialsRequired, "credentials-required"
	}
	return result
}

func gitWriteError(ctx context.Context, code string, err error) ipc.GitWriteResult {
	if ctx.Err() != nil {
		return ipc.GitWriteResult{Status: ipc.GitWriteCancelled, Code: "cancelled"}
	}
	return ipc.GitWriteResult{Status: ipc.GitWriteFailure, Code: code, Stderr: []byte(err.Error())}
}

func (d *Daemon) gitWrite(ctx context.Context, scope ipc.Control, req ipc.GitWriteRequest, content io.Reader) ipc.GitWriteResult {
	ctx, cancel := context.WithTimeout(ctx, gitWriteTimeout)
	defer cancel()
	d.mu.Lock()
	session := d.state.Session(scope.SessionID)
	validTab := session != nil && session.Tab(scope.TabID) != nil && session.Tab(scope.TabID).Kind == model.GitTab
	d.mu.Unlock()
	if !validTab || scope.Inspect.Root == "" {
		return gitWriteError(ctx, "invalid-scope", ipc.ErrProtocol)
	}
	if term, host, dir := d.findRemoteHost(scope); host != "" {
		return d.remoteGitWrite(ctx, scope, term, host, dir, req, content)
	}
	root, info, err := d.openInspectionRoot(scope)
	if err != nil {
		return gitWriteError(ctx, "invalid-root", err)
	}
	defer root.Close()
	repo, err := openGitWriteRepo(ctx, info.Path)
	if err != nil {
		return gitWriteError(ctx, "repository-unavailable", err)
	}
	unlock, err := repo.lock(ctx)
	if err != nil {
		return gitWriteError(ctx, "repository-lock", err)
	}
	defer unlock()
	current, err := openGitWriteRepo(ctx, info.Path)
	if err != nil || current.dir != repo.dir || current.commonDir != repo.commonDir {
		return gitWriteError(ctx, "repository-changed", errors.New("Git worktree changed"))
	}
	opened, openedErr := root.Stat(".")
	onDisk, diskErr := os.Stat(info.Path)
	if openedErr != nil || diskErr != nil || !os.SameFile(opened, onDisk) {
		return gitWriteError(ctx, "repository-changed", errors.New("Git worktree changed"))
	}
	repo.undo = d.gitUndo
	started := false
	repo.onStart = func() { started = true }
	defer func() {
		if started {
			d.refreshGitWrite(scope.SessionID, repo.dir)
		}
	}()
	return repo.write(ctx, req, content)
}

func (r *gitWriteRepo) write(ctx context.Context, req ipc.GitWriteRequest, content io.Reader) ipc.GitWriteResult {
	if content == nil && (r.undo != nil || r.remotePrepare != nil) {
		switch req.Action {
		case ipc.GitDiscardFile, ipc.GitDiscardSelection:
			return r.discard(ctx, req)
		case ipc.GitListUndo:
			if r.undo == nil {
				return gitWriteError(ctx, "unsupported-action", ipc.ErrProtocol)
			}
			entries, err := r.undo.list(r.undoKey())
			if err != nil {
				return gitWriteError(ctx, "undo-unavailable", err)
			}
			return ipc.GitWriteResult{Status: ipc.GitWriteSuccess, Undo: entries}
		case ipc.GitRestoreUndo:
			return r.undo.restore(ctx, r, req.UndoID)
		}
	}
	switch req.Action {
	case ipc.GitCommitChanges, ipc.GitCommitMessage, ipc.GitSoftUndoCommit:
		if content == nil {
			return gitCommit(ctx, r, req)
		}
	case ipc.GitReadWorktree, ipc.GitSaveWorktree, ipc.GitIgnorePath:
		return r.editWorktree(ctx, req, content)
	case ipc.GitStage, ipc.GitUnstage, ipc.GitStageAll, ipc.GitUnstageAll:
		if content == nil {
			return gitStageFiles(ctx, r, req)
		}
	case ipc.GitStageSelection, ipc.GitUnstageSelection:
		if content == nil {
			return gitApplySelection(ctx, r, req)
		}
	}
	return gitWriteError(ctx, "unsupported-action", ipc.ErrProtocol)
}

type gitWritePeer struct {
	daemon *Daemon
	peer   *ipc.Peer
	mu     sync.Mutex
	active map[uint64]*gitWriteOperation
}

type gitWriteOperation struct {
	scope   ipc.Control
	ctx     context.Context
	cancel  context.CancelFunc
	body    *ipc.GitWriteBody
	started bool
}

func (p *gitWritePeer) reply(id uint64, res ipc.Result) {
	frames, err := ipc.InspectionFrames(id, res)
	if err != nil {
		frames = []ipc.Frame{ipc.Marshal(ipc.Response, id, 0, 0, fail(err))}
	}
	p.peer.SendInspection(frames)
}

func (p *gitWritePeer) begin(id uint64, scope ipc.Control) {
	req := scope.GitWrite
	if req == nil || req.ContentBytes < 0 || req.ContentBytes > ipc.MaxInspection {
		p.reply(id, fail(ipc.ErrProtocol))
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.active) >= 4 || p.active[id] != nil {
		p.reply(id, fail(ipc.ErrProtocol))
		return
	}
	op := &gitWriteOperation{scope: scope}
	if req.ContentBytes > 0 {
		var err error
		op.body, err = ipc.NewGitWriteBody("", req.ContentBytes)
		if err != nil {
			p.reply(id, fail(err))
			return
		}
	}
	op.ctx, op.cancel = context.WithTimeout(context.Background(), 2*gitWriteTimeout)
	p.active[id] = op
	context.AfterFunc(op.ctx, func() { p.expire(id, op) })
	if op.body == nil {
		p.execute(id, op)
	}
}

func (p *gitWritePeer) data(f ipc.Frame) {
	p.mu.Lock()
	defer p.mu.Unlock()
	op := p.active[f.ID]
	if op == nil || op.started {
		return
	}
	done, err := op.body.Accept(f)
	if err != nil {
		op.body.Close()
		delete(p.active, f.ID)
		op.cancel()
		p.reply(f.ID, fail(err))
	} else if done {
		p.execute(f.ID, op)
	}
}

// execute runs with p.mu held until the operation is marked started.
func (p *gitWritePeer) execute(id uint64, op *gitWriteOperation) {
	op.started = true
	go func() {
		defer op.cancel()
		var content io.Reader
		if op.body != nil {
			defer op.body.Close()
			content = op.body
		}
		result := p.daemon.gitWrite(op.ctx, op.scope, *op.scope.GitWrite, content)
		p.mu.Lock()
		delete(p.active, id)
		p.mu.Unlock()
		p.reply(id, ipc.Result{GitWrite: &result})
	}()
}

func (p *gitWritePeer) expire(id uint64, op *gitWriteOperation) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active[id] == op && !op.started {
		delete(p.active, id)
		op.body.Close()
		result := ipc.GitWriteResult{Status: ipc.GitWriteCancelled, Code: "upload-cancelled"}
		p.reply(id, ipc.Result{GitWrite: &result})
	}
}

func (p *gitWritePeer) cancel(id uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if op := p.active[id]; op != nil {
		op.cancel()
	}
}

func (p *gitWritePeer) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, op := range p.active {
		op.cancel()
	}
}
