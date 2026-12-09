package window

import (
	"cmp"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/sys/clipboard"
	"github.com/tangoui/tango/sys/dialog"
	"github.com/tangoui/tango/sys/shell"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

type remoteFileView struct {
	directory *ipc.Directory
	viewer    fileInspection
	path      string
	transfer  []ipc.FileTransfer
	status    ipc.SFTPStatus
	nextPoll  time.Time
	err       string
	// needsTerminal is set when the daemon reports that the host has no
	// connected SSH terminal to tunnel SFTP through.
	needsTerminal bool
	sort          string
	descending    bool
	selected      map[string]bool
	anchor        string
	queueOpen     bool
	action        remoteFileAction
}

func sortedSFTPEntries(directory *ipc.Directory, showHidden bool, column string, descending bool) []ipc.DirectoryEntry {
	if directory == nil {
		return nil
	}
	var sorted []ipc.DirectoryEntry
	for _, item := range directory.Entries {
		if showHidden || !strings.HasPrefix(string(item.Name), ".") {
			sorted = append(sorted, item)
		}
	}
	slices.SortFunc(sorted, func(a, b ipc.DirectoryEntry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		order := 0
		switch column {
		case "size":
			order = cmp.Compare(a.Size, b.Size)
		case "modified":
			order = cmp.Compare(a.Modified, b.Modified)
		case "permissions":
			order = cmp.Compare(a.Permissions, b.Permissions)
		}
		if order == 0 {
			order = strings.Compare(strings.ToLower(string(a.Name)), strings.ToLower(string(b.Name)))
		}
		if order == 0 {
			order = strings.Compare(string(a.Name), string(b.Name))
		}
		if descending {
			return -order
		}
		return order
	})
	return sorted
}

func sftpDownloadSelection(rows []ipc.DirectoryEntry, selected map[string]bool) []string {
	var names []string
	for _, row := range rows {
		if selected[string(row.Name)] {
			names = append(names, string(row.Name))
		}
	}
	return names
}

func (w *Window) loadSFTP() {
	w.requestInspection("sftp:list", ipc.Control{Op: "remoteFileList"}, func(reply inspectionReply) {
		files := &w.inspection.remoteFiles
		if reply.err != nil {
			files.err = reply.err.Error()
			files.needsTerminal = sshTerminalRequired(reply.err)
			files.status.Ready = false
			return
		}
		files.err = ""
		files.needsTerminal = false
		files.directory = reply.data.Directory
		files.status.Ready = true
		if reply.data.SFTP != nil {
			files.status = *reply.data.SFTP
		}
	})
}

func (w *Window) sftpPreview(name string) {
	files := &w.inspection.remoteFiles
	files.viewer.closePreview()
	files.path = name
	w.requestInspection("sftp:read", ipc.Control{Op: "remoteFileRead", Inspect: ipc.InspectionRequest{Path: []byte(name)}}, func(reply inspectionReply) {
		if reply.err != nil {
			files.viewer.doc().error = reply.err.Error()
			return
		}
		files.viewer.doc().preview, files.viewer.doc().image = reply.data.File, reply.image
		switch strings.ToLower(path.Ext(name)) {
		case ".md", ".markdown":
			files.viewer.doc().markdown = true
		}
	})
}

func (w *Window) sftpNavigate(op, name string, parents int) {
	if !w.inspection.remoteFiles.status.Polished && op == "remoteFileNavigate" && parents == 0 {
		w.openRemoteTab(model.SFTPTab, []byte(name))
		return
	}
	w.requestInspection("sftp:navigate", ipc.Control{Op: op, Inspect: ipc.InspectionRequest{Path: []byte(name)}, RemoteTool: ipc.RemoteTool{Parents: parents}}, func(reply inspectionReply) {
		if reply.err != nil {
			w.inspection.remoteFiles.err = reply.err.Error()
			return
		}
		if reply.state != nil {
			w.update(*reply.state)
		}
		if reply.paneID != "" {
			w.showPane(reply.paneID)
		}
	})
}

func activeSFTPTransfers(transfers []ipc.FileTransfer) int {
	count := 0
	for _, job := range transfers {
		if job.State == "queued" || job.State == "running" {
			count++
		}
	}
	return count
}

func sftpBadgeKey(sessionID, hostID string) string { return sessionID + "\x00" + hostID }

func (w *Window) refreshSFTPBadges(c *ui.Context, session *model.Session) {
	if !w.remoteToolsAvailable() || session == nil {
		return
	}
	seen := make(map[string]bool)
	if active := session.Tab(w.view.tab); active != nil && active.Kind == model.SFTPTab {
		seen[active.HostID] = true
	}
	now := c.Now()
	for _, tab := range session.Tabs {
		badge := sftpBadgeKey(session.ID, tab.HostID)
		if tab.Kind != model.SFTPTab || w.sftpTransfers[badge] == 0 || seen[tab.HostID] {
			continue
		}
		seen[tab.HostID] = true
		key := "sftp:badge:" + tab.HostID
		if !now.Before(w.sftpBadgePoll) && w.inspection.requests[key] == nil {
			w.requestInspection(key, ipc.Control{Op: "remoteTransferList", TabID: tab.ID}, func(reply inspectionReply) {
				if reply.err == nil {
					w.sftpTransfers[badge] = activeSFTPTransfers(reply.transfers)
				}
			})
		}
	}
	if !now.Before(w.sftpBadgePoll) {
		w.sftpBadgePoll = now.Add(time.Second)
	}
	if len(seen) > 0 {
		c.WakeAt(w.sftpBadgePoll)
	}
}

func (w *Window) sftpTransfer(op, id string, request ipc.RemoteTool) {
	key := "sftp:transfer"
	if op != "remoteTransferList" {
		key += ":" + op + ":" + id + ":" + request.LocalPath
	}
	w.requestInspection(key, ipc.Control{Op: op, Name: id, RemoteTool: request}, func(reply inspectionReply) {
		files := &w.inspection.remoteFiles
		if reply.err != nil {
			files.err = reply.err.Error()
			if op == "remoteTransferList" {
				files.needsTerminal = sshTerminalRequired(reply.err)
				files.status.Ready = false
			}
			return
		}
		if op != "remoteTransferList" {
			files.nextPoll = time.Time{}
			return
		}
		if reply.data.SFTP != nil {
			files.status.Polished = reply.data.SFTP.Polished
			if w.fileProtocol() == model.SFTP {
				files.status.Ready = reply.data.SFTP.Ready
			}
		}
		if files.needsTerminal && (files.status.Ready || w.fileProtocol() != model.SFTP) {
			// The host's SSH terminal came up: leave the connect prompt and load the directory.
			files.needsTerminal = false
			files.err = ""
			w.loadSFTP()
		}
		if w.sftpTransfers == nil {
			w.sftpTransfers = make(map[string]int)
		}
		if tab := w.currentTab(w.state.Session(w.view.session)); tab != nil {
			w.sftpTransfers[sftpBadgeKey(w.view.session, tab.HostID)] = activeSFTPTransfers(reply.transfers)
		}
		for _, job := range reply.transfers {
			isNew := !slices.ContainsFunc(files.transfer, func(old ipc.FileTransfer) bool { return old.ID == job.ID && old.State == job.State })
			if job.State == "conflict" && isNew {
				files.queueOpen = true
			}
			if job.State == "complete" && job.Direction == "upload" && isNew && path.Dir(job.Path) == w.inspection.directory {
				if w.inspection.requests["sftp:list"] == nil {
					w.loadSFTP()
				}
			}
		}
		files.transfer = reply.transfers
	})
}

func (w *Window) uploadSFTPPaths(paths []string) {
	files := &w.inspection.remoteFiles
	files.queueOpen = true
	for _, local := range paths {
		if !filepath.IsAbs(local) {
			continue
		}
		policy := ""
		if files.status.Polished {
			policy = "ask"
		}
		w.sftpTransfer("remoteTransferStart", "", ipc.RemoteTool{Direction: "upload", LocalPath: local, Path: []byte(filepath.Base(local)), Conflict: policy})
	}
}

func (w *Window) selectSFTPUpload(folders bool) {
	if w.manager == nil {
		return
	}
	tab := w.view.tab
	directory := w.inspection.directory
	w.manager.app.Post(func() {
		title := i18n.Text("remote.chooseUploadFiles")
		if folders {
			title = i18n.Text("remote.chooseUploadFolders")
		}
		local, err := dialog.Open(w.manager.app, dialog.FileOptions{Parent: w.surface, Title: title, Multiple: true, PickFolders: folders})
		if err == nil && w.view.tab == tab && w.inspection.directory == directory {
			w.uploadSFTPPaths(local)
		}
	})
}

func (w *Window) downloadSFTP(names []string, choose bool) {
	if len(names) == 0 || w.manager == nil {
		return
	}
	tab := w.view.tab
	directory := w.inspection.directory
	w.manager.app.Post(func() {
		start := func(name, local string) {
			if w.view.tab != tab || w.inspection.directory != directory || local == "" {
				return
			}
			w.inspection.remoteFiles.queueOpen = true
			w.sftpTransfer("remoteTransferStart", "", ipc.RemoteTool{Direction: "download", LocalPath: local, Path: []byte(name)})
		}
		isFolder := w.inspection.remoteFiles.directory != nil && slices.ContainsFunc(w.inspection.remoteFiles.directory.Entries, func(entry ipc.DirectoryEntry) bool {
			return len(names) == 1 && entry.Dir && string(entry.Name) == names[0]
		})
		if choose && len(names) == 1 && !isFolder {
			local, err := dialog.Save(w.manager.app, dialog.FileOptions{Parent: w.surface, Title: i18n.Text("remote.saveRemoteFile"), Filename: filepath.Base(names[0])})
			if err == nil {
				start(names[0], local)
			}
			return
		}
		home, err := os.UserHomeDir()
		if err != nil {
			w.fileActionError(err)
			return
		}
		target := filepath.Join(home, "Downloads")
		if choose {
			roots, err := dialog.Open(w.manager.app, dialog.FileOptions{Parent: w.surface, Title: i18n.Text("remote.chooseDownloadFolder"), PickFolders: true, CanCreateDirs: true})
			if err != nil || len(roots) == 0 {
				return
			}
			target = roots[0]
		} else if err := os.MkdirAll(target, 0700); err != nil {
			w.fileActionError(err)
			return
		}
		for _, name := range names {
			start(name, filepath.Join(target, filepath.Base(name)))
		}
	})
}

func (w *Window) remoteFilesPage(c *ui.Context) {
	files := &w.inspection.remoteFiles
	now := c.Now()
	if !now.Before(files.nextPoll) && w.inspection.requests["sftp:transfer"] == nil {
		files.nextPoll = now.Add(650 * time.Millisecond)
		w.sftpTransfer("remoteTransferList", "", ipc.RemoteTool{})
	}
	if w.inspection.requests["sftp:transfer"] == nil {
		c.WakeAt(files.nextPoll)
	}
	rows := sortedSFTPEntries(files.directory, w.inspectionPreference().ShowHidden, files.sort, files.descending)
	selected := sftpDownloadSelection(rows, files.selected)
	w.sftpToolbar(c, selected)
	if w.fileProtocol() == model.FTP {
		ftpPlaintextWarning(c)
	}
	if files.needsTerminal && !files.status.Ready {
		w.sftpConnectPrompt(c)
		w.remoteFileActionModal(c)
		return
	}
	if files.err != "" {
		sftpErrorNotice(c, files.err)
	}
	browser := func() {
		w.inspectionSplit(c, func() { w.sftpTable(c, rows) }, func() {
			ui.Column(c, func() {
				if files.viewer.doc().error != "" {
					inspectionEmpty(c, files.viewer.doc().error)
				} else if files.viewer.doc().preview != nil {
					filePreviewContent(c, &files.viewer, files.path)
				} else if w.inspection.requests["sftp:read"] != nil {
					inspectionPlaceholder(c, lucide.LoaderCircle, i18n.Text("remote.readingFile"))
				} else {
					inspectionPlaceholder(c, lucide.Eye, i18n.Text("remote.selectFileToPreview"))
				}
			}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.Pad(10), layout.Gap(6)).Bg(c.Theme.BgContainer)
		})
	}
	if files.queueOpen {
		split := paneSplit{name: i18n.Text("remote.queueHeight"), vertical: true, visible: true, fromEnd: true,
			firstMin: 120, secondMin: 80, initial: 212, preferred: w.pageSplit("transferQueue"),
			commit: func(value float32) { w.setPageSplit("transferQueue", value) }}
		split.body(c, browser, func() { w.sftpQueue(c) })
	} else {
		browser()
		w.sftpQueue(c)
	}
	w.remoteFileActionModal(c)
}

func (w *Window) sftpToolbar(c *ui.Context, selected []string) {
	files := &w.inspection.remoteFiles
	directory := w.inspection.directory
	pref := w.inspectionPreference()
	ui.Row(c, func() {
		toolButton(c, lucide.ArrowUp, i18n.Text("remote.parentDirectory"), directory == "/" || !files.status.Polished, func() { w.sftpNavigate("remoteFileNavigate", "", 1) })
		ui.Row(c, func() {
			parts := strings.FieldsFunc(directory, func(r rune) bool { return r == '/' })
			if ui.Button(c, "/").Small().Text().Disabled(len(parts) == 0 || !files.status.Polished).Clicked() {
				w.sftpNavigate("remoteFileNavigate", "", len(parts))
			}
			for i, part := range parts {
				ui.Icon(c, lucide.ChevronRight).Size(12).Color(c.Theme.TextSecondary)
				if ui.Button(c, inspectLabel(part)).Small().Text().Disabled(i == len(parts)-1 || !files.status.Polished).Clicked() {
					w.sftpNavigate("remoteFileNavigate", "", len(parts)-1-i)
				}
			}
		}, layout.Grow(1), layout.MinW(0), layout.Middle()).Clip()
		toolButton(c, lucide.Copy, i18n.Text("remote.copyFullPath"), w.manager == nil, func() { w.fileActionError(clipboard.WriteText(w.manager.app, directory)) })
		toolButton(c, lucide.RefreshCw, i18n.Text("remote.refreshRemoteDirectory"), false, w.loadSFTP)
		toolButton(c, lucide.FolderPlus, i18n.Text("remote.newFolder"), !files.status.Ready, func() { w.beginRemoteFileAction("mkdir", ipc.DirectoryEntry{}) })
		if fileToolbarSwitch(c, i18n.Text("remote.hiddenFiles"), &pref.ShowHidden) {
			w.saveInspectionPreference(pref)
		}
		if len(selected) > 1 && ui.Button(c, i18n.Count("remote.downloadItems", len(selected))).Icon(lucide.Download).Small().Text().Clicked() {
			w.downloadSFTP(selected, true)
		}
		upload := dismissibleDropdown(c, ui.Dropdown(c, []ui.MenuItem{
			{Key: "files", Label: i18n.Text("remote.uploadFiles"), Icon: lucide.File},
			{Key: "folders", Label: i18n.Text("remote.uploadFolders"), Icon: lucide.Folder},
		}).Trigger(ui.TriggerClick), func() {
			ui.Button(c, i18n.Text("remote.upload")).Icon(lucide.Upload).IconRight(lucide.ChevronDown).Small()
		}).Clicked()
		if upload != "" {
			w.selectSFTPUpload(upload == "folders")
		}
		hostName := "SSH"
		if tab := w.currentTab(w.state.Session(w.view.session)); tab != nil {
			if host := w.state.SSHHost(tab.HostID); host != nil {
				hostName = host.Name
			}
		}
		color := c.Theme.TextTertiary
		label := i18n.Text("remote.disconnected")
		if files.status.Ready {
			color = c.Theme.Success.Text
			label = i18n.Text("remote.latency", "ms", files.status.LatencyMillis)
		}
		status := hostName + " · " + fileProtocolName(w.fileProtocol()) + " · " + label
		ui.Tooltip(c, status, func() {
			ui.Row(c, func() {
				ui.Div(c, layout.Size(6, 6)).Radius(3).Bg(color)
				ui.Text(c, status).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.MinW(0))
			}, layout.Gap(6), layout.Middle(), layout.MinW(0)).Semantics(a11y.RoleText, status)
		})
	}, layout.H(40), layout.Shrink(0), layout.Gap(5), layout.Middle(), layout.PadVH(4, 8)).Bg(c.Theme.BgContainer)
}

func (w *Window) sftpTable(c *ui.Context, rows []ipc.DirectoryEntry) {
	files := &w.inspection.remoteFiles
	const rowH = 31
	ui.Row(c, func() {
		for _, column := range []struct {
			key, label string
			width      float32
		}{{"name", i18n.Text("remote.name"), 0}, {"size", i18n.Text("remote.size"), 53}, {"modified", i18n.Text("remote.modified"), 92}, {"permissions", i18n.Text("remote.permissions"), 45}} {
			label := column.label
			if files.sort == column.key {
				if files.descending {
					label += " ↓"
				} else {
					label += " ↑"
				}
			}
			button := ui.Button(c, label).Small().Text()
			if column.width == 0 {
				button.Layout(layout.Grow(1), layout.MinW(0))
			} else {
				button.Layout(layout.W(column.width), layout.Shrink(0))
			}
			if button.Clicked() {
				if files.sort == column.key {
					files.descending = !files.descending
				} else {
					files.sort, files.descending = column.key, false
				}
			}
		}
		ui.Div(c, layout.W(24), layout.Shrink(0))
	}, layout.Middle(), layout.H(31), layout.Shrink(0), layout.PadVH(0, 8)).Bg(c.Theme.BgLayout)
	drop := ui.DropZone(c, func(over bool) {
		if over {
			ui.Text(c, i18n.Text("remote.dropToUpload")).Secondary().Layout(layout.PadVH(4, 8))
		}
		if files.directory == nil {
			inspectionPlaceholder(c, lucide.LoaderCircle, i18n.Text("remote.readingRemoteDirectory"))
			return
		}
		if files.directory.Limited {
			inspectionEmpty(c, i18n.Text("remote.remoteDirectoryLimit"))
		}
		if len(rows) == 0 {
			inspectionPlaceholder(c, lucide.FolderOpen, i18n.Text("remote.remoteDirectoryEmpty"))
			return
		}
		ui.VirtualList(c, len(rows), rowH, func(i int) { w.sftpRow(c, rows, i) }, layout.Fill(), layout.MinH(0)).A11yLabel(i18n.Text("sidebar.remoteFiles"))
	}).Layout(layout.Fill(), layout.MinH(0)).A11yLabel(i18n.Text("remote.dropFiles"))
	if dropped := drop.Dropped(); len(dropped) != 0 {
		w.uploadSFTPPaths(dropped)
	}
}

func (w *Window) sftpRow(c *ui.Context, rows []ipc.DirectoryEntry, index int) {
	files := &w.inspection.remoteFiles
	entry := rows[index]
	name := string(entry.Name)
	ui.Key(c, name, func() {
		row := ui.Div(c, layout.Dir(layout.Row), layout.H(30), layout.Middle(), layout.PadVH(0, 8), layout.MinW(0)).
			Radius(c.Theme.RadiusSM).Semantics(a11y.RoleButton, inspectLabel(name))
		action := row.Focusable(input.CursorPointer)
		pointer, present := c.Pointer()
		hovered := action.Hovered || present && row.Rect().Contains(pointer)
		if files.selected[name] {
			row.Bg(c.Theme.ItemSelectedBg).A11yState(a11y.Selected)
		} else if hovered {
			row.Bg(c.Theme.ItemHoverBg)
		}
		if action.FocusVisible {
			row.Border(1, c.Theme.FocusRing)
		}
		row.Body(func() {
			glyph := lucide.File
			if entry.Dir {
				glyph = lucide.Folder
			}
			ui.Icon(c, glyph).Size(16).Color(c.Theme.TextSecondary)
			ui.Text(c, inspectLabel(name)).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0), layout.PadVH(0, 5))
			size := "—"
			if !entry.Dir {
				size = sftpSize(entry.Size)
			}
			modified := "—"
			if entry.Modified != 0 {
				modified = time.Unix(entry.Modified, 0).Local().Format("01-02 15:04")
			}
			for _, cell := range []struct {
				text  string
				width float32
			}{{size, 53}, {modified, 92}, {w.filePermissionText(entry), 45}} {
				ui.Text(c, cell.text).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.W(cell.width), layout.Shrink(0))
			}
			if hovered {
				if ui.IconButton(c, lucide.Download, i18n.Text("remote.downloadNamed", "name", inspectLabel(name))).Size(24, 14).Clicked() {
					w.downloadSFTP([]string{name}, false)
				}
			} else {
				ui.Div(c, layout.W(24), layout.Shrink(0))
			}
		})
		if point, ok := itemContextPoint(c, row, c.KeysFor(row.ID())); ok {
			w.showSFTPMenu(c, row, point, entry)
			return
		}
		if action.Clicked {
			if action.Clicks >= 2 && entry.Dir {
				w.sftpNavigate("remoteFileNavigate", name, 0)
				return
			}
			mods := c.PointerMods()
			if files.selected == nil {
				files.selected = make(map[string]bool)
			}
			if mods.Has(input.ModShift) && files.anchor != "" {
				first := slices.IndexFunc(rows, func(item ipc.DirectoryEntry) bool { return string(item.Name) == files.anchor })
				clear(files.selected)
				if first < 0 {
					first = index
				}
				for _, item := range rows[min(first, index) : max(first, index)+1] {
					files.selected[string(item.Name)] = true
				}
			} else if mods.Shortcut() {
				files.selected[name] = !files.selected[name]
				files.anchor = name
			} else {
				clear(files.selected)
				files.selected[name] = true
				files.anchor = name
			}
			if !entry.Dir && files.selected[name] {
				w.sftpPreview(name)
			}
		}
		if entry.Dir {
			for _, key := range c.KeysFor(row.ID()) {
				if key.Down && key.Key == input.KeyEnter {
					w.sftpNavigate("remoteFileNavigate", name, 0)
					break
				}
			}
		}
	})
}

func sftpSize(size int64) string {
	switch {
	case size >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(size)/(1<<30))
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(size)/(1<<10))
	default:
		return fmt.Sprintf("%d B", size)
	}
}

func (w *Window) showSFTPMenu(c *ui.Context, row *ui.Box, point geom.Point, entry ipc.DirectoryEntry) {
	files := &w.inspection.remoteFiles
	name := string(entry.Name)
	if !files.selected[name] {
		files.selected = map[string]bool{name: true}
		files.anchor = name
	}
	c.SetFocus(row.ID())
	items := []ui.MenuItem{
		{Key: "download", Label: i18n.Text("remote.download"), Icon: lucide.Download},
		{Key: "save", Label: i18n.Text("remote.downloadTo"), Icon: lucide.FolderOpen},
		{Divider: true},
		{Key: "copy", Label: i18n.Text("remote.copyPath"), Icon: lucide.Copy},
		{Key: "terminal", Label: i18n.Text("remote.openInTerminal"), Icon: lucide.Terminal, Disabled: w.fileProtocol() != model.SFTP},
		{Key: "rename", Label: i18n.Text("remote.renameMenu"), Icon: lucide.Pencil},
		{Key: "chmod", Label: i18n.Text("remote.permissionsMenu"), Icon: lucide.LockKeyhole, Disabled: !files.status.Permissions},
		{Key: "delete", Label: i18n.Text("remote.deleteMenu"), Icon: lucide.Trash2, Danger: true},
		{Key: "refresh", Label: i18n.Text("remote.refresh"), Icon: lucide.RefreshCw},
	}
	directory := w.inspection.directory
	contextMenuAtWith(c, row.ID(), point, items, func(action string) {
		if w.inspection.directory != directory {
			return
		}
		switch action {
		case "download", "save":
			list := sortedSFTPEntries(files.directory, w.inspectionPreference().ShowHidden, files.sort, files.descending)
			w.downloadSFTP(sftpDownloadSelection(list, files.selected), action == "save")
		case "copy":
			if w.manager != nil {
				w.fileActionError(clipboard.WriteText(w.manager.app, path.Join(directory, name)))
			}
		case "terminal":
			target := ""
			if entry.Dir {
				target = name
			}
			w.sftpNavigate("remoteFileTerminal", target, 0)
		case "rename", "chmod", "delete":
			w.beginRemoteFileAction(action, entry)
		case "refresh":
			w.loadSFTP()
		}
	}, ui.ContextMenuOptions{Width: 230, NoAutoSelect: true})
}

func (w *Window) sftpQueue(c *ui.Context) {
	files := &w.inspection.remoteFiles
	ui.Row(c, func() {
		glyph := lucide.ChevronRight
		if files.queueOpen {
			glyph = lucide.ChevronDown
		}
		if ui.Button(c, i18n.Text("remote.transferQueue")).Icon(glyph).Small().Text().Clicked() {
			files.queueOpen = !files.queueOpen
		}
		if count := activeSFTPTransfers(files.transfer); count > 0 {
			ui.Tag(c, i18n.Count("remote.activeTransferCount", count)).Color("secondary")
		}
		ui.Div(c, layout.Grow(1))
		if files.status.Polished && files.queueOpen && slices.ContainsFunc(files.transfer, func(job ipc.FileTransfer) bool { return job.State == "complete" || job.State == "skipped" }) {
			if ui.Button(c, i18n.Text("remote.clearCompleted")).Small().Text().Clicked() {
				w.sftpTransfer("remoteTransferClear", "", ipc.RemoteTool{})
			}
		}
	}, layout.H(34), layout.Shrink(0), layout.Middle(), layout.PadVH(0, 8), layout.Gap(6)).Bg(c.Theme.BgContainer)
	if !files.queueOpen {
		return
	}
	if len(files.transfer) == 0 {
		ui.Column(c, func() {
			ui.Icon(c, lucide.ArrowDownUp).Size(20).Color(c.Theme.TextQuaternary)
			ui.Text(c, i18n.Text("remote.noTransfers")).Size(c.Theme.FontSizeSM).Secondary()
		}, layout.Fill(), layout.MinH(0), layout.Center(), layout.Gap(6)).Bg(c.Theme.BgContainer)
		return
	}
	ui.Scroll(c, func() {
		for _, job := range files.transfer {
			ui.Key(c, job.ID, func() { w.sftpQueueJob(c, job) })
		}
	}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.PadVH(2, 10)).Bg(c.Theme.BgContainer)
}

func (w *Window) sftpQueueJob(c *ui.Context, job ipc.FileTransfer) {
	stateKey := map[string]string{
		"queued":    "remote.transferQueued",
		"running":   "remote.transferring",
		"conflict":  "remote.transferConflict",
		"cancelled": "remote.transferCancelled",
		"failed":    "remote.transferFailed",
		"complete":  "remote.transferComplete",
		"skipped":   "remote.transferSkipped",
	}[job.State]
	progress := float64(0)
	if job.Total > 0 {
		progress = 100 * min(1, float64(job.Bytes)/float64(job.Total))
	}
	if job.State == "complete" {
		progress = 100
	}
	ui.Row(c, func() {
		glyph := lucide.Download
		if job.Direction == "upload" {
			glyph = lucide.Upload
		}
		ui.Icon(c, glyph).Size(16).Color(c.Theme.TextSecondary)
		ui.Text(c, inspectLabel(path.Base(job.Path))).Weight(text.Medium).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		ui.Progress(c, progress).Layout(layout.W(90), layout.Shrink(0))
		ui.Text(c, sftpTransferRate(c.Now(), job)).Secondary().Size(12).NoWrap().Layout(layout.W(110))
		ui.Text(c, i18n.Text(stateKey)).Secondary().Size(12).NoWrap()
		switch job.State {
		case "running", "queued":
			if ui.Button(c, i18n.Text("sidebar.cancel")).Small().Text().Clicked() {
				w.sftpTransfer("remoteTransferCancel", job.ID, ipc.RemoteTool{})
			}
		case "failed", "cancelled":
			if ui.Button(c, i18n.Text("remote.retry")).Small().Text().Clicked() {
				w.sftpTransfer("remoteTransferRetry", job.ID, ipc.RemoteTool{Conflict: "ask"})
			}
		case "conflict":
			for _, choice := range []struct{ key, label string }{{"overwrite", i18n.Text("remote.overwrite")}, {"skip", i18n.Text("remote.skip")}, {"rename", i18n.Text("sidebar.rename")}} {
				label := choice.label
				if job.Directory && choice.key == "overwrite" {
					label = i18n.Text("remote.replaceFolder")
				}
				if ui.Button(c, label).Small().Text().Clicked() {
					if choice.key == "overwrite" {
						name := path.Base(job.Path)
						if job.Direction == "download" {
							name = filepath.Base(job.LocalPath)
						}
						w.inspection.remoteFiles.action = remoteFileAction{open: true, kind: "overwrite", name: name, job: job.ID}
					} else {
						w.sftpTransfer("remoteTransferRetry", job.ID, ipc.RemoteTool{Conflict: choice.key})
					}
				}
			}
		case "complete":
			if job.Direction == "download" && w.manager != nil {
				toolButton(c, lucide.FolderOpen, i18n.Text("sidebar.revealInFileManager"), false, func() { w.fileActionError(shell.RevealPath(w.manager.app, job.LocalPath)) })
				toolButton(c, lucide.ExternalLink, i18n.Text("remote.openDownloadedFile"), false, func() { w.fileActionError(shell.OpenPath(w.manager.app, job.LocalPath)) })
			}
		}
	}, layout.H(30), layout.Middle(), layout.Gap(8))
	if job.Error != "" {
		ui.Text(c, job.Error).Size(12).Color(c.Theme.Error.Text).Layout(layout.PadVH(0, 24))
	}
}

func sftpTransferRate(now time.Time, job ipc.FileTransfer) string {
	if job.State != "running" || job.StartedUnixMillis <= 0 || job.Bytes <= 0 {
		return ""
	}
	seconds := now.Sub(time.UnixMilli(job.StartedUnixMillis)).Seconds()
	if seconds <= 0 {
		return ""
	}
	rate := int64(float64(job.Bytes) / seconds)
	if rate <= 0 {
		return ""
	}
	return i18n.Text("remote.transferRate", "rate", sftpSize(rate), "seconds", max(0, (job.Total-job.Bytes)/rate))
}

// sshTerminalRequired recognises the daemon's "connect an SSH terminal first"
// error. Daemon errors cross IPC as text whose original form is Chinese.
func sshTerminalRequired(err error) bool {
	return err != nil && err.Error() == i18n.T(i18n.Chinese, "backend.sshTerminalRequired")
}

func (w *Window) sftpHost() (id, name string) {
	name = "SSH"
	if tab := w.currentTab(w.state.Session(w.view.session)); tab != nil {
		id = tab.HostID
		if host := w.state.SSHHost(tab.HostID); host != nil {
			name = host.Name
		}
	}
	return id, name
}

// sftpConnectPrompt replaces the file browser while the host has no SSH
// terminal: SFTP rides on that connection, so offer to open one.
func (w *Window) sftpConnectPrompt(c *ui.Context) {
	id, name := w.sftpHost()
	ui.Column(c, func() {
		ui.Column(c, func() {
			ui.Icon(c, lucide.Unplug).Size(26).Color(c.Theme.TextTertiary)
		}, layout.Size(56, 56), layout.Center()).Radius(28).Bg(c.Theme.FillQuaternary)
		ui.Div(c, layout.H(4))
		ui.Text(c, i18n.Text("remote.notConnectedTitle", "host", name)).Weight(text.Semibold)
		ui.Text(c, i18n.Text("remote.notConnectedHint")).Size(c.Theme.FontSizeSM).Secondary().Align(ui.AlignCenter).Layout(layout.MaxW(360))
		ui.Div(c, layout.H(6))
		if ui.Button(c, i18n.Text("remote.openSSHTerminal")).Icon(lucide.SquareTerminal).Primary().Disabled(id == "").Clicked() {
			w.openSSHHostTerminal(id)
		}
	}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.Center(), layout.Gap(6), layout.Pad(24)).Bg(c.Theme.BgContainer)
}

func sftpErrorNotice(c *ui.Context, message string) {
	ui.Row(c, func() {
		ui.Icon(c, lucide.CircleAlert).Size(14).Color(c.Theme.Error.Base)
		ui.Text(c, message).Size(c.Theme.FontSizeSM).Color(c.Theme.Error.Base).NoWrap().Ellipsis().Layout(layout.MinW(0))
	}, layout.H(30), layout.Shrink(0), layout.Middle(), layout.Gap(6), layout.PadVH(0, 12)).Bg(c.Theme.Error.Bg)
}
