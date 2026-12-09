package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func (d *Daemon) findRemoteHost(request ipc.Control) (*terminal, string, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	session := d.state.Session(request.SessionID)
	if session == nil {
		if request.Op == "openRemoteTab" && request.SessionID == "" && request.TabKind == model.SFTPTab {
			return nil, request.SSHHost.ID, ""
		}
		return nil, "", ""
	}
	tab := session.Tab(request.TabID)
	if tab == nil {
		tab = session.Tab(session.ActiveTab)
	}
	if request.Op == "openRemoteTab" && request.TabKind == model.SFTPTab && request.SSHHost.ID != "" {
		if tab == nil || tab.HostID != request.SSHHost.ID {
			return nil, request.SSHHost.ID, ""
		}
	}
	if tab == nil || tab.HostID == "" {
		return nil, "", ""
	}
	directory := tab.Directory
	if tab.Kind == model.SSHTab {
		pane := session.Pane(request.PaneID)
		if pane != nil && session.TabForPane(pane.ID) == tab {
			if pane.ViewKind != "" {
				directory = pane.CurrentDir
			}
			if live := d.terminals[pane.ID]; live != nil && live.host != nil {
				return live, tab.HostID, pane.CurrentDir
			}
		}
		if directory == "" && len(tab.Panes) != 0 {
			directory = tab.Panes[0].CurrentDir
		}
	}
	for _, candidate := range session.Tabs {
		if candidate.HostID != tab.HostID || candidate.Kind != model.SSHTab {
			continue
		}
		for _, pane := range candidate.Panes {
			if live := d.terminals[pane.ID]; live != nil && live.host != nil && pane.Status == model.Running &&
				live.host.client.Welcome.Capabilities&ipc.RemoteToolsV1 != 0 {
				return live, tab.HostID, directory
			}
		}
	}
	return nil, tab.HostID, directory
}

func (d *Daemon) remoteInspection(ctx context.Context, request ipc.Control, terminal *terminal, hostID, directory string) ipc.Result {
	var workspace *ftpWorkspace
	var tunneledHost *model.SSHHost
	var ftpPassword string
	var ftpMode bool
	if isRemoteFileRequest(request) {
		d.mu.Lock()
		host := d.state.SSHHost(hostID)
		d.mu.Unlock()
		if host == nil {
			return fail(i18n.NewError("backend.hostMissing"))
		}
		config := host.TransferConfig()
		if !config.Enabled {
			return fail(i18n.NewError("backend.fileTransferDisabled"))
		}
		ftpMode = config.Protocol == model.FTP || config.Protocol == model.FTPS
		if ftpMode {
			var err error
			workspace, err = d.ftpWorkspace(hostID, terminal)
			if err != nil {
				return fail(err)
			}
			if workspace.terminal != nil {
				terminal, ftpPassword = workspace.terminal, workspace.password
				tunneledHost = &model.SSHHost{ID: host.ID, FileTransfer: &config}
				workspace = nil
			}
		}
	}
	if terminal == nil && workspace == nil {
		return fail(i18n.NewError("backend.sshTerminalRequired"))
	}
	invoke := func(r ipc.Control) (ipc.Result, error) {
		if workspace != nil {
			return workspace.invoke(ctx, r)
		}
		var res ipc.Result
		peer, err := dialRemoteTool(ctx, terminal)
		if err != nil {
			return res, fmt.Errorf("connect to SSH tools: %w", err)
		}
		defer peer.Close()
		if tunneledHost != nil {
			r.SSHHost, r.FTPSecret = *tunneledHost, ftpPassword
		}
		if err := peer.Call(ctx, r, &res); err != nil {
			return ipc.Result{}, fmt.Errorf("SSH %s: %w", r.Name, err)
		}
		return res, nil
	}
	runFile := func(op string, relative []byte) (*ipc.InspectionResult, error) {
		result, err := invoke(ipc.Control{Op: "sshTool", Name: op, RemoteTool: ipc.RemoteTool{Directory: directory, Path: relative}})
		if err != nil {
			return nil, err
		}
		if result.Inspect == nil {
			return nil, fmt.Errorf("missing SSH %s response: %w", op, ipc.ErrProtocol)
		}
		return result.Inspect, nil
	}
	switch request.Op {
	case "openRemoteTab":
		if request.TabKind != model.SFTPTab && request.TabKind != model.GitTab {
			return fail(fmt.Errorf("unsupported remote tab kind %q", request.TabKind))
		}
		resolved, err := runFile("root", request.Inspect.Path)
		if err != nil && ftpMode && directory != "" && len(request.Inspect.Path) == 0 {
			// FTP logins may use a different root from the terminal.
			directory = ""
			resolved, err = runFile("root", nil)
		}
		if err != nil {
			return fail(err)
		}
		if request.TabKind == model.GitTab {
			repo, err := remoteRepository(ctx, terminal, resolved.Root.Path)
			if err != nil {
				return fail(err)
			}
			if !repo.exists {
				return fail(i18n.NewError("backend.remoteDirectoryOutsideGit"))
			}
			resolved.Root.Path = repo.dir
		}
		return d.openRemoteInspectionTab(request, hostID, resolved.Root.Path)
	case "remoteFileChange":
		if !ftpMode && terminal.host.client.Welcome.Capabilities&ipc.RemoteFileChangesV1 == 0 {
			return fail(i18n.NewError("backend.remoteFileNeedsNewTerminal"))
		}
		switch request.Name {
		case "mkdir", "rename", "delete", "chmod", "permissions":
		default:
			return fail(ipc.ErrProtocol)
		}
		answer, err := invoke(ipc.Control{Op: "sshTool", Name: request.Name, RemoteTool: ipc.RemoteTool{
			Directory: directory, Path: request.RemoteTool.Path, NewName: request.RemoteTool.NewName, Permissions: request.RemoteTool.Permissions,
		}})
		if err != nil {
			return fail(err)
		}
		return answer
	case "remoteFileList", "remoteFileRead":
		mode := "list"
		if request.Op == "remoteFileRead" {
			mode = "read"
		}
		result, err := runFile(mode, request.Inspect.Path)
		if err != nil {
			return fail(err)
		}
		return ipc.Result{Inspect: result}
	case "remoteFileNavigate", "remoteFileTerminal":
		if request.RemoteTool.Parents < 0 || request.RemoteTool.Parents > 256 || (request.RemoteTool.Parents != 0 && len(request.Inspect.Path) != 0) {
			return fail(ipc.ErrProtocol)
		}
		base := directory
		for range request.RemoteTool.Parents {
			base = path.Dir(base)
		}
		resolved, err := invoke(ipc.Control{Op: "sshTool", Name: "root", RemoteTool: ipc.RemoteTool{Directory: base, Path: request.Inspect.Path}})
		if err != nil {
			return fail(err)
		}
		if resolved.Inspect == nil || !path.IsAbs(resolved.Inspect.Root.Path) {
			return fail(ipc.ErrProtocol)
		}
		target := resolved.Inspect.Root.Path
		if request.Op == "remoteFileTerminal" {
			if ftpMode {
				return fail(i18n.NewError("backend.fileDirectoryIsFTP"))
			}
			result := d.mutateInDirectory(ipc.Control{Op: "split", SessionID: request.SessionID, PaneID: terminal.paneID, Direction: model.Across, TabKind: model.SSHTab}, target)
			result.Inspect = resolved.Inspect
			return result
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		next := d.state.Clone()
		session := next.Session(request.SessionID)
		if session == nil {
			return fail(i18n.NewError("backend.sessionClosed"))
		}
		tab := session.Tab(request.TabID)
		if tab == nil || tab.HostID != hostID {
			return fail(i18n.NewError("backend.remoteDirectoryChanged"))
		}
		pane := session.Pane(request.PaneID)
		if pane != nil && pane.ViewKind == model.FilesTab && session.TabForPane(pane.ID) == tab && pane.CurrentDir == directory {
			pane.CurrentDir = target
		} else if tab.Kind == model.SFTPTab && tab.Directory == directory {
			tab.Directory = target
		} else {
			return fail(i18n.NewError("backend.remoteDirectoryChanged"))
		}
		if err := d.save(next); err != nil {
			return fail(err)
		}
		return ipc.Result{SessionID: session.ID, TabID: tab.ID, State: new(d.state.Clone()), Inspect: resolved.Inspect}
	case "remoteTransferStart", "remoteTransferList", "remoteTransferCancel", "remoteTransferRetry", "remoteTransferClear":
		polished := ftpMode || terminal.host.client.Welcome.Capabilities&ipc.SFTPPolishV1 != 0
		if request.Op == "remoteTransferClear" && !polished {
			return fail(i18n.NewError("backend.remoteOperationNeedsNewHost"))
		}
		if request.Op == "remoteTransferStart" && !polished && request.RemoteTool.Conflict != "" {
			return fail(i18n.NewError("backend.fileConflictNeedsNewHost"))
		}
		request.RemoteTool.Directory = directory
		request.Settings.Language = d.language()
		reply, err := invoke(request)
		if err != nil {
			return fail(err)
		}
		return reply
	case "gitStatus", "gitLog", "gitCommitFiles", "gitDiff":
		repo, err := remoteRepository(ctx, terminal, directory)
		if err != nil {
			return fail(err)
		}
		result := &ipc.InspectionResult{Root: ipc.InspectionRoot{Path: repo.dir}}
		switch request.Op {
		case "gitStatus":
			status, readErr := repo.workbenchStatus(ctx)
			result.Status, err = &status, readErr
			if status.Repository {
				result.GitWriteMode = ipc.GitWriteTerminal
				if terminal.host.client.Welcome.Capabilities&ipc.SSHGitWriteV1 != 0 {
					probe, err := invoke(ipc.Control{Op: "sshTool", Name: "gitWriteProbe"})
					if err == nil && probe.GitWriteCapabilities&ipc.SSHGitWriteV1 != 0 {
						result.GitWriteMode = ipc.GitWriteSSH
					}
				}
			}
		case "gitLog":
			var page ipc.GitHistory
			page, err = repo.history(ctx, request.Inspect)
			result.Commits, result.History = page.Commits, &page
		case "gitCommitFiles":
			if repo.legacyRemote {
				result.Changes, err = repo.commitFiles(ctx, request.Inspect.Commit)
			} else {
				var detail ipc.GitCommit
				detail, result.Changes, err = repo.commitDetail(ctx, request.Inspect.Commit)
				result.Commit = &detail
			}
		case "gitDiff":
			repo.remotePreview = func(relative string) (gitDiffSide, error) {
				answer, err := invoke(ipc.Control{Op: "sshTool", Name: "read", RemoteTool: ipc.RemoteTool{Directory: repo.dir, Path: []byte(relative)}})
				if err != nil {
					return gitDiffSide{}, err
				}
				if answer.Inspect == nil || answer.Inspect.File == nil {
					return gitDiffSide{}, ipc.ErrProtocol
				}
				file := answer.Inspect.File
				return gitDiffSide{data: file.Data, size: file.Size, binary: file.Binary, truncated: file.Truncated,
					page: func(offset int64, token string) (*ipc.GitDiffPreview, error) {
						out, err := invoke(ipc.Control{Op: "sshTool", Name: "readGitPage", RemoteTool: ipc.RemoteTool{
							Directory: repo.dir, Path: []byte(relative), Offset: offset, Conflict: token,
						}})
						if err != nil {
							return nil, err
						}
						if out.Inspect == nil || out.Inspect.Diff == nil || out.Inspect.Diff.Preview == nil {
							return nil, ipc.ErrProtocol
						}
						return out.Inspect.Diff.Preview, nil
					}}, nil
			}
			diff, readErr := repo.diff(ctx, nil, request.Inspect)
			result.Diff, err = &diff, readErr
		}
		if err != nil {
			return fail(err)
		}
		return ipc.Result{Inspect: result}
	}
	return fail(ipc.ErrProtocol)
}

func (d *Daemon) openRemoteInspectionTab(request ipc.Control, hostID, directory string) ipc.Result {
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	session := next.Session(request.SessionID)
	if session == nil {
		if request.SessionID != "" || request.TabKind != model.SFTPTab {
			return fail(i18n.NewError("backend.sessionClosed"))
		}
		host := next.SSHHost(hostID)
		if host == nil {
			return fail(i18n.NewError("backend.hostMissing"))
		}
		next.Sessions = append(next.Sessions, model.Session{ID: rand.Text(), Name: host.Name, NameMode: "auto", HostID: "local", Dir: d.store.Directory(), GroupID: model.Ungrouped})
		session = &next.Sessions[len(next.Sessions)-1]
	}
	id := ""
	for _, tab := range session.Tabs {
		if tab.Kind == request.TabKind && tab.HostID == hostID && tab.Directory == directory {
			id = tab.ID
			break
		}
	}
	if id == "" {
		id = rand.Text()
		session.Tabs = append(session.Tabs, model.Tab{ID: id, Kind: request.TabKind, Directory: directory, HostID: hostID})
	}
	session.SelectTab(id)
	if err := d.save(next); err != nil {
		return fail(err)
	}
	return ipc.Result{SessionID: session.ID, TabID: id, State: new(d.state.Clone()), Inspect: &ipc.InspectionResult{Root: ipc.InspectionRoot{Path: directory}}}
}

type remoteGitExit int

func (exit remoteGitExit) Error() string {
	return fmt.Sprintf("remote Git exited with status %d", int(exit))
}

func remoteRepository(ctx context.Context, term *terminal, directory string) (gitRepository, error) {
	if !path.IsAbs(directory) && directory == "" {
		directory = "."
	}
	runner := func(ctx context.Context, stdin []byte, offset int64, limit int, args []string) ([]byte, error) {
		var response ipc.Result
		peer, err := dialRemoteTool(ctx, term)
		if err != nil {
			return nil, err
		}
		defer peer.Close()
		err = peer.Call(ctx, ipc.Control{Op: "sshTool", Name: "git", RemoteTool: ipc.RemoteTool{Command: args, Input: stdin, Limit: limit, Offset: offset}}, &response)
		if err != nil {
			return nil, err
		}
		if response.RemoteOutput == nil {
			return nil, errors.New("SSH host returned no Git output")
		}
		out := response.RemoteOutput
		if out.Truncated {
			return out.Data, errGitOutputLimit
		}
		if out.Exit != 0 {
			return out.Data, remoteGitExit(out.Exit)
		}
		return out.Data, nil
	}
	repo := gitRepository{dir: directory, remoteRun: func(ctx context.Context, stdin []byte, limit int, args []string) ([]byte, error) {
		return runner(ctx, stdin, 0, limit, args)
	}, remoteRange: func(ctx context.Context, offset int64, limit int, args []string) ([]byte, error) {
		return runner(ctx, nil, offset, limit, args)
	}, legacyRemote: term.host.client.Welcome.Capabilities&ipc.GitPolishV1 == 0,
		canonicalRemotePatch: term.host.client.Welcome.Capabilities&ipc.SSHGitWriteV1 != 0}
	data, err := repo.run(ctx, nil, 64<<10, "rev-parse", "--show-toplevel")
	if gitExitCode(err) == 128 {
		return repo, nil
	}
	if err != nil {
		return repo, err
	}
	root := string(bytes.TrimSuffix(data, []byte{'\n'}))
	if !strings.HasPrefix(root, "/") {
		return repo, errors.New("invalid remote Git root")
	}
	repo.dir, repo.exists = root, true
	return repo, nil
}

func (d *Daemon) sshForwardControl(request ipc.Control) ipc.Result {
	terminal, hostID, _ := d.findRemoteHost(request)
	if terminal == nil {
		return fail(i18n.NewError("backend.sshTerminalRequired"))
	}
	if request.Op == "sshForwardStart" && request.ForwardRule.ID == "" {
		request.ForwardRule.ID = rand.Text()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var result ipc.Result
	peer, err := dialRemoteTool(ctx, terminal)
	if err != nil {
		return fail(err)
	}
	defer peer.Close()
	if err := peer.Call(ctx, request, &result); err != nil {
		return fail(err)
	}
	if request.ForwardRule.Saved {
		d.mu.Lock()
		defer d.mu.Unlock()
		next := d.state.Clone()
		for i := range next.SSHHosts {
			host := &next.SSHHosts[i]
			if host.ID == hostID {
				host.ForwardRules = slices.DeleteFunc(host.ForwardRules, func(rule model.SSHForward) bool { return rule.ID == request.ForwardRule.ID })
				if request.Op == "sshForwardStart" || request.Op == "sshForwardPause" {
					for _, rule := range result.ForwardRules {
						if rule.ID == request.ForwardRule.ID {
							rule.Error = ""
							host.ForwardRules = append(host.ForwardRules, rule)
							break
						}
					}
				}
				if err := d.save(next); err != nil {
					return fail(err)
				}
				result.State = new(d.state.Clone())
			}
		}
	}
	return result
}

func dialRemoteTool(ctx context.Context, term *terminal) (*client.Client, error) {
	if term.host.client.Welcome.Capabilities&ipc.RemoteToolsV1 == 0 {
		return nil, i18n.NewError("backend.remoteToolsNeedNewSSHTab")
	}
	credential, err := remoteToolCredential(term)
	if err != nil {
		return nil, err
	}
	peer, err := client.Dial(ctx, term.host.endpoint)
	if err != nil {
		return nil, err
	}
	if err := peer.Call(ctx, ipc.Control{Op: "hostAuth", PaneID: term.paneID, SessionID: term.sessionID, HostToken: credential.Token}, nil); err != nil {
		peer.Close()
		return nil, err
	}
	return peer, nil
}

func remoteToolCredential(term *terminal) (hostCredential, error) {
	var credential hostCredential
	if err := readHostJSON(hostCredentialPath(term.host.endpoint), &credential); err != nil {
		return credential, err
	}
	if credential.Pane != term.paneID || credential.Session != term.sessionID || credential.Instance != term.instance || credential.Token == "" {
		return credential, ipc.ErrProtocol
	}
	return credential, nil
}
