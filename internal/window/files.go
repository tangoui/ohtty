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

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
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
	preview            *ipc.FilePreview
	text               *editor.State
	image              image.Image
	imageScale         float32
	imageFitScale      float32
	error              string
	edit               fileInlineEdit
	trash              string
	trashOpen          bool
	markdown           bool
	search             fileSearchView
	workspaceSearch    workspaceSearchView
	document           workspaceDocument
	previewLine        int
}

type fileRootSource struct {
	session, pane, directory string
	follow, remote, ignore   bool
	pinned                   bool
	showHidden               bool
}

func (f *fileInspection) closePreview() {
	f.document.closeDiff()
	f.document = workspaceDocument{}
	if f.text != nil {
		f.text.Close()
		f.text = nil
	}
	f.preview, f.image, f.error = nil, nil, ""
	f.markdown = false
	f.previewLine = 0
	f.imageScale, f.imageFitScale = 0, 0
}

func (w *Window) syncFiles(session *model.Session, tab *model.Tab, pref inspectionPreference) {
	f := &w.inspection.files
	source := fileRootSource{session: session.ID, directory: tab.Directory, ignore: pref.RespectIgnore, showHidden: pref.ShowHidden}
	if f.source != source {
		if f.source.session == source.session && (f.source.directory != source.directory ||
			f.source.follow != source.follow || f.source.pinned != source.pinned || f.source.remote != source.remote) {
			pref.File, pref.FileRoot = nil, ""
			w.saveInspectionPreference(pref)
		}
		w.reloadFiles(source)
	}
}

func (w *Window) reloadFiles(source fileRootSource) {
	v := &w.inspection
	v.cancelCalls("files:")
	f := &v.files
	f.closePreview()
	f.source, f.root = source, ipc.InspectionRoot{}
	f.directories = make(map[string]*ipc.Directory)
	f.directoryErrors = make(map[string]string)
	f.tree, f.expanded, f.selected = nil, nil, nil
	f.fileRows = nil
	f.treeFocus = ""
	f.edit, f.trash, f.trashOpen = fileInlineEdit{}, "", false
	f.search = fileSearchView{}
	f.workspaceSearch = workspaceSearchView{}
	f.treeVersion++
	w.loadDirectory(".")
}

func (w *Window) loadDirectory(relative string) {
	v := &w.inspection
	f := &v.files
	key := "files:dir:" + relative
	if f.directories[relative] != nil || f.directoryErrors[relative] != "" || v.requests[key] != nil {
		return
	}
	req := ipc.InspectionRequest{Path: []byte(relative), Root: f.root.Path, UseSessionDir: !f.source.follow, UsePinnedRoot: f.source.pinned, RespectIgnore: f.source.ignore, HideDotfiles: !f.source.showHidden}
	w.requestInspection(key, ipc.Control{Op: "listDir", PaneID: f.source.pane, Inspect: req}, func(reply inspectionReply) {
		if reply.err != nil {
			f.directoryErrors[relative] = reply.err.Error()
			return
		}
		f.root = reply.data.Root
		f.directories[relative] = reply.data.Directory
		f.tree = f.treeNodes(".")
		f.fileRows = nil
		f.treeVersion++
		if relative == "." {
			pref := w.inspectionPreference()
			if len(pref.File) > 0 && pref.FileRoot == f.root.Path {
				file := string(pref.File)
				f.selected = []string{file}
				for parent := path.Dir(file); parent != "."; parent = path.Dir(parent) {
					if !slices.Contains(f.expanded, parent) {
						f.expanded = append(f.expanded, parent)
					}
					w.loadDirectory(parent)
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
		f.document.name = name
	}
	w.requestInspection("files:preview", w.workspaceDocumentRequest(op, name), func(reply inspectionReply) {
		if reply.err != nil {
			f.error = reply.err.Error()
			return
		}
		f.preview, f.image = reply.data.File, reply.image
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
	pref := w.inspectionPreference()
	ui.Row(c, func() {
		root := f.root.Path
		if root == "" {
			root = f.source.directory
		}
		ui.Text(c, i18n.Text("remote.filesRoot", "path", inspectLabel(homePath(w.home, root)))).Size(c.Theme.FontSizeSM).Secondary().
			NoWrap().Ellipsis().Layout(layout.Shrink(1), layout.MinW(0))
		w.workspaceFileFilterInput(c)
		ui.Div(c, layout.Grow(1))
		ui.Text(c, i18n.Text("remote.pinnedRoot")).Size(c.Theme.FontSizeSM).Secondary().NoWrap()
		ignoreChanged := fileToolbarSwitch(c, i18n.Text("remote.respectGitignore"), &pref.RespectIgnore)
		hiddenChanged := fileToolbarSwitch(c, i18n.Text("remote.showHiddenFiles"), &pref.ShowHidden)
		if ignoreChanged || hiddenChanged {
			update := func() {
				w.saveInspectionPreference(pref)
				w.syncFiles(session, w.currentTab(session), pref)
			}
			if !w.confirmWorkspaceLeave(update) {
				update()
			}
		}
		if w.hasWorkspaceSearch() {
			toolButton(c, lucide.FileSearch, i18n.Text("fileWorkspace.quickOpen"), false, w.showWorkspaceQuickOpen)
			toolButton(c, lucide.Search, i18n.Text("fileWorkspace.fullSearch"), false, func() { w.beginFileSearch(".") })
		}
		toolButton(c, lucide.RefreshCw, i18n.Text("remote.refreshFiles"), false, func() {
			refresh := func() { w.reloadFiles(f.source) }
			if !w.confirmWorkspaceLeave(refresh) {
				refresh()
			}
		})
	}, layout.PadVH(4, 10), layout.Gap(8), layout.Middle()).Bg(c.Theme.BgContainer)
	switch f.root.Fallback {
	case "remote":
		ui.Text(c, i18n.Text("remote.remoteDirectoryFallback")).Secondary().Layout(layout.PadVH(3, 10))
	case "unavailable":
		ui.Text(c, i18n.Text("remote.unavailableDirectoryFallback")).Secondary().Layout(layout.PadVH(3, 10))
	}
	w.workspaceWatch(c)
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
	rows := f.visibleFileRows()
	if len(rows) == 0 {
		inspectionEmpty(c, i18n.Text("remote.emptyDirectory"))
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
	expanded := slices.Contains(f.expanded, key)
	ui.Key(c, key, func() {
		row := ui.Row(c, func() {
			if entry.node.IsLeaf {
				ui.Row(c, func() {}, layout.W(12), layout.Shrink(0))
				ui.Icon(c, lucide.FileText).Size(14).Color(c.Theme.TextSecondary)
			} else {
				chevron := lucide.ChevronRight
				if expanded {
					chevron = lucide.ChevronDown
				}
				ui.Icon(c, chevron).Size(12).Color(c.Theme.TextSecondary)
				ui.Icon(c, lucide.Folder).Size(14).Color(c.Theme.TextSecondary)
			}
			ui.Text(c, entry.node.Title).NoWrap().Ellipsis().Layout(layout.MinW(0))
		}, layout.Fill(), layout.MinW(0), layout.Gap(5), layout.Middle(),
			layout.Padding(geom.Insets{Left: float32(entry.depth*14 + 4), Right: 4})).
			Radius(c.Theme.RadiusSM).Semantics(a11y.RoleTreeItem, entry.node.Title).A11yState(a11y.Selectable)
		selected := slices.Contains(f.selected, key)
		if !entry.node.IsLeaf {
			row.A11yState(a11y.Expandable)
			if expanded {
				row.A11yState(a11y.Expanded)
			}
		}
		row.A11y(func(node *a11y.Node) {
			node.Level = entry.depth + 1
			if !entry.node.IsLeaf {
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
		if !ia.Clicked || ia.Clicks > 1 && !firstClickInFrame(c, row.Rect()) {
			return
		}
		if !entry.node.IsLeaf {
			f.selected = []string{key}
			w.setFileExpanded(c, key, !expanded)
			return
		}
		w.previewFileItem(key)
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
		switch {
		case f.workspaceSearch.fullOpen:
			w.workspaceFullSearch(c)
		case f.search.open:
			w.fileSearchPanel(c)
		case f.error != "":
			inspectionEmpty(c, f.error)
		case f.preview == nil && w.inspection.requests["files:preview"] != nil:
			inspectionPlaceholder(c, lucide.LoaderCircle, i18n.Text("remote.readingFile"))
		case f.preview == nil:
			inspectionPlaceholder(c, lucide.Eye, i18n.Text("remote.selectFileToPreview"))
		case f.document.name != "":
			w.workspaceDocumentView(c)
		default:
			filePreviewContent(c, f, string(w.inspectionPreference().File))
		}
	}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.Pad(10), layout.Gap(6)).Bg(c.Theme.BgContainer)
}

func filePreviewContent(c *ui.Context, f *fileInspection, name string) {
	file := f.preview
	ui.Text(c, inspectLabel(name)).Weight(text.Medium).Ellipsis()
	if file.Truncated {
		ui.Text(c, i18n.Text("remote.previewTruncated")).Secondary()
	}
	switch {
	case file.Special != "":
		inspectionEmpty(c, specialFileLabel(file.Special))
	case file.Size == 0:
		inspectionEmpty(c, i18n.Text("remote.emptyFile"))
	case f.image != nil:
		fileImagePreview(c, f, inspectLabel(name))
	case f.markdown && !file.Binary:
		ui.Markdown(c, string(file.Data), layout.Fill(), layout.MinH(0)).Virtual()
	case file.Binary:
		inspectionEmpty(c, i18n.Count("remote.fileMimeSize", int(min(file.Size, 2)), "mime", file.MIME, "size", file.Size))
	default:
		th := inspectionEditorTheme(c)
		if f.text == nil {
			f.text = editor.NewState(string(file.Data), name, th)
			f.text.Options.RenderLineHighlight = editor.RenderLineHighlightNone
			if f.previewLine > 0 {
				f.text.RevealLine(f.previewLine-1, editor.RevealCenter)
			}
		}
		f.text.Theme = th
		editor.View(c, f.text).ReadOnly(true).Layout(layout.Fill(), layout.MinH(0)).
			Box().Semantics(a11y.RoleTextbox, i18n.Text("remote.filePreview"))
	}
}

func fileImagePreview(c *ui.Context, f *fileInspection, name string) {
	ui.Row(c, func() {
		ui.Row(c, func() {}, layout.Grow(1))
		if ui.Button(c, i18n.Text("remote.fitImage")).Small().Text().Clicked() {
			f.imageScale = 0
		}
		if ui.Button(c, i18n.Text("remote.resetZoom")).Small().Text().Clicked() {
			f.imageScale = 1
		}
	}, layout.Middle(), layout.Gap(6))
	img := f.image
	bounds := img.Bounds()
	viewport := ui.Column(c, func() {}, layout.Fill(), layout.MinW(0), layout.MinH(0)).
		Clip().Radius(c.Theme.RadiusSM).Bg(c.Theme.FillQuaternary).Semantics(a11y.RoleImage, name)
	viewport.PaintOver(func(list *paint.List, rect geom.Rect) {
		if rect.W <= 0 || rect.H <= 0 {
			return
		}
		f.imageFitScale = min(rect.W/float32(bounds.Dx()), rect.H/float32(bounds.Dy()))
		scale := f.imageScale
		if scale == 0 {
			scale = f.imageFitScale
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
	if w.settingsOpen || f.image == nil {
		return
	}
	scale := f.imageScale
	if scale == 0 {
		scale = f.imageFitScale
		if scale == 0 {
			scale = 1
		}
	}
	f.imageScale = max(.05, min(8, scale*factor))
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
