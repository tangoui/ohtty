package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"golang.org/x/crypto/ssh"
)

type remoteTools struct {
	mu           sync.Mutex
	uploadMu     sync.Mutex
	transferring chan struct{}
	transfers    map[string]*remoteTransfer
	forwards     map[string]*remoteForward
}

type remoteTransfer struct {
	state    ipc.FileTransfer
	failure  error
	request  ipc.RemoteTool
	cancel   context.CancelFunc
	retrying bool
}

func newRemoteTools() *remoteTools {
	return &remoteTools{transfers: make(map[string]*remoteTransfer), forwards: make(map[string]*remoteForward), transferring: make(chan struct{}, 4)}
}

func (p *Process) currentClient() (*ssh.Client, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.target == nil {
		return nil, i18n.NewError("backend.sshChannelDisconnected")
	}
	return p.target, nil
}

func (p *Process) openSFTP(context.Context) (fileClient, error) {
	client, err := p.currentClient()
	if err != nil {
		return nil, err
	}
	files, err := sftp.NewClient(client)
	if err != nil {
		return nil, err
	}
	return sftpFiles{files}, nil
}

func remotePath(client fileClient, directory string, raw []byte, mustExist bool) (string, error) {
	if directory == "" {
		directory = "."
	}
	base, err := client.ResolveDir(directory)
	if err != nil {
		return "", err
	}
	relative := string(raw)
	if relative == "" || relative == "." {
		return base, nil
	}
	if strings.ContainsRune(relative, 0) || path.IsAbs(relative) {
		return "", errors.New("invalid remote relative path")
	}
	for part := range strings.SplitSeq(relative, "/") {
		if part == ".." {
			return "", errors.New("remote path escaped its root")
		}
	}
	target := path.Join(base, relative)
	check := target
	if !mustExist {
		check = path.Dir(target)
	}
	real, err := client.RealPath(check)
	if err != nil {
		return "", err
	}
	if real != base && !strings.HasPrefix(real, strings.TrimSuffix(base, "/")+"/") {
		return "", errors.New("remote path escaped its root")
	}
	if mustExist {
		return real, nil
	}
	return path.Join(real, path.Base(target)), nil
}

// Remote file operations adapt the MinCode OSS SFTP client.
func (p *FileService) RemoteFile(op string, request ipc.RemoteTool) (*ipc.InspectionResult, error) {
	ctx, cancel := context.WithTimeout(p.ctx, 8*time.Second)
	defer cancel()
	return p.RemoteFileContext(ctx, op, request)
}

func (p *FileService) RemoteFileContext(ctx context.Context, op string, request ipc.RemoteTool) (*ipc.InspectionResult, error) {
	client, err := p.open(ctx)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	start := time.Now()
	target, err := remotePath(client, request.Directory, request.Path, op != "mkdir" && op != "delete" && op != "rename" && op != "chmod" && op != "permissions")
	if err != nil {
		return nil, err
	}
	result := &ipc.InspectionResult{Root: ipc.InspectionRoot{Path: target}, SFTP: &ipc.SFTPStatus{Ready: true, Polished: true, Permissions: client.CanChmod(), LatencyMillis: time.Since(start).Milliseconds()}}
	switch op {
	case "root":
		info, err := client.Stat(target)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, i18n.NewError("backend.remoteDirectoryRequired")
		}
		return result, nil
	case "list":
		entries, err := client.ReadDir(target)
		if err != nil {
			return nil, err
		}
		listed := &ipc.Directory{Limited: len(entries) > 2000}
		for _, entry := range entries[:min(len(entries), 2000)] {
			if entry.Mode().IsRegular() || entry.IsDir() {
				listed.Entries = append(listed.Entries, ipc.DirectoryEntry{Name: []byte(entry.Name()), Dir: entry.IsDir(), Size: entry.Size(), Modified: entry.ModTime().Unix(), Permissions: uint32(entry.Mode().Perm())})
			}
		}
		result.Directory = listed
	case "permissions":
		if !validRemoteName(string(request.Path)) {
			return nil, ipc.ErrProtocol
		}
		mode, err := client.Permission(target)
		if err != nil {
			return nil, err
		}
		result.SFTP.FileMode = new(mode)
	case "mkdir", "rename", "delete", "chmod":
		p.tools.uploadMu.Lock()
		defer p.tools.uploadMu.Unlock()
		return result, changeRemoteFile(client, op, target, request)
	case "read", "readGitPage":
		info, err := client.Stat(target)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, i18n.NewError("backend.previewRegularOnly")
		}
		file, err := client.Open(target)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		if op == "readGitPage" {
			if request.Offset < 0 || request.Offset > info.Size() {
				return nil, ipc.ErrProtocol
			}
			token := fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
			if request.Offset > 0 && token != request.Conflict {
				return nil, errors.New("Git preview changed")
			}
			seeker, ok := file.(io.Seeker)
			if !ok {
				return nil, ipc.ErrProtocol
			}
			if _, err := seeker.Seek(request.Offset, io.SeekStart); err != nil {
				return nil, err
			}
			data, err := io.ReadAll(io.LimitReader(file, ipc.InspectionChunk))
			if err != nil {
				return nil, err
			}
			result.Diff = &ipc.GitDiff{Preview: &ipc.GitDiffPreview{Data: data, Size: info.Size(), MIME: http.DetectContentType(data), Token: token}}
			return result, nil
		}
		data, err := io.ReadAll(io.LimitReader(file, ipc.FilePreviewMax+1))
		if err != nil {
			return nil, err
		}
		contentType := http.DetectContentType(data)
		result.File = &ipc.FilePreview{Data: data[:min(len(data), ipc.FilePreviewMax)], Size: info.Size(), MIME: contentType,
			Binary: !strings.HasPrefix(contentType, "text/"), Truncated: len(data) > ipc.FilePreviewMax}
	default:
		return nil, ipc.ErrProtocol
	}
	return result, nil
}

func (p *FileService) Transfers() []ipc.FileTransfer {
	return p.TransfersFor(i18n.Chinese)
}

func (p *FileService) TransfersFor(language i18n.Language) []ipc.FileTransfer {
	p.tools.mu.Lock()
	defer p.tools.mu.Unlock()
	jobs := make([]ipc.FileTransfer, 0, len(p.tools.transfers))
	for _, job := range p.tools.transfers {
		state := job.state
		state.Error = i18n.ErrorText(language, job.failure)
		jobs = append(jobs, state)
	}
	slices.SortFunc(jobs, func(a, b ipc.FileTransfer) int { return strings.Compare(a.ID, b.ID) })
	return jobs
}

func (p *FileService) CancelTransfer(id string) {
	p.tools.mu.Lock()
	defer p.tools.mu.Unlock()
	if job := p.tools.transfers[id]; job != nil && job.cancel != nil {
		job.cancel()
	}
}

func (p *FileService) RetryTransfer(id, policy string) error {
	p.tools.mu.Lock()
	previous := p.tools.transfers[id]
	if previous == nil || previous.cancel != nil || previous.retrying || (previous.state.State != "failed" && previous.state.State != "cancelled" && previous.state.State != "conflict") {
		p.tools.mu.Unlock()
		return i18n.NewError("backend.transferCannotRetry")
	}
	request := previous.request
	previous.retrying = true
	p.tools.mu.Unlock()
	if policy != "" {
		request.Conflict = policy
	}
	err := p.StartTransfer(request)
	p.tools.mu.Lock()
	if err == nil {
		delete(p.tools.transfers, id)
	} else {
		previous.retrying = false
	}
	p.tools.mu.Unlock()
	return err
}

func (p *FileService) ClearCompletedTransfers() {
	p.tools.mu.Lock()
	defer p.tools.mu.Unlock()
	for id, job := range p.tools.transfers {
		if job.state.State == "complete" || job.state.State == "skipped" {
			delete(p.tools.transfers, id)
		}
	}
}

func (p *FileService) StartTransfer(request ipc.RemoteTool) error {
	if (request.Direction != "upload" && request.Direction != "download") || !filepath.IsAbs(request.LocalPath) ||
		len(request.Path) == 0 || !strings.HasPrefix(request.Directory, "/") {
		return i18n.NewError("backend.transferPathInvalid")
	}
	switch request.Conflict {
	case "", "ask", "overwrite", "skip", "rename":
	default:
		return i18n.NewError("backend.transferConflictActionInvalid")
	}
	ctx, cancel := context.WithCancel(p.ctx)
	id := rand.Text()
	job := &remoteTransfer{state: ipc.FileTransfer{ID: id, Direction: request.Direction, Path: path.Join(request.Directory, string(request.Path)), LocalPath: request.LocalPath, State: "queued"}, request: request, cancel: cancel}
	p.tools.mu.Lock()
	if len(p.tools.transfers) >= 48 {
		for key, old := range p.tools.transfers {
			if old.cancel == nil && (old.state.State == "complete" || old.state.State == "skipped") {
				delete(p.tools.transfers, key)
				break
			}
		}
	}
	if len(p.tools.transfers) >= 48 {
		p.tools.mu.Unlock()
		cancel()
		return i18n.NewError("backend.transferQueueFull")
	}
	p.tools.transfers[id] = job
	p.tools.mu.Unlock()
	go func() {
		defer cancel()
		var err error
		select {
		case p.tools.transferring <- struct{}{}:
			err = p.transferFile(ctx, request, job)
			<-p.tools.transferring
		case <-ctx.Done():
			err = ctx.Err()
		}
		p.tools.mu.Lock()
		job.cancel = nil
		switch {
		case err == nil:
			job.state.State = "complete"
		case ctx.Err() != nil:
			job.state.State = "cancelled"
		case errors.Is(err, errUploadConflict):
			job.state.State = "conflict"
		case errors.Is(err, errUploadSkipped):
			job.state.State = "skipped"
		default:
			job.state.State, job.failure = "failed", err
		}
		p.tools.mu.Unlock()
	}()
	return nil
}

func (p *FileService) transferFile(ctx context.Context, request ipc.RemoteTool, job *remoteTransfer) error {
	client, err := p.open(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	target, err := remotePath(client, request.Directory, request.Path, false)
	if err != nil {
		return err
	}
	if request.Direction == "download" {
		return p.downloadFiles(ctx, client, target, request, job)
	}
	return p.uploadSFTP(ctx, client, target, request, job)
}

func (p *FileService) beginTransfer(job *remoteTransfer, total int64) {
	p.tools.mu.Lock()
	job.state.State, job.state.Total = "running", total
	job.state.StartedUnixMillis = time.Now().UnixMilli()
	p.tools.mu.Unlock()
}

func (p *FileService) copyTransfer(ctx context.Context, dst io.Writer, src io.Reader, job *remoteTransfer) error {
	buffer := make([]byte, 64<<10)
	for ctx.Err() == nil {
		n, err := src.Read(buffer)
		if n > 0 {
			written, writeErr := dst.Write(buffer[:n])
			p.tools.mu.Lock()
			job.state.Bytes += int64(written)
			p.tools.mu.Unlock()
			if writeErr != nil {
				return writeErr
			}
			if written != n {
				return io.ErrShortWrite
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

type boundedOutput struct {
	skip     int64
	buffer   bytes.Buffer
	limit    int
	exceeded bool
}

func (b *boundedOutput) Bytes() []byte { return b.buffer.Bytes() }

func (b *boundedOutput) Write(data []byte) (int, error) {
	skipped := int(min(int64(len(data)), b.skip))
	b.skip -= int64(skipped)
	data = data[skipped:]
	if len(data) > b.limit-b.buffer.Len() {
		b.exceeded = true
		_, _ = b.buffer.Write(data[:max(0, b.limit-b.buffer.Len())])
		return len(data) + skipped, nil
	}
	wrote, err := b.buffer.Write(data)
	return wrote + skipped, err
}

func (p *Process) GitCommand(ctx context.Context, request ipc.RemoteTool) (ipc.RemoteOutput, error) {
	args := request.Command
	if !readOnlyGitArgs(args) || request.Offset < 0 {
		return ipc.RemoteOutput{}, errors.New("remote Git requires read-only arguments")
	}
	client, err := p.currentClient()
	if err != nil {
		return ipc.RemoteOutput{}, err
	}
	session, err := client.NewSession()
	if err != nil {
		return ipc.RemoteOutput{}, err
	}
	defer session.Close()
	stop := context.AfterFunc(ctx, func() { session.Close() })
	defer stop()
	var quoted []string
	for _, arg := range args {
		quoted = append(quoted, quote(arg))
	}
	out := &boundedOutput{limit: min(max(request.Limit, 1), 3<<20), skip: request.Offset}
	session.Stdout = out
	session.Stderr = io.Discard
	session.Stdin = bytes.NewReader(request.Input)
	cmd := "env -i PATH=\"$PATH\" LC_ALL=C GIT_OPTIONAL_LOCKS=0 GIT_TERMINAL_PROMPT=0 GIT_NO_LAZY_FETCH=1 GIT_NO_REPLACE_OBJECTS=1 GIT_LITERAL_PATHSPECS=1 GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null git " + strings.Join(quoted, " ")
	err = session.Run(cmd)
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		return ipc.RemoteOutput{Data: out.Bytes(), Exit: exit.ExitStatus(), Truncated: out.exceeded}, nil
	}
	return ipc.RemoteOutput{Data: out.Bytes(), Truncated: out.exceeded}, err
}

func readOnlyGitArgs(args []string) bool {
	if len(args) < 5 || args[0] != "--no-pager" || args[1] != "--no-optional-locks" || args[2] != "-C" ||
		!path.IsAbs(args[3]) || slices.ContainsFunc(args, func(s string) bool { return strings.ContainsRune(s, 0) }) {
		return false
	}
	args = args[4:]
	for len(args) >= 2 && args[0] == "-c" {
		value := args[1]
		switch value {
		case "core.fsmonitor=false", "core.untrackedCache=false", "core.hooksPath=/dev/null", "protocol.allow=never", "maintenance.auto=false", "gc.auto=0":
		default:
			if !strings.HasPrefix(value, "filter.") ||
				!(strings.HasSuffix(value, ".clean=") || strings.HasSuffix(value, ".process=") || strings.HasSuffix(value, ".required=false")) ||
				strings.Count(value, "=") != 1 {
				return false
			}
		}
		args = args[2:]
	}
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "config":
		return slices.Equal(args[1:], []string{"--null", "--name-only", "--get-regexp", `^filter\..*\.(clean|smudge|process|required)$`})
	case "cat-file":
		return len(args) == 3 && (args[1] == "blob" || args[1] == "-s") && !strings.HasPrefix(args[2], "-")
	case "rev-parse", "status", "log", "rev-list", "diff", "diff-tree", "ls-tree", "ls-files":
	default:
		return false
	}
	for _, arg := range args[1:] {
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "--max-count=") || strings.HasPrefix(arg, "--skip=") {
			continue
		}
		switch arg {
		case "--show-toplevel", "--verify", "--quiet", "--porcelain=v2", "-z", "--branch", "--ahead-behind", "--untracked-files=all", "--renames",
			"--ignore-submodules=dirty", "--no-show-signature", "--no-notes", "--format=%H%x00%ct%x00%an%x00%s", "--parents", "-n",
			"--root", "--no-commit-id", "--name-status", "--name-only", "-r", "-M", "--no-relative", "--ours", "--cached", "--no-index", "--no-ext-diff",
			"--no-textconv", "--no-color", "--no-renames", "--submodule=short", "--no-indent-heuristic", "--diff-algorithm=myers", "-U3", "-p",
			"--full-tree", "--stage", "--full-name", "--src-prefix=a/", "--dst-prefix=b/",
			"--output-indicator-old=-", "--output-indicator-new=+", "--output-indicator-context= ":
		case "--numstat", "--ignore-all-space", "--format=%H%x00%ct%x00%an%x00%s%x00%B":
		default:
			return false
		}
	}
	return true
}

type remoteForward struct {
	rule     model.SSHForward
	listener net.Listener
	cancel   context.CancelFunc
}

func (p *Process) restoreForwards(rules []model.SSHForward) {
	for _, rule := range rules {
		if rule.Paused {
			p.pauseForward(rule)
			continue
		}
		_ = p.StartForward(rule)
	}
}

func (p *Process) stopForwards() []model.SSHForward {
	p.tools.mu.Lock()
	old := p.tools.forwards
	p.tools.forwards = make(map[string]*remoteForward)
	p.tools.mu.Unlock()
	rules := make([]model.SSHForward, 0, len(old))
	for _, f := range old {
		f.close()
		rules = append(rules, f.rule)
	}
	return rules
}

func (p *Process) Forwards() []model.SSHForward {
	p.tools.mu.Lock()
	defer p.tools.mu.Unlock()
	rules := make([]model.SSHForward, 0, len(p.tools.forwards))
	for _, forward := range p.tools.forwards {
		rules = append(rules, forward.rule)
	}
	slices.SortFunc(rules, func(a, b model.SSHForward) int { return strings.Compare(a.ID, b.ID) })
	return rules
}

func (p *Process) StopForward(id string) {
	p.tools.mu.Lock()
	forward := p.tools.forwards[id]
	delete(p.tools.forwards, id)
	p.tools.mu.Unlock()
	forward.close()
}

func (p *Process) PauseForward(id string) error {
	p.tools.mu.Lock()
	forward := p.tools.forwards[id]
	if forward == nil {
		p.tools.mu.Unlock()
		return i18n.NewError("backend.forwardRuleMissing")
	}
	rule := forward.rule
	rule.Paused, rule.Error = true, ""
	p.tools.forwards[id] = &remoteForward{rule: rule}
	p.tools.mu.Unlock()
	forward.close()
	return nil
}

func (p *Process) pauseForward(rule model.SSHForward) {
	p.tools.mu.Lock()
	p.tools.forwards[rule.ID] = &remoteForward{rule: rule}
	p.tools.mu.Unlock()
}

func (f *remoteForward) close() {
	if f == nil {
		return
	}
	if f.cancel != nil {
		f.cancel()
	}
	if f.listener != nil {
		f.listener.Close()
	}
}

func (p *Process) StartForward(rule model.SSHForward) error {
	if err := rule.Validate(); err != nil {
		return err
	}
	client, err := p.currentClient()
	if err != nil {
		return err
	}
	rule.Paused, rule.Error = false, ""
	if rule.BindHost == "" {
		rule.BindHost = "127.0.0.1"
	}
	forward := &remoteForward{rule: rule}
	p.tools.mu.Lock()
	if old := p.tools.forwards[rule.ID]; old != nil && (old.listener != nil || old.cancel != nil) {
		p.tools.mu.Unlock()
		return i18n.NewError("backend.forwardAlreadyRunning")
	}
	ctx, cancel := context.WithCancel(p.ctx)
	forward.cancel = cancel
	p.tools.forwards[rule.ID] = forward
	p.tools.mu.Unlock()
	listener, err := listenForward(client, rule)
	p.tools.mu.Lock()
	if p.tools.forwards[rule.ID] != forward {
		p.tools.mu.Unlock()
		if listener != nil {
			listener.Close()
		}
		return i18n.NewError("backend.forwardStartCancelled")
	}
	if err != nil {
		forward.rule.Error, forward.cancel = err.Error(), nil
		p.tools.mu.Unlock()
		cancel()
		return nil
	}
	forward.listener = listener
	p.tools.mu.Unlock()
	go runForward(ctx, client, listener, rule)
	return nil
}
