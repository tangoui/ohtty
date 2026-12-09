package daemon

import (
	"context"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

func (h *ptyHost) remoteTool(request ipc.Control) ipc.Result {
	if h.ssh == nil {
		return fail(ipc.ErrProtocol)
	}
	if request.SSHHost.FileTransfer != nil {
		return h.ftpTool(request)
	}
	switch request.Op {
	case "sshTool":
		if request.Name == "gitWriteProbe" {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			caps, err := h.ssh.GitWriteCapabilities(ctx)
			if err != nil {
				return fail(err)
			}
			return ipc.Result{GitWriteCapabilities: caps}
		}
		if request.Name == "agentInventory" {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if request.AgentInventory != nil {
				items, scan, err := h.ssh.CachedAgentInventory(ctx, *request.AgentInventory)
				if err != nil {
					return fail(err)
				}
				return ipc.Result{Agents: items, InventoryScan: &scan}
			}
			output, err := h.ssh.AgentInventory(ctx, request.AgentName, request.AgentProbe)
			if err != nil {
				return fail(err)
			}
			return ipc.Result{RemoteOutput: &output}
		}
		if request.Name == "git" {
			ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
			defer cancel()
			out, err := h.ssh.GitCommand(ctx, request.RemoteTool)
			if err != nil {
				return fail(err)
			}
			return ipc.Result{RemoteOutput: &out}
		}
		result, err := h.ssh.RemoteFile(request.Name, request.RemoteTool)
		if err != nil {
			return fail(err)
		}
		return ipc.Result{Inspect: result}
	case "remoteTransferStart":
		if err := h.ssh.StartTransfer(request.RemoteTool); err != nil {
			return fail(err)
		}
	case "remoteTransferCancel":
		h.ssh.CancelTransfer(request.Name)
	case "remoteTransferRetry":
		if err := h.ssh.RetryTransfer(request.Name, request.RemoteTool.Conflict); err != nil {
			return fail(err)
		}
	case "remoteTransferClear":
		h.ssh.ClearCompletedTransfers()
	case "remoteTransferList":
	case "sshForwardStart":
		if err := h.ssh.StartForward(request.ForwardRule); err != nil {
			return fail(err)
		}
		return ipc.Result{ForwardRules: h.ssh.Forwards()}
	case "sshForwardPause":
		if err := h.ssh.PauseForward(request.ForwardRule.ID); err != nil {
			return fail(err)
		}
		return ipc.Result{ForwardRules: h.ssh.Forwards()}
	case "sshForwardStop":
		h.ssh.StopForward(request.ForwardRule.ID)
		return ipc.Result{ForwardRules: h.ssh.Forwards()}
	case "sshForwardList":
		return ipc.Result{ForwardRules: h.ssh.Forwards()}
	default:
		return fail(ipc.ErrProtocol)
	}
	language := request.Settings.Language
	if language == i18n.System {
		language = i18n.Chinese
	}
	return ipc.Result{Transfers: h.ssh.TransfersFor(language), Inspect: &ipc.InspectionResult{SFTP: &ipc.SFTPStatus{Ready: h.ssh.Status().Stage == "ready", Polished: true}}}
}
