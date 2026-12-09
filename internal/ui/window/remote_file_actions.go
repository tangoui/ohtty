package window

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

type remoteFileAction struct {
	open                   bool
	kind, name, value, job string
	err, messageKey        string
	initialValue           string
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
		draft.messageKey = "remote.readingPermissions"
		w.requestInspection("sftp:permissions", ipc.Control{Op: "remoteFileChange", Name: "permissions", RemoteTool: ipc.RemoteTool{Path: entry.Name}}, func(reply inspectionReply) {
			if !draft.open || draft.kind != "chmod" || draft.name != name {
				return
			}
			draft.messageKey = ""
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
	titleKey := map[string]string{"mkdir": "remote.newFolder", "rename": "sidebar.rename", "chmod": "remote.filePermissions", "delete": "remote.confirmRemoteDelete", "overwrite": "remote.confirmOverwrite"}[a.kind]
	title := i18n.Text(titleKey)
	dialog := adaptiveModal(c, &a.open, title, confirmWidth).OkText(i18n.Text("remote.confirm")).CancelText(i18n.Text("sidebar.cancel"))
	if a.kind == "delete" || a.kind == "overwrite" {
		dialog.Danger()
	}
	scrollModalBody(c, dialog, true, func() {
		switch a.kind {
		case "delete":
			ui.Text(c, i18n.Text("remote.remoteDeleteDescription", "name", inspectLabel(a.name)))
		case "overwrite":
			ui.Text(c, i18n.Text("remote.overwriteDescription", "name", inspectLabel(a.name)))
		default:
			ui.Input(c, &a.value).A11yLabel(title).Placeholder(title).Layout(layout.Fill()).Changed()
		}
		message := a.err
		if a.messageKey != "" {
			message = i18n.Text(a.messageKey)
		}
		if message != "" {
			ui.Text(c, message).Color(c.Theme.Error.Text)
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
			a.open, a.messageKey = true, "remote.invalidName"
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
			a.open, a.messageKey = true, "remote.invalidPermissions"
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
