package daemon

import (
	"context"
	"path"
	"strings"
	"time"

	"github.com/tangoui/ohssh/internal/ipc"
)

func (h *ptyHost) remoteTool(request ipc.Control) ipc.Result {
	if h.ssh == nil {
		return fail(ipc.ErrProtocol)
	}
	switch request.Op {
	case "sshTool":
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
		for _, job := range h.ssh.Transfers() {
			if job.ID != request.Name || (job.State != "failed" && job.State != "cancelled") {
				continue
			}
			directory := strings.TrimSuffix(request.RemoteTool.Directory, "/")
			relative, ok := strings.CutPrefix(job.Path, directory+"/")
			if !ok || strings.Contains(relative, "../") || path.IsAbs(relative) {
				return fail(ipc.ErrProtocol)
			}
			tool := ipc.RemoteTool{Directory: request.RemoteTool.Directory, Direction: job.Direction, LocalPath: job.LocalPath, Path: []byte(relative)}
			if err := h.ssh.StartTransfer(tool); err != nil {
				return fail(err)
			}
			break
		}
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
	return ipc.Result{Transfers: h.ssh.Transfers(), Inspect: &ipc.InspectionResult{}}
}
