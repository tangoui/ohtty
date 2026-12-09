package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/ssh/credentials"
	"github.com/tangoui/ohtty/internal/core/ssh/transport"
)

type ftpWorkspace struct {
	config   model.FileTransferConfig
	files    *transport.FileService
	password string
	terminal *terminal
}

func isRemoteFileRequest(req ipc.Control) bool {
	switch req.Op {
	case "openRemoteTab":
		return req.TabKind == model.SFTPTab
	case "remoteFileList", "remoteFileRead", "remoteFileChange", "remoteFileNavigate", "remoteFileTerminal",
		"remoteTransferStart", "remoteTransferList", "remoteTransferCancel", "remoteTransferRetry", "remoteTransferClear":
		return true
	}
	return false
}

func (d *Daemon) ftpWorkspace(hostID string, preferred *terminal) (*ftpWorkspace, error) {
	d.mu.Lock()
	workspace, host, err := d.cachedFTPWorkspace(hostID)
	if workspace != nil || err != nil {
		d.mu.Unlock()
		return workspace, err
	}
	config := host.TransferConfig()
	d.mu.Unlock()
	password, err := d.ftpPassword(hostID, config)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	workspace, host, err = d.cachedFTPWorkspace(hostID)
	if workspace != nil || err != nil {
		return workspace, err
	}
	if host.TransferConfig() != config {
		return nil, i18n.NewError("backend.ftpConfigChangedRetry")
	}
	workspace = &ftpWorkspace{config: config, password: password}
	var bastion *transport.Options
	if config.UseSSH {
		workspace.terminal = d.ftpTerminalLocked(hostID, preferred)
		if workspace.terminal == nil {
			var chain []model.SSHHost
			for current := host; current != nil; current = d.state.SSHHost(current.JumpID) {
				if !current.HasSSH() || len(chain) == 8 {
					return nil, i18n.NewError("backend.ftpBastionChainInvalid")
				}
				chain = append(chain, *current)
			}
			slices.Reverse(chain)
			bastion = &transport.Options{Chain: chain, KnownHosts: filepath.Join(d.profile.Root, "ssh-known-hosts"), Secret: credentials.System(d.profile.Root, d.profile.LegacyRoot).Read}
		}
	}
	if workspace.terminal == nil {
		workspace.files = transport.NewFTPFiles(config, password, bastion)
	}
	if d.ftpFiles == nil {
		d.ftpFiles = make(map[string]*ftpWorkspace)
	}
	d.ftpFiles[hostID] = workspace
	return workspace, nil
}

func (d *Daemon) ftpTerminalLocked(hostID string, preferred *terminal) *terminal {
	usable := func(term *terminal) bool {
		return term != nil && d.terminals[term.paneID] == term && term.host != nil &&
			term.host.client.Welcome.Capabilities&ipc.RemoteFileChangesV1 != 0
	}
	if usable(preferred) {
		return preferred
	}
	for _, session := range d.state.Sessions {
		for _, tab := range session.Tabs {
			if tab.Kind != model.SSHTab || tab.HostID != hostID {
				continue
			}
			for _, pane := range tab.Panes {
				if term := d.terminals[pane.ID]; pane.Status == model.Running && usable(term) {
					return term
				}
			}
		}
	}
	return nil
}

func (d *Daemon) cachedFTPWorkspace(hostID string) (*ftpWorkspace, *model.SSHHost, error) {
	select {
	case <-d.stopping:
		return nil, nil, os.ErrClosed
	default:
	}
	host := d.state.SSHHost(hostID)
	if host == nil {
		return nil, nil, i18n.NewError("backend.hostMissing")
	}
	config := host.TransferConfig()
	if !config.Enabled || (config.Protocol != model.FTP && config.Protocol != model.FTPS) {
		return nil, nil, i18n.NewError("backend.ftpConfigChanged")
	}
	if existing := d.ftpFiles[hostID]; existing != nil {
		term := existing.terminal
		if existing.config == config && (term == nil || d.terminals[term.paneID] == term) {
			return existing, host, nil
		}
		d.clearFTPWorkspace(hostID)
	}
	return nil, host, nil
}

// clearFTPWorkspace runs under the daemon lock.
func (d *Daemon) clearFTPWorkspace(hostID string) {
	if workspace := d.ftpFiles[hostID]; workspace != nil {
		if workspace.files != nil {
			workspace.files.Close()
		}
		delete(d.ftpFiles, hostID)
	}
}

func (d *Daemon) ftpPassword(hostID string, config model.FileTransferConfig) (string, error) {
	password, err := credentials.System(d.profile.Root).Read(config.CredentialID(hostID))
	if errors.Is(err, credentials.ErrMissing) || errors.Is(err, credentials.ErrUnavailable) {
		return "", nil
	}
	return password, err
}

func (h *ptyHost) ftpTool(req ipc.Control) ipc.Result {
	config := req.SSHHost.TransferConfig()
	if !config.Enabled || !config.UseSSH || (config.Protocol != model.FTP && config.Protocol != model.FTPS) ||
		len(h.config.SSH) == 0 || h.config.SSH[len(h.config.SSH)-1].ID != req.SSHHost.ID {
		return fail(ipc.ErrProtocol)
	}
	h.ftpMu.Lock()
	if h.ftp == nil || h.ftp.config != config || h.ftp.password != req.FTPSecret {
		if h.ftp != nil {
			h.ftp.files.Close()
		}
		h.ftp = &ftpWorkspace{config: config, password: req.FTPSecret, files: h.ssh.FTPFiles(config, req.FTPSecret)}
	}
	workspace := h.ftp
	h.ftpMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := workspace.invoke(ctx, req)
	if err != nil {
		return fail(err)
	}
	return result
}

func (w *ftpWorkspace) invoke(ctx context.Context, req ipc.Control) (ipc.Result, error) {
	switch req.Op {
	case "sshTool":
		result, err := w.files.RemoteFileContext(ctx, req.Name, req.RemoteTool)
		return ipc.Result{Inspect: result}, err
	case "remoteTransferStart":
		if err := w.files.StartTransfer(req.RemoteTool); err != nil {
			return ipc.Result{}, err
		}
	case "remoteTransferCancel":
		w.files.CancelTransfer(req.Name)
	case "remoteTransferRetry":
		if err := w.files.RetryTransfer(req.Name, req.RemoteTool.Conflict); err != nil {
			return ipc.Result{}, err
		}
	case "remoteTransferClear":
		w.files.ClearCompletedTransfers()
	case "remoteTransferList":
	default:
		return ipc.Result{}, ipc.ErrProtocol
	}
	language := req.Settings.Language
	if language == i18n.System {
		language = i18n.Chinese
	}
	return ipc.Result{Transfers: w.files.TransfersFor(language), Inspect: &ipc.InspectionResult{SFTP: &ipc.SFTPStatus{Ready: true, Polished: true}}}, nil
}
