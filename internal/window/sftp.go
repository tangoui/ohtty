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

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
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
	directory  *ipc.Directory
	viewer     fileInspection
	path       string
	transfer   []ipc.FileTransfer
	status     ipc.SFTPStatus
	nextPoll   time.Time
	err        string
	sort       string
	descending bool
	selected   map[string]bool
	anchor     string
	queueOpen  bool
	action     remoteFileAction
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
			files.status.Ready = false
			return
		}
		files.err = ""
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
			files.viewer.error = reply.err.Error()
			return
		}
		files.viewer.preview, files.viewer.image = reply.data.File, reply.image
		switch strings.ToLower(path.Ext(name)) {
		case ".md", ".markdown":
			files.viewer.markdown = true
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
		title := "选择上传文件"
		if folders {
			title = "选择上传文件夹"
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
			local, err := dialog.Save(w.manager.app, dialog.FileOptions{Parent: w.surface, Title: "保存远程文件", Filename: filepath.Base(names[0])})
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
			roots, err := dialog.Open(w.manager.app, dialog.FileOptions{Parent: w.surface, Title: "选择下载文件夹", PickFolders: true, CanCreateDirs: true})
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
	if files.err != "" {
		ui.Text(c, files.err).Secondary().Layout(layout.PadVH(3, 10))
	}
	browser := func() {
		w.inspectionSplit(c, func() { w.sftpTable(c, rows) }, func() {
			ui.Column(c, func() {
				if files.viewer.error != "" {
					inspectionEmpty(c, files.viewer.error)
				} else if files.viewer.preview != nil {
					filePreviewContent(c, &files.viewer, files.path)
				} else if w.inspection.requests["sftp:read"] != nil {
					inspectionEmpty(c, "正在读取文件…")
				} else {
					inspectionEmpty(c, "选择文件以预览")
				}
			}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.Pad(10), layout.Gap(6)).Bg(c.Theme.BgContainer)
		})
	}
	if files.queueOpen {
		split := paneSplit{name: "传输队列高度", vertical: true, visible: true, fromEnd: true,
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
		toolButton(c, lucide.ArrowUp, "上一级", directory == "/" || !files.status.Polished, func() { w.sftpNavigate("remoteFileNavigate", "", 1) })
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
		toolButton(c, lucide.Copy, "复制完整路径", w.manager == nil, func() { w.fileActionError(clipboard.WriteText(w.manager.app, directory)) })
		toolButton(c, lucide.RefreshCw, "刷新远程目录", false, w.loadSFTP)
		toolButton(c, lucide.FolderPlus, "新建文件夹", !files.status.Ready, func() { w.beginRemoteFileAction("mkdir", ipc.DirectoryEntry{}) })
		if fileToolbarSwitch(c, "隐藏文件", &pref.ShowHidden) {
			w.saveInspectionPreference(pref)
		}
		if len(selected) > 1 && ui.Button(c, fmt.Sprintf("下载 %d 项", len(selected))).Icon(lucide.Download).Small().Text().Clicked() {
			w.downloadSFTP(selected, true)
		}
		upload := dismissibleDropdown(c, ui.Dropdown(c, []ui.MenuItem{
			{Key: "files", Label: "上传文件", Icon: lucide.File},
			{Key: "folders", Label: "上传文件夹", Icon: lucide.Folder},
		}).Trigger(ui.TriggerClick), func() {
			ui.Button(c, "上传").Icon(lucide.Upload).IconRight(lucide.ChevronDown).Small()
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
		label := "未连接"
		if files.status.Ready {
			color = c.Theme.Success.Text
			label = fmt.Sprintf("%d ms", files.status.LatencyMillis)
		}
		ui.Row(c, func() {
			ui.Div(c, layout.Size(6, 6)).Radius(3).Bg(color)
			ui.Text(c, hostName+" · "+fileProtocolName(w.fileProtocol())+" · "+label).Size(12).Secondary().NoWrap()
		}, layout.Gap(6), layout.Middle(), layout.Shrink(0))
	}, layout.H(40), layout.Shrink(0), layout.Gap(5), layout.Middle(), layout.PadVH(4, 8)).Bg(c.Theme.BgContainer)
}

func (w *Window) sftpTable(c *ui.Context, rows []ipc.DirectoryEntry) {
	files := &w.inspection.remoteFiles
	const rowH = 31
	ui.Row(c, func() {
		for _, column := range []struct {
			key, label string
			width      float32
		}{{"name", "名称", 0}, {"size", "大小", 53}, {"modified", "修改时间", 92}, {"permissions", "权限", 45}} {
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
			ui.Text(c, "松开以上传到当前目录").Secondary().Layout(layout.PadVH(4, 8))
		}
		if files.directory == nil {
			inspectionEmpty(c, "正在读取远程目录…")
			return
		}
		if files.directory.Limited {
			inspectionEmpty(c, "仅显示前 2000 项")
		}
		if len(rows) == 0 {
			inspectionEmpty(c, "目录为空")
			return
		}
		ui.VirtualList(c, len(rows), rowH, func(i int) { w.sftpRow(c, rows, i) }, layout.Fill(), layout.MinH(0)).A11yLabel("远程文件")
	}).Layout(layout.Fill(), layout.MinH(0)).A11yLabel("拖放文件上传")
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
				if ui.IconButton(c, lucide.Download, "下载 "+inspectLabel(name)).Size(24, 14).Clicked() {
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
		{Key: "download", Label: "下载", Icon: lucide.Download},
		{Key: "save", Label: "下载到…", Icon: lucide.FolderOpen},
		{Divider: true},
		{Key: "copy", Label: "复制路径", Icon: lucide.Copy},
		{Key: "terminal", Label: "在终端中打开", Icon: lucide.Terminal, Disabled: w.fileProtocol() != model.SFTP},
		{Key: "rename", Label: "重命名…", Icon: lucide.Pencil},
		{Key: "chmod", Label: "权限…", Icon: lucide.LockKeyhole, Disabled: !files.status.Permissions},
		{Key: "delete", Label: "删除…", Icon: lucide.Trash2, Danger: true},
		{Key: "refresh", Label: "刷新", Icon: lucide.RefreshCw},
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
		if ui.Button(c, "传输队列").Icon(glyph).Small().Text().Clicked() {
			files.queueOpen = !files.queueOpen
		}
		if count := activeSFTPTransfers(files.transfer); count > 0 {
			ui.Tag(c, fmt.Sprintf("%d 进行中", count)).Color("secondary")
		}
		ui.Div(c, layout.Grow(1))
		if files.status.Polished && files.queueOpen && slices.ContainsFunc(files.transfer, func(job ipc.FileTransfer) bool { return job.State == "complete" || job.State == "skipped" }) {
			if ui.Button(c, "清除已完成").Small().Text().Clicked() {
				w.sftpTransfer("remoteTransferClear", "", ipc.RemoteTool{})
			}
		}
	}, layout.H(34), layout.Shrink(0), layout.Middle(), layout.PadVH(0, 8), layout.Gap(6)).Bg(c.Theme.BgContainer)
	if !files.queueOpen {
		return
	}
	ui.Scroll(c, func() {
		if len(files.transfer) == 0 {
			inspectionEmpty(c, "暂无传输")
		}
		for _, job := range files.transfer {
			ui.Key(c, job.ID, func() { w.sftpQueueJob(c, job) })
		}
	}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.PadVH(2, 10)).Bg(c.Theme.BgContainer)
}

func (w *Window) sftpQueueJob(c *ui.Context, job ipc.FileTransfer) {
	state := map[string]string{"queued": "等待", "running": "传输中", "conflict": "同名项", "cancelled": "已取消", "failed": "失败", "complete": "已完成", "skipped": "已跳过"}[job.State]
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
		ui.Text(c, state).Secondary().Size(12).NoWrap()
		switch job.State {
		case "running", "queued":
			if ui.Button(c, "取消").Small().Text().Clicked() {
				w.sftpTransfer("remoteTransferCancel", job.ID, ipc.RemoteTool{})
			}
		case "failed", "cancelled":
			if ui.Button(c, "重试").Small().Text().Clicked() {
				w.sftpTransfer("remoteTransferRetry", job.ID, ipc.RemoteTool{Conflict: "ask"})
			}
		case "conflict":
			for _, choice := range []struct{ key, label string }{{"overwrite", "覆盖"}, {"skip", "跳过"}, {"rename", "重命名"}} {
				label := choice.label
				if job.Directory && choice.key == "overwrite" {
					label = "替换文件夹"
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
				toolButton(c, lucide.FolderOpen, "在文件管理器中显示", false, func() { w.fileActionError(shell.RevealPath(w.manager.app, job.LocalPath)) })
				toolButton(c, lucide.ExternalLink, "打开下载的文件", false, func() { w.fileActionError(shell.OpenPath(w.manager.app, job.LocalPath)) })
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
	return fmt.Sprintf("%s/s · %ds", sftpSize(rate), max(0, (job.Total-job.Bytes)/rate))
}
