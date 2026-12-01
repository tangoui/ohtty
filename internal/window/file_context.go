package window

import (
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/sys/clipboard"
	"github.com/tangoui/tango/sys/shell"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
)

func itemContextPoint(c *ui.Context, row *ui.Box, keys []input.KeyEvent) (geom.Point, bool) {
	if point, ok := c.ContextMenuFor(row.ID()); ok {
		return point, true
	}
	for _, event := range keys {
		if event.Down && (event.Key == input.KeyContextMenu || event.Key == input.KeyF10 && event.Mods.Has(input.ModShift)) {
			r := row.Rect()
			return geom.Pt(r.X+8, r.Bottom()), true
		}
	}
	return geom.Point{}, false
}

func nativeFileItems(remote bool) []ui.MenuItem {
	if remote {
		return []ui.MenuItem{{Key: "download", Label: "下载到…", Icon: lucide.Download, Disabled: true}}
	}
	reveal := "在文件管理器中显示"
	if runtime.GOOS == "darwin" {
		reveal = "在 Finder 中显示"
	}
	return []ui.MenuItem{
		{Key: "open", Label: "用默认应用打开", Icon: lucide.ExternalLink},
		{Key: "reveal", Label: reveal, Icon: lucide.FolderOpen},
	}
}

func fileContextItems(directory, git, remote bool) []ui.MenuItem {
	native := nativeFileItems(remote)
	if git {
		items := []ui.MenuItem{
			{Key: "diff", Label: "查看差异", Icon: lucide.FileDiff},
			{Key: "locate", Label: "在文件页定位", Icon: lucide.FolderTree},
			{Divider: true},
			{Key: "copy", Label: "复制路径", Icon: lucide.Copy, Shortcut: "⌘⌥C"},
		}
		return append(items, native...)
	}
	copyItems := []ui.MenuItem{
		{Key: "copy", Label: "复制路径", Icon: lucide.Copy, Shortcut: "⌘⌥C"},
		{Key: "relative", Label: "复制相对路径", Icon: lucide.Copy, Shortcut: "⌘⌥⇧C"},
		{Key: "name", Label: "复制名称", Icon: lucide.Copy},
		{Key: "insert", Label: "把路径插入当前终端", Icon: lucide.Terminal},
	}
	if directory {
		items := []ui.MenuItem{
			{Key: "split", Label: "在新分屏中打开", Icon: lucide.Columns2},
			{Key: "session", Label: "在新会话中打开", Icon: lucide.Plus},
		}
		if remote {
			items = append(items, native...)
		} else {
			items = append(items, native[1:]...)
		}
		items = append(items, ui.MenuItem{Divider: true})
		items = append(items, copyItems...)
		return append(items, ui.MenuItem{Divider: true},
			ui.MenuItem{Key: "pin", Label: "设为文件页根目录", Icon: lucide.Pin},
			ui.MenuItem{Key: "refresh", Label: "刷新", Icon: lucide.RefreshCw})
	}
	items := []ui.MenuItem{{Key: "preview", Label: "预览", Icon: lucide.Eye}}
	items = append(items, native...)
	items = append(items, ui.MenuItem{Divider: true})
	items = append(items, copyItems...)
	return append(items, ui.MenuItem{Key: "split", Label: "在新分屏中打开所在目录", Icon: lucide.Columns2})
}

func (w *Window) fileContextMenu(c *ui.Context, id ui.ID, point geom.Point, path string, directory bool) {
	session := w.state.Session(w.view.session)
	remote := session != nil && session.HostID != "" && session.HostID != "local"
	items := fileContextItems(directory, false, remote)
	if !remote {
		items = w.fileTreeMenu(path, directory, items)
		if w.client != nil && w.client.Welcome.Capabilities&ipc.TypedTabsV1 != 0 {
			items = append(items, ui.MenuItem{Key: "terminal-tab", Label: "在新标签页中打开终端", Icon: lucide.Terminal})
		}
	}
	if w.client == nil || w.client.Welcome.Capabilities&ipc.FileActionsV1 == 0 {
		for i := range items {
			switch items[i].Key {
			case "", "preview", "refresh":
			default:
				items[i].Disabled = true
			}
		}
	}
	source, root := w.inspection.files.source, w.inspection.files.root
	ui.ContextMenuAtWith(c, id, point, items, func(action string) {
		if w.inspection.files.source != source || w.inspection.files.root != root {
			return
		}
		w.fileTreeMenuAction(action, path, directory)
	}, ui.ContextMenuOptions{Width: 266, NoAutoSelect: true})
}

func (w *Window) fileTreeMenu(key string, directory bool, base []ui.MenuItem) []ui.MenuItem {
	f := &w.inspection.files
	var items []ui.MenuItem
	editable := w.writableFileTree()
	if editable {
		items = append(items,
			ui.MenuItem{Key: "new-file", Label: "新文件", Icon: lucide.FilePlus},
			ui.MenuItem{Key: "new-folder", Label: "新建文件夹", Icon: lucide.FolderPlus})
		if key != "." {
			items = append(items, ui.MenuItem{Key: "copy-file", Label: "复制", Icon: lucide.Copy})
		}
		if key != "." && !directory {
			items = append(items, ui.MenuItem{Key: "duplicate", Label: "创建副本", Icon: lucide.Files})
		}
		if directory && w.manager != nil && w.manager.copiedFile.root == f.root.Path && w.manager.copiedFile.relative != "" {
			items = append(items, ui.MenuItem{Key: "paste-file", Label: "粘贴", Icon: lucide.ClipboardPaste})
		}
		items = append(items, ui.MenuItem{Divider: true})
	}
	if directory {
		if w.canSearchFiles() {
			items = append(items, ui.MenuItem{Key: "find", Label: "在文件夹中查找", Icon: lucide.Search, Shortcut: "⌘⇧F"})
		}
		if slices.Contains(f.expanded, key) {
			items = append(items, ui.MenuItem{Key: "collapse", Label: "折叠文件夹", Icon: lucide.FolderClosed})
		}
	} else {
		if w.client != nil && w.client.Welcome.Capabilities&ipc.GitPolishV1 != 0 {
			items = append(items, ui.MenuItem{Key: "file-git-history", Label: "查看文件历史", Icon: lucide.History})
		}
		switch strings.ToLower(filepath.Ext(key)) {
		case ".md", ".markdown":
			items = append(items, ui.MenuItem{Key: "markdown", Label: "打开 Markdown 预览", Icon: lucide.BookOpen})
		case ".html", ".htm", ".svg", ".png", ".jpeg", ".jpg", ".gif", ".webp":
			if fileDefaultBrowser() != "" {
				items = append(items, ui.MenuItem{Key: "browser", Label: "在浏览器中打开", Icon: lucide.Globe})
			}
		}
	}
	openWith := []ui.MenuItem{{Key: "reveal", Label: "在文件管理器中显示", Icon: lucide.FolderOpen},
		{Key: "open", Label: "默认应用", Icon: lucide.ExternalLink}}
	if runtime.GOOS == "darwin" {
		openWith[0].Label = "Finder"
	}
	for _, app := range installedFileEditors() {
		openWith = append(openWith, ui.MenuItem{Key: "open-with:" + app.target, Label: app.name, Icon: lucide.Code})
	}
	items = append(items, ui.MenuItem{Key: "open-with", Label: "打开于", Icon: lucide.ExternalLink, Children: openWith})
	items = append(items, ui.MenuItem{Divider: true})
	items = append(items, base...)
	if editable && key != "." {
		items = append(items, ui.MenuItem{Divider: true},
			ui.MenuItem{Key: "rename-file", Label: "重命名", Icon: lucide.Pencil, Shortcut: "↵"},
			ui.MenuItem{Key: "trash-file", Label: "删除", Icon: lucide.Trash2, Shortcut: "⌘⌫", Danger: true})
	}
	return items
}

func (w *Window) fileTreeMenuAction(action, key string, directory bool) {
	f := &w.inspection.files
	parent := path.Dir(key)
	if directory {
		parent = key
	}
	switch action {
	case "new-file":
		w.beginFileEdit("createFile", parent)
	case "new-folder":
		w.beginFileEdit("createDirectory", parent)
	case "rename-file":
		w.beginFileEdit("renameFile", key)
	case "trash-file":
		w.askFileTrash(key)
	case "duplicate", "paste-file":
		source := key
		if action == "paste-file" {
			if w.manager == nil || w.manager.copiedFile.root != f.root.Path {
				return
			}
			source = w.manager.copiedFile.relative
		}
		w.writeFile("copyFile", parent, "", source, func(message string) { w.problem = message })
	case "collapse":
		f.expanded = slices.DeleteFunc(f.expanded, func(dir string) bool { return dir == key || strings.HasPrefix(dir, key+"/") })
		f.fileRows = nil
		w.invalidate()
	case "find":
		w.beginFileSearch(parent)
	case "markdown":
		w.previewFileItem(key)
		f.markdown = true
	case "file-git-history":
		w.startFileGitHistory([]byte(key), false)
	default:
		w.fileContextAction(action, key, nil)
	}
}

func (w *Window) gitContextMenu(c *ui.Context, row *ui.Box, selected gitSelection) {
	point, ok := itemContextPoint(c, row, c.KeysFor(row.ID()))
	if !ok || len(selected.Path) == 0 {
		return
	}
	c.SetFocus(row.ID())
	items := fileContextItems(false, true, false)
	if w.isRemoteInspectionTab() {
		items = slices.DeleteFunc(items, func(item ui.MenuItem) bool { return item.Key != "diff" })
	}
	if w.client != nil && w.client.Welcome.Capabilities&ipc.GitPolishV1 != 0 {
		items = append(items, ui.MenuItem{Key: "file-git-history", Label: "查看文件历史", Icon: lucide.History})
	}
	if w.client == nil || w.client.Welcome.Capabilities&ipc.FileActionsV1 == 0 {
		for i := range items {
			items[i].Disabled = items[i].Key != "diff"
		}
	}
	ui.ContextMenuAtWith(c, row.ID(), point, items, func(action string) {
		if action == "file-git-history" {
			w.startFileGitHistory(selected.Path, true)
			return
		}
		w.fileContextAction(action, string(selected.Path), &selected)
	}, ui.ContextMenuOptions{Width: 250, NoAutoSelect: true})
}

func (w *Window) previewFileItem(path string) {
	f := &w.inspection.files
	f.search = fileSearchView{}
	w.inspection.cancelCalls("files:search")
	f.selected = []string{path}
	pref := w.inspectionPreference()
	pref.FileRoot, pref.File = f.root.Path, []byte(path)
	w.saveInspectionPreference(pref)
	w.loadFile(path)
}

func (w *Window) fileContextAction(action, path string, git *gitSelection) {
	f := &w.inspection.files
	switch action {
	case "preview":
		w.previewFileItem(path)
		return
	case "refresh":
		w.reloadFiles(f.source)
		return
	case "diff":
		if git != nil {
			w.selectGit(*git)
		}
		return
	case "locate":
		w.openInspectionTab(model.FilesTab, []byte(path))
		return
	}
	op := "resolveFilePath"
	switch action {
	case "split":
		op = "openFileSplit"
	case "session":
		op = "openFileSession"
	case "terminal-tab":
		op = "openFileTerminalTab"
	case "pin":
		op = "pinFileRoot"
	}
	request := ipc.InspectionRequest{Path: []byte(path), Root: f.root.Path, UseSessionDir: !f.source.follow, UsePinnedRoot: f.source.pinned}
	sourcePane := f.source.pane
	key := "files:context"
	if git != nil {
		g := &w.inspection.git
		request = ipc.InspectionRequest{Path: []byte(path), Root: g.root.Path}
		sourcePane, key = "", "git-context"
	}
	targetPane := w.recentTerminalPane()
	w.requestInspection(key, ipc.Control{Op: op, PaneID: sourcePane, NodeID: targetPane, Inspect: request}, func(reply inspectionReply) {
		if reply.err != nil {
			w.problem = reply.err.Error()
			return
		}
		if reply.data == nil || reply.data.Path == nil {
			return
		}
		if reply.state != nil {
			w.update(*reply.state)
		}
		abs, rel := string(reply.data.Path.Absolute), string(reply.data.Path.Relative)
		switch action {
		case "split", "session", "terminal-tab":
			w.showSession(reply.sessionID)
			w.showPane(reply.paneID)
		case "pin":
			pref := w.inspectionPreference()
			pref.File, pref.FileRoot = nil, ""
			w.saveInspectionPreference(pref)
		case "copy", "relative", "name":
			value := abs
			if action == "relative" {
				value = rel
			}
			if action == "name" {
				value = filepath.Base(filepath.FromSlash(rel))
			}
			w.fileActionError(clipboard.WriteText(w.manager.app, value))
		case "open":
			w.fileActionError(shell.OpenPath(w.manager.app, abs))
		case "reveal":
			w.fileActionError(shell.RevealPath(w.manager.app, abs))
		case "copy-file":
			w.manager.copiedFile = fileClipboard{root: reply.data.Root.Path, relative: rel}
			w.fileActionError(clipboard.WriteFiles(w.manager.app, []string{abs}))
		case "browser":
			w.launchFileApplication(fileDefaultBrowser(), abs)
		case "insert":
			w.showPane(targetPane)
			if pane := w.terms[targetPane]; pane != nil && w.view.pane == targetPane {
				command := ""
				if s := w.state.Session(w.view.session); s != nil {
					if current := s.Pane(targetPane); current != nil {
						command = current.LastCommand
					}
				}
				literal, err := terminalPathLiteral(abs, command)
				if err == nil {
					_, err = pane.source.Write([]byte(literal))
				}
				w.fileActionError(err)
			}
		default:
			if target, ok := strings.CutPrefix(action, "open-with:"); ok {
				w.launchFileApplication(target, abs)
			}
		}
	})
}

func (w *Window) fileActionError(err error) {
	if err != nil {
		w.problem = err.Error()
	}
}

func terminalPathLiteral(path, shellName string) (string, error) {
	if runtime.GOOS == "windows" {
		if strings.ContainsAny(path, "%!\"\r\n") {
			return "", fmt.Errorf("path contains characters requiring manual input in the Windows shell")
		}
		if strings.HasPrefix(strings.ToLower(shellName), "pwsh") || strings.HasPrefix(strings.ToLower(shellName), "powershell") {
			return "'" + strings.ReplaceAll(path, "'", "''") + "'", nil
		}
		return "\"" + path + "\"", nil
	}
	if strings.IndexFunc(path, func(r rune) bool { return r < 32 || r == 127 }) < 0 {
		if shellName == "fish" {
			path = strings.NewReplacer("\\", "\\\\", "'", "\\'").Replace(path)
			return "'" + path + "'", nil
		}
		return "'" + strings.ReplaceAll(path, "'", "'\\''") + "'", nil
	}
	if shellName != "bash" && shellName != "zsh" {
		return "", fmt.Errorf("this shell requires manual input for paths with control characters")
	}
	var escaped strings.Builder
	escaped.WriteString("$'")
	for i := range len(path) {
		b := path[i]
		switch {
		case b < 32 || b >= 127:
			fmt.Fprintf(&escaped, "\\x%02x", b)
		case b == '\\' || b == '\'':
			escaped.WriteByte('\\')
			escaped.WriteByte(b)
		default:
			escaped.WriteByte(b)
		}
	}
	escaped.WriteByte('\'')
	return escaped.String(), nil
}
