package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func (d *Daemon) gitChangedLocked(sessionID string) {
	d.gitVersions[sessionID]++
	if len(d.gitWatchers) == 0 {
		return
	}
	frame := ipc.Marshal(ipc.GitUpdates, 0, 0, 0, d.gitVersions)
	for peer := range d.gitWatchers {
		peer.Send(frame)
	}
}

func (d *Daemon) refreshGitWrite(sessionID, worktree string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	affected := []string{sessionID}
	for _, session := range d.state.Sessions {
		if session.ID == sessionID {
			continue
		}
		for _, tab := range session.Tabs {
			if tab.Kind == model.GitTab && tab.HostID == "" &&
				(tab.Directory == worktree || strings.HasPrefix(tab.Directory, worktree+string(filepath.Separator))) {
				affected = append(affected, session.ID)
				break
			}
		}
	}
	for _, id := range affected {
		d.gitVersions[id]++
	}
	if len(d.gitWatchers) > 0 {
		frame := ipc.Marshal(ipc.GitUpdates, 0, 0, 0, d.gitVersions)
		for peer := range d.gitWatchers {
			peer.Send(frame)
		}
	}
}

func (d *Daemon) inspect(ctx context.Context, req ipc.Control) ipc.Result {
	return d.inspectWithProgress(ctx, req, nil, nil)
}

func (d *Daemon) inspectWithProgress(ctx context.Context, req ipc.Control, progress func(ipc.GitRepositoryEntry), fileProgress func([]ipc.FileMatch)) ipc.Result {
	select {
	case d.inspectSlots <- struct{}{}:
		defer func() { <-d.inspectSlots }()
	case <-ctx.Done():
		return fail(ctx.Err())
	case <-d.stopping:
		return fail(os.ErrClosed)
	}
	switch req.Op {
	case "openRemoteTab", "remoteFileList", "remoteFileRead", "remoteFileChange", "remoteFileNavigate", "remoteFileTerminal", "remoteTransferStart", "remoteTransferList", "remoteTransferCancel", "remoteTransferRetry", "remoteTransferClear", "gitStatus", "gitLog", "gitCommitFiles", "gitDiff":
		remote, hostID, directory := d.findRemoteHost(req)
		if hostID != "" {
			return d.remoteInspection(ctx, req, remote, hostID, directory)
		}
		if capability := ipc.InspectionCapability(req.Op); capability == ipc.RemoteToolsV1 || capability == ipc.SFTPPolishV1 {
			return fail(i18n.NewError("backend.remoteTabHostMissing"))
		}
	}
	root, info, err := d.openInspectionRoot(req)
	if err != nil {
		return fail(err)
	}
	defer root.Close()
	result := &ipc.InspectionResult{Root: info}
	switch req.Op {
	case "openInspectionTab":
		if req.TabKind != model.FilesTab && req.TabKind != model.GitTab {
			return fail(errors.New("invalid inspection tab kind"))
		}
		target, err := resolveInspectionPath(root, req.Inspect.Path)
		if err != nil {
			return fail(err)
		}
		dir := string(target.Absolute)
		if !target.Directory {
			if req.TabKind == model.GitTab {
				dir = filepath.Dir(dir)
			} else {
				// Git-to-Files navigation uses the existing inspection root.
				dir, err = filepath.EvalSymlinks(root.Name())
				if err != nil {
					return fail(err)
				}
				result.Path = &target
			}
		}
		if req.TabKind == model.GitTab {
			repo, err := openGit(ctx, dir)
			if err != nil {
				return fail(err)
			}
			if !repo.exists {
				if len(req.Inspect.Path) != 0 && string(req.Inspect.Path) != "." {
					return fail(i18n.NewError("backend.directoryOutsideGit"))
				}
				result.Root.Path = dir
				return d.openInspectionTab(req, result)
			}
			top, err := repo.run(ctx, nil, 64<<10, "rev-parse", "--show-toplevel")
			if err != nil {
				return fail(err)
			}
			dir, err = filepath.EvalSymlinks(strings.TrimSuffix(string(top), "\n"))
			if err != nil {
				return fail(err)
			}
			if !target.Directory {
				path, err := filepath.Rel(dir, string(target.Absolute))
				if err != nil || !filepath.IsLocal(path) {
					return fail(i18n.NewError("backend.fileOutsideRepository"))
				}
				target.Relative = []byte(filepath.ToSlash(path))
				result.Path = &target
			}
		}
		result.Root.Path = dir
		return d.openInspectionTab(req, result)
	case "discoverGit":
		found := discoverRepositoriesSkipping(ctx, root, req.Inspect.GitIgnoreDirectories, discoveryTopLevelSkips(info.Path), progress)
		result.Repositories = &found
	case "gitWorktrees", "openGitWorktree":
		directory := info.Path
		var scope *os.Root
		if req.Op == "gitWorktrees" && len(req.Inspect.Path) != 0 {
			target, err := resolveInspectionPath(root, req.Inspect.Path)
			if err != nil {
				return fail(err)
			}
			if !target.Directory {
				return fail(i18n.NewError("backend.repositoryDirectoryRequired"))
			}
			directory, scope = string(target.Absolute), root
		}
		repo, err := openGit(ctx, directory)
		if err != nil {
			return fail(err)
		}
		worktrees, err := listWorktrees(ctx, repo, scope)
		if err != nil {
			return fail(err)
		}
		if req.Op == "openGitWorktree" {
			target := string(req.Inspect.Path)
			if !slices.ContainsFunc(worktrees, func(entry ipc.GitRepositoryEntry) bool { return string(entry.Path) == target }) {
				return fail(i18n.NewError("backend.worktreeMissing"))
			}
			real, err := filepath.EvalSymlinks(target)
			if err != nil || real != target {
				return fail(i18n.NewError("backend.worktreePathChanged"))
			}
			req.TabKind = model.GitTab
			result.Root.Path = real
			return d.openInspectionTab(req, result)
		}
		result.Repositories = &ipc.GitDiscovery{Entries: worktrees}
	case "searchFiles":
		matches, err := searchInspectionFiles(ctx, root, req.Inspect)
		if err != nil {
			return fail(err)
		}
		result.Search = &matches
	case "findFileNames", "findInFiles":
		matches, err := searchWorkspaceFiles(ctx, root, req.Inspect, req.Op == "findFileNames", fileProgress)
		if err != nil {
			return fail(err)
		}
		result.Search = &matches
	case "openDocument", "saveDocument":
		if req.Inspect.Root == "" {
			return fail(errors.New("select an inspection directory"))
		}
		path, err := inspectionPath(req.Inspect.Path, false)
		if err != nil {
			return fail(err)
		}
		if req.Op == "openDocument" && req.Inspect.TrackDocument {
			tracked, err := openTrackedWorkspaceDocument(ctx, root, req.Inspect)
			if err != nil {
				return fail(err)
			}
			tracked.Root = info
			return ipc.Result{Inspect: &tracked}
		}
		var file ipc.FilePreview
		var identity *string
		if req.Inspect.TrackDocument {
			identity = &result.DocumentIdentity
		}
		if req.Op == "openDocument" {
			file, err = readWorkspaceDocument(root, path)
		} else {
			d.fileSaveMu.Lock()
			if req.Inspect.DocumentCreate && req.Inspect.DocumentRevision == "" {
				file, err = createWorkspaceDocumentIdentity(ctx, root, req.Inspect.Path, req.Inspect.DocumentData, &result.DocumentIdentity)
			} else {
				file, result.FileConflict, err = saveWorkspaceDocumentIdentity(ctx, root, path, req.Inspect.DocumentRevision, req.Inspect.DocumentData, req.Inspect.DocumentIdentity, identity)
			}
			if err == nil && !result.FileConflict {
				d.recordFilesAIUserSave(ctx, root, path, time.Now())
			}
			d.fileSaveMu.Unlock()
			if err == nil && !result.FileConflict {
				d.mu.Lock()
				d.gitChangedLocked(req.SessionID)
				d.mu.Unlock()
			}
			if errors.Is(err, errWorkspaceDocumentReplaced) {
				result.DocumentStatus = "missing"
				return ipc.Result{Inspect: result}
			}
			if identity != nil && !req.Inspect.DocumentCreate && errors.Is(err, os.ErrNotExist) {
				if _, checkErr := root.Lstat(path); errors.Is(checkErr, os.ErrNotExist) {
					result.DocumentStatus = "missing"
					return ipc.Result{Inspect: result}
				}
			}
		}
		if err != nil {
			return fail(err)
		}
		result.File = &file
	case "createFile", "createDirectory", "renameFile", "copyFile", "trashFile":
		if req.Inspect.Root == "" {
			return fail(errors.New("select an inspection directory"))
		}
		target, err := editInspectionFile(ctx, root, req.Op, req.Inspect)
		if err != nil {
			return fail(err)
		}
		result.Path = &target
		d.mu.Lock()
		d.gitChangedLocked(req.SessionID)
		d.mu.Unlock()
	case "resolveFilePath", "pinFileRoot", "openFileSplit", "openFileSession", "openFileTerminalTab":
		target, err := resolveInspectionPath(root, req.Inspect.Path)
		if err != nil {
			return fail(err)
		}
		result.Path = &target
		if req.Op == "resolveFilePath" {
			break
		}
		dir := string(target.Absolute)
		if !target.Directory {
			if req.Op != "openFileSplit" && req.Op != "openFileTerminalTab" {
				return fail(errors.New("select a directory"))
			}
			dir = filepath.Dir(dir)
		}
		switch req.Op {
		case "pinFileRoot":
			d.mu.Lock()
			defer d.mu.Unlock()
			next := d.state.Clone()
			session := next.Session(req.SessionID)
			if session == nil {
				return fail(errors.New("session no longer exists"))
			}
			if tab := session.Tab(req.TabID); tab != nil && tab.Kind == model.FilesTab {
				tab.Directory = dir
			} else {
				session.FileRoot = dir
			}
			if err := d.save(next); err != nil {
				return fail(err)
			}
			return ipc.Result{State: new(d.state.Clone()), Inspect: result}
		case "openFileSplit":
			if req.NodeID == "" {
				out := d.mutateInDirectory(ipc.Control{Op: "createTab", SessionID: req.SessionID, Command: model.Command{Kind: model.Shell}}, dir)
				out.Inspect = result
				return out
			}
			out := d.mutateInDirectory(ipc.Control{Op: "split", SessionID: req.SessionID, PaneID: req.NodeID, Direction: model.Across}, dir)
			out.Inspect = result
			return out
		case "openFileSession":
			out := d.mutate(ipc.Control{Op: "create", Dir: dir, Command: model.Command{Kind: model.Shell}})
			out.Inspect = result
			return out
		case "openFileTerminalTab":
			out := d.mutateInDirectory(ipc.Control{Op: "createTab", SessionID: req.SessionID, Command: model.Command{Kind: model.Shell}}, dir)
			out.Inspect = result
			return out
		}
	case "listDir", "readFile":
		path, err := inspectionPath(req.Inspect.Path, req.Op == "listDir")
		if err != nil {
			return fail(err)
		}
		if req.Op == "listDir" {
			entries, err := listDirectory(ctx, root, path, directoryOptions{respectIgnore: req.Inspect.RespectIgnore, hideDotfiles: req.Inspect.HideDotfiles})
			if err != nil {
				return fail(err)
			}
			result.Directory = &entries
		} else {
			file, err := readFilePreview(root, path)
			if err != nil {
				return fail(err)
			}
			result.File = &file
		}
	default:
		repo, err := openGit(ctx, info.Path)
		if err != nil {
			return fail(err)
		}
		switch req.Op {
		case "gitStatus":
			d.mu.Lock()
			snapshot := d.filesAI.state.Sequence
			trackFilesAI := d.state.Settings.FileAIMarksEnabled() && len(d.filesAI.state.Repositories) != 0
			d.mu.Unlock()
			status, statusErr := repo.workbenchStatus(ctx)
			if statusErr == nil && status.Repository && trackFilesAI {
				if root := filesAIRepoRoot(ctx, repo); root != "" {
					projectFilesAIStatus(&status, d.reconcileFilesAIStatus(root, repo.prefix, status, snapshot))
				}
			}
			result.Status, err = &status, statusErr
			if status.Repository {
				result.GitWriteMode = ipc.GitWriteLocal
			}
		case "gitLog":
			var page ipc.GitHistory
			page, err = repo.history(ctx, req.Inspect)
			result.Commits, result.History = page.Commits, &page
		case "gitCommitFiles":
			var detail ipc.GitCommit
			detail, result.Changes, err = repo.commitDetail(ctx, req.Inspect.Commit)
			result.Commit = &detail
		case "gitDiff":
			diff, diffErr := repo.diff(ctx, root, req.Inspect)
			result.Diff, err = &diff, diffErr
		default:
			err = ipc.ErrProtocol
		}
		if err != nil {
			return fail(err)
		}
	}
	return ipc.Result{Inspect: result}
}

func resolveInspectionPath(root *os.Root, raw []byte) (ipc.ResolvedFilePath, error) {
	name, err := inspectionPath(raw, true)
	if err != nil {
		return ipc.ResolvedFilePath{}, err
	}
	info, err := root.Stat(name)
	if err != nil {
		return ipc.ResolvedFilePath{}, err
	}
	base, err := filepath.EvalSymlinks(root.Name())
	if err != nil {
		return ipc.ResolvedFilePath{}, err
	}
	path := filepath.Join(base, name)
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ipc.ResolvedFilePath{}, err
	}
	relative, err := filepath.Rel(base, real)
	if err != nil || !filepath.IsLocal(relative) {
		return ipc.ResolvedFilePath{}, errors.New("path is outside the inspection root")
	}
	if _, err := inspectionPath([]byte(relative), true); err != nil {
		return ipc.ResolvedFilePath{}, err
	}
	current, err := os.Stat(real)
	if err != nil {
		return ipc.ResolvedFilePath{}, err
	}
	if !os.SameFile(info, current) {
		return ipc.ResolvedFilePath{}, errors.New("file changed during path resolution")
	}
	return ipc.ResolvedFilePath{Absolute: []byte(real), Relative: []byte(filepath.ToSlash(name)), Directory: info.IsDir()}, nil
}

func inspectionPath(raw []byte, allowRoot bool) (string, error) {
	name := string(raw)
	if (name == "" || name == ".") && allowRoot {
		return ".", nil
	}
	if name == "" || name == "." || strings.IndexByte(name, 0) >= 0 || !filepath.IsLocal(name) ||
		(len(name) >= 2 && name[1] == ':' && ((name[0] >= 'A' && name[0] <= 'Z') || (name[0] >= 'a' && name[0] <= 'z'))) {
		return "", errors.New("invalid relative path")
	}
	for part := range strings.SplitSeq(filepath.ToSlash(name), "/") {
		if part == ".." || strings.EqualFold(part, ".git") || (runtime.GOOS == "windows" && strings.Contains(part, ":")) {
			return "", errors.New("invalid relative path")
		}
	}
	return filepath.Clean(name), nil
}

func (d *Daemon) openInspectionRoot(req ipc.Control) (*os.Root, ipc.InspectionRoot, error) {
	d.mu.Lock()
	session := d.state.Session(req.SessionID)
	if session == nil {
		d.mu.Unlock()
		return nil, ipc.InspectionRoot{}, errors.New("session is unavailable")
	}
	dir := session.Dir
	pinned := session.FileRoot
	fixed := ""
	if tab := session.Tab(req.TabID); tab != nil && !tab.IsTerminal() && !(req.Op == "openInspectionTab" && req.Inspect.UseSessionDir) {
		if tab.HostID != "" {
			d.mu.Unlock()
			return nil, ipc.InspectionRoot{}, i18n.NewError("backend.localDirectoryOnly")
		}
		fixed = tab.Directory
	}
	var current string
	var remote bool
	if req.PaneID != "" {
		pane := session.Pane(req.PaneID)
		if pane == nil {
			d.mu.Unlock()
			return nil, ipc.InspectionRoot{}, errors.New("pane is unavailable")
		}
		current, remote = pane.CurrentDir, pane.CurrentDirRemote
		if pane.ViewKind != "" && !remote {
			fixed = pane.CurrentDir
		}
	}
	d.mu.Unlock()

	info := ipc.InspectionRoot{Path: dir}
	if fixed != "" {
		real, err := filepath.EvalSymlinks(fixed)
		if err != nil {
			return nil, info, err
		}
		if filepath.Clean(fixed) != real {
			return nil, info, errors.New("inspection tab directory changed")
		}
		root, err := os.OpenRoot(fixed)
		if err != nil {
			return nil, info, err
		}
		return verifyInspectionRoot(req, root, ipc.InspectionRoot{Path: fixed})
	}
	capability := ipc.InspectionCapability(req.Op)
	files := capability == ipc.FilesV1 || capability == ipc.FileActionsV1 || capability == ipc.FileWritesV1 || capability == ipc.FileSearchV1 || capability == ipc.WorkspaceSearchV1 || capability == ipc.FileDocumentV1
	if files {
		if req.Inspect.UsePinnedRoot && filepath.IsAbs(pinned) {
			real, err := filepath.EvalSymlinks(pinned)
			if err != nil {
				return nil, info, err
			}
			if filepath.Clean(pinned) != real {
				return nil, info, errors.New("pinned inspection directory changed")
			}
			root, err := os.OpenRoot(pinned)
			if err != nil {
				return nil, info, err
			}
			return verifyInspectionRoot(req, root, ipc.InspectionRoot{Path: pinned})
		}
	}
	if (files || capability == ipc.GitV1 && req.PaneID != "" || req.Op == "openInspectionTab") && !req.Inspect.UseSessionDir {
		switch {
		case remote:
			info.Fallback = "remote"
		case filepath.IsAbs(current):
			if root, err := os.OpenRoot(current); err == nil {
				info.Path = current
				return verifyInspectionRoot(req, root, info)
			}
			info.Fallback = "unavailable"
		default:
			info.Fallback = "unknown"
		}
	}
	if !filepath.IsAbs(dir) {
		return nil, info, errors.New("session directory is unavailable")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, info, err
	}
	return verifyInspectionRoot(req, root, info)
}

func verifyInspectionRoot(req ipc.Control, root *os.Root, info ipc.InspectionRoot) (*os.Root, ipc.InspectionRoot, error) {
	if req.Inspect.Root != "" && req.Inspect.Root != info.Path {
		root.Close()
		return nil, info, errors.New("inspection directory changed")
	}
	return root, info, nil
}
