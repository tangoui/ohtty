package window

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/i18n"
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
		return []ui.MenuItem{{Key: "download", Label: i18n.Text("remote.downloadTo"), Icon: lucide.Download, Disabled: true}}
	}
	reveal := i18n.Text("sidebar.revealInFileManager")
	if runtime.GOOS == "darwin" {
		reveal = i18n.Text("sidebar.revealInFinder")
	}
	return []ui.MenuItem{
		{Key: "open", Label: i18n.Text("remote.openWithDefaultApp"), Icon: lucide.ExternalLink},
		{Key: "reveal", Label: reveal, Icon: lucide.FolderOpen},
	}
}

func fileContextItems(directory, git, remote bool) []ui.MenuItem {
	native := nativeFileItems(remote)
	if git {
		items := []ui.MenuItem{
			{Key: "diff", Label: i18n.Text("remote.viewDiff"), Icon: lucide.FileDiff},
			{Key: "locate", Label: i18n.Text("remote.locateInFiles"), Icon: lucide.FolderTree},
			{Divider: true},
			{Key: "copy", Label: i18n.Text("remote.copyPath"), Icon: lucide.Copy, Shortcut: "⌘⌥C"},
		}
		return append(items, native...)
	}
	copyItems := []ui.MenuItem{
		{Key: "copy", Label: i18n.Text("remote.copyPath"), Icon: lucide.Copy, Shortcut: "⌘⌥C"},
		{Key: "relative", Label: i18n.Text("remote.copyRelativePath"), Icon: lucide.Copy, Shortcut: "⌘⌥⇧C"},
		{Key: "name", Label: i18n.Text("remote.copyName"), Icon: lucide.Copy},
		{Key: "insert", Label: i18n.Text("remote.insertPathInTerminal"), Icon: lucide.Terminal},
	}
	if directory {
		items := []ui.MenuItem{
			{Key: "split", Label: i18n.Text("remote.openInNewPane"), Icon: lucide.Columns2},
			{Key: "session", Label: i18n.Text("remote.openInNewSession"), Icon: lucide.Plus},
		}
		if remote {
			items = append(items, native...)
		} else {
			items = append(items, native[1:]...)
		}
		items = append(items, ui.MenuItem{Divider: true})
		items = append(items, copyItems...)
		return append(items, ui.MenuItem{Divider: true},
			ui.MenuItem{Key: "pin", Label: i18n.Text("remote.pinFileRoot"), Icon: lucide.Pin},
			ui.MenuItem{Key: "refresh", Label: i18n.Text("remote.refresh"), Icon: lucide.RefreshCw})
	}
	items := []ui.MenuItem{{Key: "preview", Label: i18n.Text("remote.preview"), Icon: lucide.Eye}}
	items = append(items, native...)
	items = append(items, ui.MenuItem{Divider: true})
	items = append(items, copyItems...)
	return append(items, ui.MenuItem{Key: "split", Label: i18n.Text("remote.openParentInNewPane"), Icon: lucide.Columns2})
}

func (w *Window) fileContextMenu(c *ui.Context, id ui.ID, point geom.Point, path string, directory bool) {
	session := w.state.Session(w.view.session)
	remote := session != nil && session.HostID != "" && session.HostID != "local"
	items := fileContextItems(directory, false, remote)
	if !remote {
		items = w.fileTreeMenu(path, directory, items)
		f := &w.inspection.files
		deleted := !directory && f.showingOnlyChanges() && f.git.index.files[path].code == "D"
		if !deleted && w.client != nil && w.client.Welcome.Capabilities&ipc.TypedTabsV1 != 0 {
			items = append(items, ui.MenuItem{Key: "terminal-tab", Label: i18n.Text("remote.openTerminalInNewTab"), Icon: lucide.Terminal})
		}
	}
	if w.client == nil || w.client.Welcome.Capabilities&ipc.FileActionsV1 == 0 {
		for i := range items {
			switch items[i].Key {
			case "", "preview", "refresh", "show-in-git":
			default:
				items[i].Disabled = true
			}
		}
	}
	source, root := w.inspection.files.source, w.inspection.files.root
	contextMenuAtWith(c, id, point, items, func(action string) {
		if w.inspection.files.source != source || w.inspection.files.root != root {
			return
		}
		w.fileTreeMenuAction(action, path, directory)
	}, ui.ContextMenuOptions{Width: 266, NoAutoSelect: true})
}

func (w *Window) fileTreeMenu(key string, directory bool, base []ui.MenuItem) []ui.MenuItem {
	f := &w.inspection.files
	var items []ui.MenuItem
	if !directory && w.canOpenFileGitChange(key) {
		items = append(items, ui.MenuItem{Key: "show-in-git", Label: i18n.Text("fileWorkspace.showInGit"), Icon: lucide.GitBranch})
	}
	if !directory && f.showingOnlyChanges() && f.git.index.files[key].code == "D" {
		return items
	}
	editable := w.writableFileTree()
	if editable {
		items = append(items,
			ui.MenuItem{Key: "new-file", Label: i18n.Text("remote.newFile"), Icon: lucide.FilePlus},
			ui.MenuItem{Key: "new-folder", Label: i18n.Text("remote.newFolder"), Icon: lucide.FolderPlus})
		if key != "." {
			items = append(items, ui.MenuItem{Key: "copy-file", Label: i18n.Text("sidebar.copy"), Icon: lucide.Copy})
		}
		if key != "." && !directory {
			items = append(items, ui.MenuItem{Key: "duplicate", Label: i18n.Text("remote.duplicateFile"), Icon: lucide.Files})
		}
		if directory && w.manager != nil && w.manager.copiedFile.root == f.root.Path && w.manager.copiedFile.relative != "" {
			items = append(items, ui.MenuItem{Key: "paste-file", Label: i18n.Text("sidebar.paste"), Icon: lucide.ClipboardPaste})
		}
		items = append(items, ui.MenuItem{Divider: true})
	}
	if directory {
		if w.canSearchFiles() {
			items = append(items, ui.MenuItem{Key: "find", Label: i18n.Text("remote.findInFolder"), Icon: lucide.Search, Shortcut: "⌘⇧F"})
		}
		if !f.showingOnlyChanges() && slices.Contains(f.expanded, key) {
			items = append(items, ui.MenuItem{Key: "collapse", Label: i18n.Text("remote.collapseFolder"), Icon: lucide.FolderClosed})
		}
	} else {
		if w.client != nil && w.client.Welcome.Capabilities&ipc.GitPolishV1 != 0 {
			items = append(items, ui.MenuItem{Key: "file-git-history", Label: i18n.Text("remote.fileHistory"), Icon: lucide.History})
		}
		switch strings.ToLower(filepath.Ext(key)) {
		case ".md", ".markdown":
			items = append(items, ui.MenuItem{Key: "markdown", Label: i18n.Text("remote.openMarkdownPreview"), Icon: lucide.BookOpen})
		case ".html", ".htm", ".svg", ".png", ".jpeg", ".jpg", ".gif", ".webp":
			if fileDefaultBrowser() != "" {
				items = append(items, ui.MenuItem{Key: "browser", Label: i18n.Text("remote.openInBrowser"), Icon: lucide.Globe})
			}
		}
	}
	openWith := []ui.MenuItem{{Key: "reveal", Label: i18n.Text("sidebar.revealInFileManager"), Icon: lucide.FolderOpen},
		{Key: "open", Label: i18n.Text("remote.defaultApp"), Icon: lucide.ExternalLink}}
	if runtime.GOOS == "darwin" {
		openWith[0].Label = "Finder"
	}
	for _, app := range installedFileEditors() {
		openWith = append(openWith, ui.MenuItem{Key: "open-with:" + app.target, Label: app.name, Icon: lucide.Code})
	}
	items = append(items, ui.MenuItem{Key: "open-with", Label: i18n.Text("remote.openWith"), Icon: lucide.ExternalLink, Children: openWith})
	items = append(items, ui.MenuItem{Divider: true})
	items = append(items, base...)
	if editable && key != "." {
		items = append(items, ui.MenuItem{Divider: true},
			ui.MenuItem{Key: "rename-file", Label: i18n.Text("sidebar.rename"), Icon: lucide.Pencil, Shortcut: "↵"},
			ui.MenuItem{Key: "trash-file", Label: i18n.Text("sidebar.delete"), Icon: lucide.Trash2, Shortcut: "⌘⌫", Danger: true})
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
	case "show-in-git":
		w.openFileGitChange(key)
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
		w.writeFile("copyFile", parent, "", source, w.reportProblem)
	case "collapse":
		f.expanded = slices.DeleteFunc(f.expanded, func(dir string) bool { return dir == key || strings.HasPrefix(dir, key+"/") })
		f.fileRows = nil
		w.invalidate()
	case "find":
		w.beginFileSearch(parent)
	case "markdown":
		w.chooseWorkspaceFileMode(key, 0, true)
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
		items = append(items, ui.MenuItem{Key: "file-git-history", Label: i18n.Text("remote.fileHistory"), Icon: lucide.History})
	}
	if w.client == nil || w.client.Welcome.Capabilities&ipc.FileActionsV1 == 0 {
		for i := range items {
			items[i].Disabled = items[i].Key != "diff"
		}
	}
	contextMenuAtWith(c, row.ID(), point, items, func(action string) {
		if action == "file-git-history" {
			w.startFileGitHistory(selected.Path, true)
			return
		}
		w.fileContextAction(action, string(selected.Path), &selected)
	}, ui.ContextMenuOptions{Width: 250, NoAutoSelect: true})
}

func (w *Window) previewFileItem(name string) {
	w.chooseWorkspaceFile(name, 0)
}

func (w *Window) openFileTreeItem(key string) {
	w.openFileTreeItemMode(key, filePreviewTab)
}

func (w *Window) openFileTreeItemMode(key string, mode fileOpenMode) {
	f := &w.inspection.files
	if f.showingOnlyChanges() && f.git.index.files[key].code == "D" {
		w.openFileGitChange(key)
		return
	}
	w.openWorkspaceFile(key, 0, false, mode)
}

func (w *Window) chooseWorkspaceFile(name string, line int) {
	w.chooseWorkspaceFileMode(name, line, false)
}

func (w *Window) chooseWorkspaceFileMode(name string, line int, markdown bool) {
	w.openWorkspaceFile(name, line, markdown, filePreviewTab)
}

func (w *Window) chooseLegacyWorkspaceFile(name string, line int, markdown bool) {
	f := &w.inspection.files
	pref := w.inspectionPreference()
	same := pref.FileRoot == f.root.Path && string(pref.File) == name && f.doc().preview != nil
	if !same && w.confirmWorkspaceLeave(func() { w.chooseWorkspaceFileMode(name, line, markdown) }) {
		return
	}
	w.selectWorkspaceFileInTree(name)
	pref.rememberOpenedFile(f.root.Path, name)
	if !same {
		pref.FileRoot, pref.File = f.root.Path, []byte(name)
	}
	w.saveInspectionPreference(pref)
	if !same {
		w.loadFile(name)
	}
	f.doc().markdown = markdown
	if line > 0 {
		f.doc().previewLine = line
	}
	w.invalidate()
}

func (w *Window) selectWorkspaceFileInTree(name string) {
	f := &w.inspection.files
	f.search = fileSearchView{}
	f.workspaceSearch.fullOpen = false
	w.inspection.cancelCalls("files:search")
	w.inspection.cancelCalls("files:full-search")
	f.selected = []string{name}
	f.selectedFolder = ""
	if !f.showingOnlyChanges() {
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if !slices.Contains(f.expanded, parent) {
				f.expanded = append(f.expanded, parent)
				f.fileRows = nil
			}
			w.loadDirectory(parent)
		}
	}
}

func (w *Window) fileContextAction(action, path string, git *gitSelection) {
	f := &w.inspection.files
	if action == "pin" && w.activeFileGroup() != nil {
		w.changeFileRoot(path)
		return
	}
	if action == "pin" && w.confirmWorkspaceLeave(func() { w.fileContextAction(action, path, git) }) {
		return
	}
	switch action {
	case "preview":
		w.openFileTreeItem(path)
		return
	case "refresh":
		refresh := func() { w.reloadFiles(f.source) }
		w.confirmFileReload(refresh)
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
			w.reportProblem(reply.err.Error())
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
		w.reportProblem(err.Error())
	}
}

func terminalPathLiteral(path, shellName string) (string, error) {
	if runtime.GOOS == "windows" {
		if strings.ContainsAny(path, "%!\"\r\n") {
			return "", errors.New(i18n.Text("remote.windowsShellManualPath"))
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
		return "", errors.New(i18n.Text("remote.shellManualControlCharacters"))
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
