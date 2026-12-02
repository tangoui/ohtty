package window

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

type remoteFileAction struct {
	open                   bool
	kind, name, value, job string
	err, initialValue      string
	dismiss                draftDismiss
}

func (w *Window) fileProtocol() string {
	if tab := w.currentTab(w.state.Session(w.view.session)); tab != nil {
		if host := w.state.SSHHost(tab.HostID); host != nil {
			return host.TransferConfig().Protocol
		}
	}
	return model.SFTP
}

func (w *Window) filePermissionText(entry ipc.DirectoryEntry) string {
	if w.fileProtocol() != model.SFTP {
		return "—"
	}
	return fmt.Sprintf("%04o", entry.Permissions)
}

func (w *Window) beginRemoteFileAction(kind string, entry ipc.DirectoryEntry) {
	name := string(entry.Name)
	action := remoteFileAction{open: true, kind: kind, name: name, value: name}
	if kind == "chmod" {
		action.value = fmt.Sprintf("%04o", entry.Permissions)
	}
	action.initialValue = action.value
	w.inspection.remoteFiles.action = action
	if kind == "chmod" && w.fileProtocol() != model.SFTP {
		draft := &w.inspection.remoteFiles.action
		draft.value, draft.initialValue = "", ""
		draft.err = "正在读取权限…"
		w.requestInspection("sftp:permissions", ipc.Control{Op: "remoteFileChange", Name: "permissions", RemoteTool: ipc.RemoteTool{Path: entry.Name}}, func(reply inspectionReply) {
			if !draft.open || draft.kind != "chmod" || draft.name != name {
				return
			}
			if reply.err != nil {
				draft.err = reply.err.Error()
				return
			}
			draft.err = ""
			if reply.data.SFTP != nil && reply.data.SFTP.FileMode != nil && draft.value == "" {
				draft.value = fmt.Sprintf("%04o", *reply.data.SFTP.FileMode)
				draft.initialValue = draft.value
			}
		})
	}
}

func (w *Window) remoteFileActionModal(c *ui.Context) {
	a := &w.inspection.remoteFiles.action
	if !a.open {
		return
	}
	title := map[string]string{"mkdir": "新建文件夹", "rename": "重命名", "chmod": "文件权限", "delete": "删除远程文件？", "overwrite": "覆盖同名项？"}[a.kind]
	dialog := adaptiveModal(c, &a.open, title, confirmWidth).OkText("确认").CancelText("取消")
	if a.kind == "delete" || a.kind == "overwrite" {
		dialog.Danger()
	}
	scrollModalBody(c, dialog, true, func() {
		switch a.kind {
		case "delete":
			ui.Text(c, fmt.Sprintf("删除「%s」？文件夹及其内容将一并删除。", inspectLabel(a.name)))
		case "overwrite":
			ui.Text(c, fmt.Sprintf("覆盖「%s」？已有内容将被替换。", inspectLabel(a.name)))
		default:
			ui.Input(c, &a.value).A11yLabel(title).Placeholder(title).Layout(layout.Fill()).Changed()
		}
		if a.err != "" {
			ui.Text(c, a.err).Color(c.Theme.Error.Text)
		}
	})
	a.dismiss.finish(c, &a.open, dialog.Cancelled(), a.value != a.initialValue)
	if !dialog.Ok() || dialog.Cancelled() {
		return
	}
	if a.kind == "overwrite" {
		w.sftpTransfer("remoteTransferRetry", a.job, ipc.RemoteTool{Conflict: "overwrite"})
		a.open = false
		return
	}
	req := ipc.RemoteTool{Path: []byte(a.name)}
	switch a.kind {
	case "mkdir", "rename":
		name := strings.TrimSpace(a.value)
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00\r\n") {
			a.open, a.err = true, "请输入有效的名称"
			return
		}
		if a.kind == "mkdir" {
			req.Path = []byte(name)
		} else {
			req.NewName = name
		}
	case "chmod":
		mode, err := strconv.ParseUint(strings.TrimSpace(a.value), 8, 9)
		if err != nil {
			a.open, a.err = true, "请输入八进制权限，例如 0644"
			return
		}
		req.Permissions = uint32(mode)
	}
	a.open = false
	w.requestInspection("sftp:change", ipc.Control{Op: "remoteFileChange", Name: a.kind, RemoteTool: req}, func(reply inspectionReply) {
		files := &w.inspection.remoteFiles
		if reply.err != nil {
			files.err = reply.err.Error()
			return
		}
		files.viewer.closePreview()
		clear(files.selected)
		w.loadSFTP()
	})
}
