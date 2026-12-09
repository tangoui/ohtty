package window

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/editor"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/paint"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
	_ "golang.org/x/image/webp"
)

type fileInspection struct {
	source             fileRootSource
	root               ipc.InspectionRoot
	directories        map[string]*ipc.Directory
	directoryErrors    map[string]string
	tree               []ui.TreeNode
	fileRows           []fileTreeRow
	treeVersion        int
	height             float32
	treeHeight         float32
	treeFocus          string
	treeScrollOffset   float64
	treeScrollbarUntil time.Time
	expanded, selected []string
	selectedFolder     string
	sessionDir         string
	sessionDirResolved string
	edit               fileInlineEdit
	trash              string
	trashOpen          bool
	search             fileSearchView
	workspaceSearch    workspaceSearchView
	document           workspaceDocument
	activeDocument     *workspaceDocument
	git                fileGitState
	changesOnly        bool
	changedRows        fileChangeRows
}

type fileRootSource struct {
	session, pane, directory string
	follow, remote, ignore   bool
	pinned                   bool
	showHidden               bool
}

func (f *fileInspection) doc() *workspaceDocument {
	if f.activeDocument != nil {
		return f.activeDocument
	}
	return &f.document
}

func (f *fileInspection) closePreview() {
	f.document.close()
	f.activeDocument = nil
}

func (w *Window) syncFiles(session *model.Session, tab *model.Tab, pref inspectionPreference) {
	f := &w.inspection.files
	source := fileRootSource{session: session.ID, directory: tab.Directory, ignore: pref.RespectIgnore, showHidden: pref.ShowHidden}
	if f.source != source {
		if group := w.inspection.fileGroups[filePageKey{session.ID, tab.ID}]; group != nil && group.changingRoot {
			return
		}
		if !w.fileTabsEnabled() && f.source.session == source.session && (f.source.directory != source.directory ||
			f.source.follow != source.follow || f.source.pinned != source.pinned || f.source.remote != source.remote) {
			pref.File, pref.FileRoot = nil, ""
			w.saveInspectionPreference(pref)
		}
		w.reloadFiles(source)
	}
}

func (w *Window) reloadFiles(source fileRootSource) {
	v := &w.inspection
	v.stopActiveDocumentRead()
	v.cancelCalls("files:dir:")
	v.cancelCalls("files:preview")
	v.cancelCalls("files:watch")
	v.cancelCalls("files:search")
	v.cancelCalls("files:name-filter")
	v.cancelCalls("files:quick-open")
	v.cancelCalls("files:git-status")
	v.cancelCalls("files:full-search")
	f := &v.files
	sameRoot := f.source.session == source.session && f.source.directory == source.directory
	query := f.workspaceSearch.filter.query
	keepChanges := sameRoot && f.showingOnlyChanges()
	f.closePreview()
	f.source, f.root = source, ipc.InspectionRoot{}
	if keepChanges {
		f.git.due = time.Time{}
	} else {
		f.git, f.changesOnly = fileGitState{}, false
	}
	f.changedRows = fileChangeRows{}
	f.directories = make(map[string]*ipc.Directory)
	f.directoryErrors = make(map[string]string)
	f.tree, f.expanded, f.selected = nil, nil, nil
	f.fileRows = nil
	f.treeFocus = ""
	f.selectedFolder = ""
	f.edit, f.trash, f.trashOpen = fileInlineEdit{}, "", false
	f.search = fileSearchView{}
	f.workspaceSearch = workspaceSearchView{}
	if keepChanges {
		f.workspaceSearch.filter.query = query
	}
	f.treeVersion++
	w.loadDirectory(".")
}

func (w *Window) loadDirectory(relative string) {
	f := &w.inspection.files
	key := "files:dir:" + relative
	if f.directories[relative] != nil || f.directoryErrors[relative] != "" || w.inspection.requests[key] != nil {
		return
	}
	w.requestFileDirectory(relative, false)
}

func (w *Window) requestFileDirectory(relative string, refresh bool) {
	f := &w.inspection.files
	req := ipc.InspectionRequest{Path: []byte(relative), Root: f.root.Path, UseSessionDir: !f.source.follow, UsePinnedRoot: f.source.pinned, RespectIgnore: f.source.ignore, HideDotfiles: !f.source.showHidden}
	w.requestInspection("files:dir:"+relative, ipc.Control{Op: "listDir", PaneID: f.source.pane, Inspect: req}, func(reply inspectionReply) {
		if reply.err != nil {
			f.directoryErrors[relative] = reply.err.Error()
			return
		}
		delete(f.directoryErrors, relative)
		f.root = reply.data.Root
		f.directories[relative] = reply.data.Directory
		f.tree = f.treeNodes(".")
		f.fileRows = nil
		f.treeVersion++
		if relative == "." && !refresh {
			w.queueFileGitRefresh()
			w.attachFileGroup()
			if w.activeFileGroup() != nil {
				return
			}
			pref := w.inspectionPreference()
			if len(pref.File) > 0 && pref.FileRoot == f.root.Path {
				file := string(pref.File)
				f.selected = []string{file}
				for parent := path.Dir(file); parent != "."; parent = path.Dir(parent) {
					if !slices.Contains(f.expanded, parent) {
						f.expanded = append(f.expanded, parent)
					}
					if !f.showingOnlyChanges() {
						w.loadDirectory(parent)
					}
				}
				w.loadFile(file)
			}
		}
	})
}

func (f *fileInspection) treeNodes(parent string) []ui.TreeNode {
	dir := f.directories[parent]
	if dir == nil {
		return nil
	}
	nodes := make([]ui.TreeNode, 0, len(dir.Entries))
	for _, entry := range dir.Entries {
		name := string(entry.Name)
		if !f.source.showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		key := path.Join(parent, name)
		node := ui.TreeNode{Key: key, Title: inspectLabel(name), IsLeaf: !entry.Dir}
		if entry.Dir {
			node.Children = f.treeNodes(key)
		}
		nodes = append(nodes, node)
	}
	return nodes
}

func (w *Window) loadFile(name string) {
	f := &w.inspection.files
	w.inspection.cancelCalls("files:watch")
	f.closePreview()
	if name == "" {
		w.inspection.cancelCalls("files:preview")
		return
	}
	op := "readFile"
	if w.client != nil && w.client.Welcome.Capabilities&ipc.FileDocumentV1 != 0 {
		op = "openDocument"
		f.doc().name = name
	}
	w.requestInspection("files:preview", w.workspaceDocumentRequest(op, name), func(reply inspectionReply) {
		if reply.err != nil {
			f.doc().error = reply.err.Error()
			return
		}
		f.doc().preview, f.doc().image = reply.data.File, reply.image
	})
}

func decodeFileImage(file *ipc.FilePreview) image.Image {
	if !file.Binary || !strings.HasPrefix(file.MIME, "image/") || len(file.Data) == 0 {
		return nil
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(file.Data))
	const maxPixels = 16 << 20
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > maxPixels/config.Height {
		return nil
	}
	decoded, _, err := image.Decode(bytes.NewReader(file.Data))
	if err != nil {
		return nil
	}
	return decoded
}

func inspectLabel(raw string) string {
	var label strings.Builder
	for len(raw) > 0 {
		r, size := utf8.DecodeRuneInString(raw)
		switch {
		case r == utf8.RuneError && size == 1:
			quoted := strconv.Quote(raw[:1])
			label.WriteString(quoted[1 : len(quoted)-1])
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\\':
			quoted := strconv.QuoteRuneToASCII(r)
			label.WriteString(quoted[1 : len(quoted)-1])
		default:
			label.WriteString(raw[:size])
		}
		raw = raw[size:]
	}
	return label.String()
}

func (w *Window) filePage(c *ui.Context, session *model.Session) {
	f := &w.inspection.files
	w.fileWorkbenchToolbar(c, session)
	switch f.root.Fallback {
	case "remote":
		ui.Text(c, i18n.Text("remote.remoteDirectoryFallback")).Secondary().Layout(layout.PadVH(3, 10))
	case "unavailable":
		ui.Text(c, i18n.Text("remote.unavailableDirectoryFallback")).Secondary().Layout(layout.PadVH(3, 10))
	}
	w.fileGitRefresh(c)
	if group := w.activeFileGroup(); group != nil {
		if due := w.checkActiveFileTab(group, c.Now()); !due.IsZero() {
			c.WakeAt(due)
		}
	} else {
		w.workspaceWatch(c)
	}
	w.inspectionSplit(c, func() { w.fileTree(c) }, func() { w.filePreview(c) })
	w.workspaceQuickOpen(c)
	w.confirmFileTrash(c)
}

func fileToolbarSwitch(c *ui.Context, label string, value *bool) (changed bool) {
	ui.Row(c, func() {
		ui.Text(c, label).Size(c.Theme.FontSizeSM).Secondary().NoWrap()
		changed = ui.Switch(c, value).Small().A11yLabel(label).Changed()
	}, layout.Gap(4), layout.Middle(), layout.Shrink(0))
	return changed
}

const (
	inspectionListMin    = 150
	inspectionPreviewMin = 180
	remoteFileListMin    = 288
)

func (w *Window) inspectionSplit(c *ui.Context, left, right func()) {
	page := w.inspection.page
	preferred, initial := w.pageSplit(page), float32(.34)
	minimum := float32(inspectionListMin)
	legacy := w.inspectionPreference().FilesWidth
	switch page {
	case string(model.SFTPTab):
		initial, minimum = .42, remoteFileListMin
	case gitPage:
		legacy = w.inspectionPreference().GitWidth
	}
	split := paneSplit{name: i18n.Text("remote.fileListPreviewSplit"), visible: true, proportional: true,
		firstMin: minimum, secondMin: inspectionPreviewMin,
		initial: initial, preferred: preferred, legacyPixels: legacy,
		commit: func(value float32) { w.setPageSplit(page, value) }}
	split.body(c, left, right)
}

func (w *Window) fileTree(c *ui.Context) {
	f := &w.inspection.files
	tree := ui.Column(c, func() {
		if !f.showingOnlyChanges() {
			if w.workspaceFileFilter(c) {
				return
			}
			if message := f.directoryErrors["."]; message != "" {
				inspectionEmpty(c, message)
				return
			}
			if f.directories["."] == nil {
				inspectionEmpty(c, i18n.Text("remote.readingDirectory"))
				return
			}
			if f.directories["."].Limited {
				ui.Text(c, i18n.Text("remote.directoryDisplayLimit")).Secondary()
			}
			for _, key := range f.expanded {
				if message := f.directoryErrors[key]; message != "" {
					ui.Text(c, inspectLabel(key)+" · "+message).Secondary().Ellipsis()
					break
				}
				if dir := f.directories[key]; dir != nil && dir.Limited {
					ui.Text(c, inspectLabel(key)+" · "+i18n.Text("remote.directoryDisplayLimit")).Secondary().Ellipsis()
					break
				}
			}
		}
		invalidate := c.Invalidator()
		height := max(f.height, 1)
		ui.Column(c, func() {
			w.fileTreeRows(c, height)
		}, layout.Fill(), layout.MinH(0), layout.MinW(0)).PaintOver(func(_ *paint.List, rect geom.Rect) {
			resized := rect.H != f.height
			f.height = rect.H
			// Tango builds virtual rows using the preceding scroll viewport.
			// Rebuild once more after the new height has been laid out.
			if resized || f.treeHeight != height {
				f.treeHeight = height
				invalidate()
			}
		})
	}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.Pad(8)).Bg(c.Theme.BgContainer)
	if point, ok := c.ContextMenuFor(tree.ID()); ok && f.root.Path != "" {
		w.fileContextMenu(c, tree.ID(), point, ".", true)
	}
}

func (w *Window) fileTreeRows(c *ui.Context, height float32) {
	f := &w.inspection.files
	var rows []fileTreeRow
	empty := "remote.emptyDirectory"
	if f.showingOnlyChanges() {
		query := f.workspaceSearch.filter.query
		rows = f.changedFileRows(query)
		empty = "fileWorkspace.noGitChanges"
		if len(f.git.index.files) != 0 && strings.TrimSpace(query) != "" {
			empty = "fileWorkspace.noMatchingGitChanges"
		}
	} else {
		rows = f.visibleFileRows()
	}
	if len(rows) == 0 {
		inspectionEmpty(c, i18n.Text(empty))
		return
	}
	ui.Column(c, func() {
		barTheme := *c.ThemeFor(theme.CompScrollbar)
		if now := c.Now(); now.Before(f.treeScrollbarUntil) {
			remaining := f.treeScrollbarUntil.Sub(now)
			alpha := min(1, float64(remaining)/float64(160*time.Millisecond))
			if remaining < 160*time.Millisecond {
				c.WakeAt(now.Add(16 * time.Millisecond))
			} else {
				c.WakeAt(f.treeScrollbarUntil.Add(-160 * time.Millisecond))
			}
			barTheme.Components.Scrollbar.Thumb = theme.Fade(c.Theme.TextTertiary, .42*alpha)
			barTheme.Components.Scrollbar.ThumbHover = theme.Fade(c.Theme.TextTertiary, .60*alpha)
		} else {
			barTheme.Components.Scrollbar.Thumb = theme.Color{}
			barTheme.Components.Scrollbar.ThumbHover = theme.Color{}
		}
		barTheme.Components.Scrollbar.Thickness = 3
		barTheme.Components.Scrollbar.TrackInset = 2
		ui.ConfigProvider(c).Theme(&barTheme).Body(func() {
			list := ui.VirtualList(c, len(rows), 28, func(i int) { w.fileTreeRow(c, rows, i) },
				layout.Fill(), layout.MinW(0)).Height(height)
			if f.treeFocus != "" {
				if i := slices.IndexFunc(rows, func(row fileTreeRow) bool { return row.node.Key == f.treeFocus }); i >= 0 {
					list.ScrollIntoView(i)
				}
			}
			if offset := list.Offset(); offset != f.treeScrollOffset {
				f.treeScrollOffset = offset
				f.treeScrollbarUntil = c.Now().Add(700 * time.Millisecond)
				c.Invalidate()
			}
		})
	}, layout.Fill(), layout.MinW(0), layout.MinH(0)).Semantics(a11y.RoleTree, i18n.Text("remote.fileTree"))
}

type fileTreeRow struct {
	node  ui.TreeNode
	depth int
}

const fileEditPlaceholder = "\x00file-edit"

func (f *fileInspection) visibleFileRows() []fileTreeRow {
	if f.fileRows != nil {
		return f.fileRows
	}
	var rows []fileTreeRow
	addEditor := func(depth int) {
		rows = append(rows, fileTreeRow{ui.TreeNode{Key: fileEditPlaceholder}, depth})
	}
	creating := f.edit.newEntry()
	if creating && f.edit.target == "." {
		addEditor(0)
	}
	var visit func([]ui.TreeNode, int)
	visit = func(nodes []ui.TreeNode, depth int) {
		for _, node := range nodes {
			rows = append(rows, fileTreeRow{node, depth})
			if creating && f.edit.target == node.Key {
				addEditor(depth + 1)
			}
			if slices.Contains(f.expanded, node.Key) {
				visit(node.Children, depth+1)
			}
		}
	}
	visit(f.tree, 0)
	f.fileRows = rows
	return rows
}

func (w *Window) fileTreeRow(c *ui.Context, rows []fileTreeRow, i int) {
	f := &w.inspection.files
	entry := rows[i]
	key := entry.node.Key
	if key == fileEditPlaceholder || (f.edit.op == "renameFile" && f.edit.target == key) {
		if f.treeFocus == key {
			f.treeFocus = ""
		}
		w.fileNameEditor(c, entry.depth)
		return
	}
	changesOnly := f.showingOnlyChanges()
	expanded := changesOnly || slices.Contains(f.expanded, key)
	mark := f.git.index.files[key]
	ui.Key(c, key, func() {
		row := ui.Row(c, func() {
			if entry.node.IsLeaf {
				ui.Row(c, func() {}, layout.W(12), layout.Shrink(0))
				glyph, color := fileTypeIcon(key, c.Theme)
				ui.Icon(c, glyph).Size(14).Color(color)
			} else {
				chevron := lucide.ChevronRight
				if expanded {
					chevron = lucide.ChevronDown
				}
				ui.Icon(c, chevron).Size(12).Color(c.Theme.TextSecondary)
				ui.Icon(c, lucide.Folder).Size(14).Color(c.Theme.TextSecondary)
			}
			if changesOnly && mark.code == "D" {
				ui.Row(c, func() {
					ui.RichText(c, ui.Span{Text: entry.node.Title, Strike: true, Color: c.Theme.TextSecondary}).
						Pre().Layout(layout.Shrink(0))
				}, layout.Grow(1), layout.MinW(0), layout.H(c.Theme.FontSize+4)).Clip()
			} else {
				ui.Text(c, entry.node.Title).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
			}
			if f.git.index.repository {
				if entry.node.IsLeaf && isAIFileMark(mark.attribution) {
					filesAIChip(c)
				}
				if entry.node.IsLeaf && mark.code != "" {
					ui.Text(c, mark.code).Size(c.Theme.FontSizeSM).Color(gitStatusColor(c.Theme, mark.code)).
						Layout(layout.W(16), layout.Shrink(0))
				} else if _, changed := f.git.index.ancestors[key]; !entry.node.IsLeaf && changed {
					ui.Text(c, "●").Size(9).Color(c.Theme.Warning.Text).Layout(layout.W(16), layout.Shrink(0))
				}
			}
		}, layout.Fill(), layout.MinW(0), layout.Gap(5), layout.Middle(),
			layout.Padding(geom.Insets{Left: float32(entry.depth*14 + 4), Right: 4})).
			Radius(c.Theme.RadiusSM).Semantics(a11y.RoleTreeItem, entry.node.Title).A11yState(a11y.Selectable)
		selected := slices.Contains(f.selected, key)
		if changesOnly && key == f.selectedFolder {
			selected = selected && !entry.node.IsLeaf
		}
		if !entry.node.IsLeaf {
			row.A11yState(a11y.Expandable)
			if expanded {
				row.A11yState(a11y.Expanded)
			}
		}
		row.A11y(func(node *a11y.Node) {
			node.Level = entry.depth + 1
			if !entry.node.IsLeaf && !changesOnly {
				node.Actions |= a11y.Expand | a11y.Collapse
			}
		})
		ia := row.Focusable(input.CursorPointer)
		if f.treeFocus == key {
			c.SetFocus(row.ID())
			f.treeFocus = ""
		}
		if selected {
			row.Bg(c.Theme.ItemSelectedBg).A11yState(a11y.Selected)
		} else if pointer, inside := c.Pointer(); inside && ia.Hovered && row.Rect().Contains(pointer) {
			row.Bg(c.Theme.ItemHoverBg)
		}
		if ia.FocusVisible && selected {
			row.Border(1, c.Theme.FocusRing)
		}
		keys := c.KeysFor(row.ID())
		if point, ok := itemContextPoint(c, row, keys); ok {
			f.selected = []string{key}
			f.selectedFolder = ""
			if !entry.node.IsLeaf {
				f.selectedFolder = key
			}
			c.SetFocus(row.ID())
			w.fileContextMenu(c, row.ID(), point, key, !entry.node.IsLeaf)
			return
		}
		if action, _, ok := c.A11yAction(row.ID()); ok && !entry.node.IsLeaf {
			if action == a11y.Expand || action == a11y.Collapse {
				w.setFileExpanded(c, key, action == a11y.Expand)
				return
			}
		}
		for _, event := range keys {
			if !event.Down {
				continue
			}
			if w.fileTreeShortcut(event, key, !entry.node.IsLeaf) {
				return
			}
			switch event.Key {
			case input.KeySpace:
				if !entry.node.IsLeaf {
					w.setFileExpanded(c, key, !expanded)
					return
				}
			case input.KeyRight, input.KeyLeft:
				if !entry.node.IsLeaf {
					w.setFileExpanded(c, key, event.Key == input.KeyRight)
				}
			case input.KeyUp, input.KeyDown:
				direction := 1
				if event.Key == input.KeyUp {
					direction = -1
				}
				f.treeFocus = rows[max(0, min(len(rows)-1, i+direction))].node.Key
				c.Invalidator()()
			}
		}
		if !ia.Clicked || !entry.node.IsLeaf && ia.Clicks > 1 && !firstClickInFrame(c, row.Rect()) {
			return
		}
		if !entry.node.IsLeaf {
			f.selected = []string{key}
			f.selectedFolder = key
			w.setFileExpanded(c, key, !expanded)
			return
		}
		w.openFileTreeItemMode(key, fileTreeOpenMode(int(ia.Clicks)))
		c.Invalidator()()
	})
}

func firstClickInFrame(c *ui.Context, bounds geom.Rect) bool {
	for _, event := range c.PointerEvents() {
		if event.Kind == input.Release && event.Button == input.ButtonLeft &&
			event.Clicks == 1 && bounds.Contains(event.Pos) {
			return true
		}
	}
	return false
}

func (w *Window) setFileExpanded(c *ui.Context, key string, expand bool) {
	f := &w.inspection.files
	if f.showingOnlyChanges() {
		return
	}
	if i := slices.Index(f.expanded, key); expand && i < 0 {
		f.fileRows = nil
		f.expanded = append(f.expanded, key)
		w.loadDirectory(key)
	} else if !expand && i >= 0 {
		f.fileRows = nil
		f.expanded = slices.Delete(f.expanded, i, i+1)
	}
	c.Invalidator()()
}

func (w *Window) filePreview(c *ui.Context) {
	f := &w.inspection.files
	ui.Column(c, func() {
		if group := w.activeFileGroup(); group != nil {
			w.fileEditorTabs(c, group)
		}
		switch {
		case f.workspaceSearch.fullOpen:
			w.workspaceFullSearch(c)
		case f.search.open:
			w.fileSearchPanel(c)
		case f.doc().error != "":
			inspectionEmpty(c, f.doc().error)
		case f.doc().preview == nil && (f.doc().loading || w.inspection.requests["files:preview"] != nil):
			inspectionPlaceholder(c, lucide.LoaderCircle, i18n.Text("remote.readingFile"))
		case f.doc().preview == nil:
			w.fileRecentAI(c)
		default:
			name := f.doc().name
			if name == "" {
				name = string(w.inspectionPreference().File)
			}
			w.fileEditorHeader(c, name)
			ui.Column(c, func() {
				if f.doc().name != "" {
					w.workspaceDocumentView(c)
				} else {
					pref := w.inspectionPreference()
					filePreviewBody(c, f, name, !pref.NoFileWrap, !pref.NoFileMinimap)
				}
			}, layout.Fill(), layout.MinW(0), layout.MinH(0))
			w.fileEditorStatus(c, name)
		}
	}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.Pad(10), layout.Gap(6)).Bg(c.Theme.BgContainer)
}

func filePreviewContent(c *ui.Context, f *fileInspection, name string) {
	ui.Text(c, inspectLabel(name)).Weight(text.Medium).Ellipsis()
	filePreviewBody(c, f, name, false, true)
}

func filePreviewBody(c *ui.Context, f *fileInspection, name string, wrap, minimap bool) {
	file := f.doc().preview
	if file.Truncated {
		ui.Text(c, i18n.Text("remote.previewTruncated")).Secondary()
	}
	switch {
	case file.Special != "":
		inspectionEmpty(c, specialFileLabel(file.Special))
	case file.Size == 0:
		inspectionEmpty(c, i18n.Text("remote.emptyFile"))
	case f.doc().image != nil:
		fileImagePreview(c, f, inspectLabel(name))
	case f.doc().markdown && !file.Binary:
		ui.Markdown(c, string(file.Data), layout.Fill(), layout.MinH(0)).Virtual()
	case file.Binary:
		inspectionEmpty(c, i18n.Count("remote.fileMimeSize", int(min(file.Size, 2)), "mime", file.MIME, "size", file.Size))
	default:
		th := inspectionEditorTheme(c)
		if f.doc().text == nil {
			f.doc().text = editor.NewState(string(file.Data), name, th)
			applyFileWordWrap(f.doc().text, wrap)
			applyFileMinimap(f.doc().text, minimap)
			f.doc().text.Options.RenderLineHighlight = editor.RenderLineHighlightNone
			if f.doc().previewLine > 0 {
				f.doc().text.RevealLine(f.doc().previewLine-1, editor.RevealCenter)
			}
		}
		f.doc().text.Theme = th
		editor.View(c, f.doc().text).ReadOnly(true).Layout(layout.Fill(), layout.MinH(0)).
			Box().Semantics(a11y.RoleTextbox, i18n.Text("remote.filePreview"))
	}
}

func fileImagePreview(c *ui.Context, f *fileInspection, name string) {
	ui.Row(c, func() {
		ui.Row(c, func() {}, layout.Grow(1))
		if ui.Button(c, i18n.Text("remote.fitImage")).Small().Text().Clicked() {
			f.doc().imageScale = 0
		}
		if ui.Button(c, i18n.Text("remote.resetZoom")).Small().Text().Clicked() {
			f.doc().imageScale = 1
		}
	}, layout.Middle(), layout.Gap(6))
	img := f.doc().image
	bounds := img.Bounds()
	viewport := ui.Column(c, func() {}, layout.Fill(), layout.MinW(0), layout.MinH(0)).
		Clip().Radius(c.Theme.RadiusSM).Bg(c.Theme.FillQuaternary).Semantics(a11y.RoleImage, name)
	viewport.PaintOver(func(list *paint.List, rect geom.Rect) {
		if rect.W <= 0 || rect.H <= 0 {
			return
		}
		f.doc().imageFitScale = min(rect.W/float32(bounds.Dx()), rect.H/float32(bounds.Dy()))
		scale := f.doc().imageScale
		if scale == 0 {
			scale = f.doc().imageFitScale
		}
		width, height := float32(bounds.Dx())*scale, float32(bounds.Dy())*scale
		dst := geom.Rect{X: rect.X + (rect.W-width)/2, Y: rect.Y + (rect.H-height)/2, W: width, H: height}
		list.Clip(rect, geom.Rad(c.Theme.RadiusSM))
		list.DrawImage(img, dst, geom.Radii{})
		list.Pop()
	})
}

func (w *Window) zoomFileImage(factor float32) {
	f := &w.inspection.files
	if w.inspection.page == string(model.SFTPTab) {
		f = &w.inspection.remoteFiles.viewer
	}
	if w.settingsOpen || f.doc().image == nil {
		return
	}
	scale := f.doc().imageScale
	if scale == 0 {
		scale = f.doc().imageFitScale
		if scale == 0 {
			scale = 1
		}
	}
	f.doc().imageScale = max(.05, min(8, scale*factor))
}

func specialFileLabel(kind string) string {
	switch kind {
	case "directory":
		return i18n.Text("remote.directory")
	case "pipe":
		return i18n.Text("remote.namedPipe")
	case "socket":
		return i18n.Text("remote.socket")
	case "device":
		return i18n.Text("remote.deviceFile")
	}
	return i18n.Text("remote.specialFile")
}
