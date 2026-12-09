package window

import (
	"path"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/sys/clipboard"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

type gitWorkbenchGroup struct {
	key    string
	action ipc.GitWriteAction
	rows   []gitListRow
}

func gitWorkbenchGroups(status *ipc.GitStatus) []gitWorkbenchGroup {
	groups := []gitWorkbenchGroup{{key: "staged", action: ipc.GitUnstageAll}, {key: "unstaged", action: ipc.GitStageAll}, {key: "conflicts"}}
	if status == nil {
		return groups
	}
	for _, change := range status.Changes {
		if change.Index == "U" || change.Worktree == "U" {
			groups[2].rows = append(groups[2].rows, makeGitFileRow(change, "U", ipc.WorktreeDiff, ""))
			continue
		}
		if change.Index != "" && change.Index != "?" {
			row := makeGitFileRow(change, change.Index, ipc.StagedDiff, "")
			row.added, row.removed = change.IndexAdded, change.IndexRemoved
			groups[0].rows = append(groups[0].rows, row)
		}
		if change.Worktree != "" {
			kind := ipc.WorktreeDiff
			if change.Worktree == "?" {
				kind = ipc.UntrackedDiff
			}
			row := makeGitFileRow(change, change.Worktree, kind, "")
			row.added, row.removed = change.WorktreeAdded, change.WorktreeRemoved
			groups[1].rows = append(groups[1].rows, row)
		}
	}
	return groups
}

type gitWorkbenchRow struct {
	file  gitListRow
	group gitWorkbenchGroup
	dir   string
}

func (w *Window) gitWorkbenchChanges(c *ui.Context, footer func()) {
	g := &w.inspection.git
	b := &g.workbench
	groups := gitWorkbenchGroups(g.status)
	var rows []gitWorkbenchRow
	reveal := -1
	for _, group := range groups {
		if len(group.rows) == 0 {
			continue
		}
		rows = append(rows, gitWorkbenchRow{group: group})
		if b.revealRow != "" {
			for _, row := range group.rows {
				if gitRowKey(row.selection) == b.revealRow {
					delete(b.collapsed, group.key+"\x00"+row.detail)
				}
			}
		}
		files := group.rows
		if b.tree {
			files = slices.Clone(files)
			slices.SortStableFunc(files, func(a, b gitListRow) int { return strings.Compare(a.detail, b.detail) })
		}
		previous := ""
		for _, row := range files {
			dir := ""
			if b.tree {
				dir = row.detail
			}
			if dir != "" && dir != previous {
				rows = append(rows, gitWorkbenchRow{dir: dir, group: group})
			}
			previous = dir
			if !b.tree || !b.collapsed[group.key+"\x00"+dir] {
				if b.revealRow != "" && gitRowKey(row.selection) == b.revealRow {
					reveal = len(rows)
				}
				rows = append(rows, gitWorkbenchRow{file: row, group: group})
			}
		}
	}
	ui.Column(c, func() {
		if len(rows) == 0 {
			inspectionPlaceholder(c, lucide.Check, gitText("clean"))
		} else {
			w.gitWorkbenchSelectAll(c, gitSelectAll(groups))
			scrollTo := -1
			list := ui.VirtualList(c, len(rows), 28, func(i int) {
				row := rows[i]
				switch {
				case row.dir != "":
					w.gitWorkbenchDir(c, row)
				case row.file.selection.Kind == "":
					w.gitWorkbenchGroup(c, row.group)
				default:
					w.gitWorkbenchFile(c, row.file, func(step int) {
						for n := i + step; n >= 0 && n < len(rows); n += step {
							if sel := rows[n].file.selection; sel.Kind != "" {
								w.selectGit(sel)
								g.focusRow = gitRowKey(sel)
								scrollTo = n
								break
							}
						}
					})
				}
			}, layout.Fill(), layout.MinH(0)).A11yLabel(gitText("fileList"))
			if scrollTo >= 0 {
				list.ScrollToIndex(scrollTo)
			} else if reveal >= 0 {
				list.ScrollIntoView(reveal)
				b.revealRow = ""
			}
		}
		if footer != nil {
			footer()
		}
	}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.Pad(6)).Bg(c.Theme.BgContainer)
}

// gitSelectAllState is the list's select-all checkbox: checked when every
// change is staged, mixed when some are. Conflicts are left out; they are
// resolved, not staged.
type gitSelectAllState struct {
	checked, mixed bool
	action         ipc.GitWriteAction
	staged, total  int
}

func gitSelectAll(groups []gitWorkbenchGroup) gitSelectAllState {
	pending := map[string]bool{} // path: has unstaged changes
	for _, row := range groups[0].rows {
		pending[string(row.selection.Path)] = false
	}
	for _, row := range groups[1].rows {
		pending[string(row.selection.Path)] = true
	}
	s := gitSelectAllState{total: len(pending)}
	for _, unstaged := range pending {
		if !unstaged {
			s.staged++
		}
	}
	if s.total == 0 {
		return s
	}
	s.checked = len(groups[1].rows) == 0
	s.mixed = !s.checked && len(groups[0].rows) != 0
	s.action = ipc.GitStageAll
	if s.checked {
		s.action = ipc.GitUnstageAll
	}
	return s
}

// gitWorkbenchSelectAll stages every change, or unstages every change when
// all are staged. Its checkbox lines up with the file checkboxes.
func (w *Window) gitWorkbenchSelectAll(c *ui.Context, s gitSelectAllState) {
	if s.total == 0 {
		return
	}
	b := &w.inspection.git.workbench
	allowed := b.mode != "" && !b.busy
	label := gitText("selectAll")
	if s.checked {
		label = gitText("deselectAll")
	}
	checked := s.checked
	ui.Row(c, func() {
		ui.Checkbox(c, "", &checked).Indeterminate(s.mixed).A11yLabel(gitText("selectAll")).Disabled(!allowed).Changed()
		if checked != s.checked && allowed {
			w.requestGitWrite(ipc.GitWriteRequest{Action: s.action}, nil, nil)
		}
		ui.Text(c, label).Size(c.Theme.FontSizeSM).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		ui.Text(c, gitText("stagedCount", "staged", s.staged, "total", s.total)).Size(c.Theme.FontSizeSM).Secondary().NoWrap()
	}, layout.H(28), layout.Stretch(), layout.Shrink(0), layout.MinW(0), layout.Middle(), layout.Gap(3), layout.PadVH(0, 3))
}

func (w *Window) gitWorkbenchGroup(c *ui.Context, group gitWorkbenchGroup) {
	b := &w.inspection.git.workbench
	label := gitText("group", "name", gitText(group.key), "count", len(group.rows))
	ui.Row(c, func() {
		ui.Text(c, label).Size(c.Theme.FontSizeSM).Weight(text.Medium).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		if group.action != "" && ui.Button(c, gitActionLabel(group.action)).Small().Text().
			Disabled(b.busy || b.mode == "").Clicked() {
			w.requestGitWrite(ipc.GitWriteRequest{Action: group.action}, nil, nil)
		}
	}, layout.H(28), layout.Middle(), layout.PadVH(0, 5), layout.MinW(0)).
		Bg(c.Theme.BgLayout).Radius(c.Theme.RadiusSM).Semantics(a11y.RoleGroup, label)
}

func (w *Window) gitWorkbenchDir(c *ui.Context, row gitWorkbenchRow) {
	b := &w.inspection.git.workbench
	key := row.group.key + "\x00" + row.dir
	icon := lucide.ChevronDown
	if b.collapsed[key] {
		icon = lucide.ChevronRight
	}
	// The chevron sits in the checkbox column of the file rows below, with
	// the same padding, so the tree's levels line up.
	box := c.ThemeFor(theme.CompCheckbox).Components.Checkbox.ControlInteractiveSize
	toggle := ui.Row(c, func() {
		ui.Row(c, func() {
			ui.Icon(c, icon).Size(14).Color(c.Theme.TextSecondary)
		}, layout.W(box), layout.Center(), layout.Shrink(0))
		ui.Text(c, row.dir).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
	}, layout.H(28), layout.Fill(), layout.MinW(0), layout.Middle(), layout.Gap(3), layout.PadVH(0, 3)).
		Semantics(a11y.RoleButton, row.dir).A11yState(a11y.Expandable).Radius(c.Theme.RadiusSM)
	if !b.collapsed[key] {
		toggle.A11yState(a11y.Expanded)
	}
	hit := toggle.Focusable(input.CursorPointer)
	if hit.Hovered {
		toggle.Bg(c.Theme.ItemHoverBg)
	}
	if hit.FocusVisible {
		toggle.Border(1, c.Theme.FocusRing)
	}
	if hit.Clicked {
		if b.collapsed == nil {
			b.collapsed = make(map[string]bool)
		}
		b.collapsed[key] = !b.collapsed[key]
	}
}

func gitFileWrite(sel gitSelection, action ipc.GitWriteAction) ipc.GitWriteRequest {
	req := ipc.GitWriteRequest{Action: action, Diff: sel.Kind, Paths: [][]byte{sel.Path}}
	if len(sel.Previous) != 0 && (action == ipc.GitStage || action == ipc.GitUnstage || action == ipc.GitDiscardFile) {
		req.Paths = append(req.Paths, sel.Previous)
	}
	return req
}

func gitActionLabel(action ipc.GitWriteAction) string {
	return gitText(string(action))
}

func (w *Window) gitWorkbenchFile(c *ui.Context, row gitListRow, move func(int)) {
	g := &w.inspection.git
	b := &g.workbench
	sel := row.selection
	key := gitRowKey(sel)
	staged := sel.Kind == ipc.StagedDiff
	action := ipc.GitStage
	if staged {
		action = ipc.GitUnstage
	}
	run := func() { w.requestGitWrite(gitFileWrite(sel, action), nil, nil) }
	allowed := row.code != "U" && b.mode != "" && !b.busy
	ui.Row(c, func() {
		ui.Checkbox(c, "", &staged).A11yLabel(gitActionLabel(action) + " " + row.title).Disabled(!allowed).Changed()
		if staged != (sel.Kind == ipc.StagedDiff) && allowed {
			run()
		}
		ui.Text(c, row.code).Size(c.Theme.FontSizeSM).Color(gitStatusColor(c.Theme, row.code)).
			Layout(layout.W(15), layout.Shrink(0))
		body := ui.Row(c, func() {
			ui.Text(c, row.title).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
			if !b.tree && row.detail != "" {
				ui.Text(c, row.detail).Size(c.Theme.FontSizeSM).Secondary().NoWrap().Ellipsis().
					Layout(layout.MinW(0), layout.MaxW(58))
			}
			gitLineCountColumns(c, row.added, row.removed, 32)
		}, layout.H(28), layout.Grow(1), layout.MinW(0), layout.Middle(), layout.Gap(3), layout.PadVH(0, 3)).
			Semantics(a11y.RoleButton, string(sel.Kind)+" "+row.code+" "+row.title).Radius(c.Theme.RadiusSM)
		hit := body.Focusable(input.CursorPointer)
		if key == gitRowKey(w.inspectionPreference().Git) {
			body.Bg(c.Theme.ItemSelectedBg).A11yState(a11y.Selected)
		} else if hit.Hovered {
			body.Bg(c.Theme.ItemHoverBg)
		}
		if hit.FocusVisible {
			body.Border(1, c.Theme.FocusRing)
		}
		if hit.Clicked {
			w.selectGit(sel)
		}
		if g.focusRow == key {
			c.SetFocus(body.ID())
			g.focusRow = ""
		}
		for _, event := range c.KeysFor(body.ID()) {
			if !event.Down || event.Mods != 0 {
				continue
			}
			switch event.Key {
			case input.KeyUp, input.KeyK:
				move(-1)
			case input.KeyDown, input.KeyJ:
				move(1)
			case input.KeySpace:
				if allowed {
					run()
				}
			}
		}
		if point, open := itemContextPoint(c, body, c.KeysFor(body.ID())); open {
			c.SetFocus(body.ID())
			w.gitWorkbenchFileMenu(c, body, point, row, action)
		}
	}, layout.H(28), layout.Fill(), layout.MinW(0), layout.Middle(), layout.Gap(3), layout.PadVH(0, 3)).Clip()
}

func (w *Window) gitWorkbenchFileMenu(c *ui.Context, owner *ui.Box, point geom.Point, row gitListRow, action ipc.GitWriteAction) {
	b := &w.inspection.git.workbench
	sel := row.selection
	remote := w.isRemoteInspectionTab()
	var items []ui.MenuItem
	if row.code == "U" {
		items = append(items, ui.MenuItem{Key: "resolve", Label: gitText("terminal"), Icon: lucide.Terminal})
	} else {
		items = append(items, ui.MenuItem{Key: string(action), Label: gitActionLabel(action), Disabled: b.mode == "" || b.busy})
		if sel.Kind != ipc.StagedDiff {
			items = append(items, ui.MenuItem{Key: "discard", Label: gitText("discard"), Disabled: b.mode == "" || b.busy})
		}
		items = append(items, ui.MenuItem{Key: "ignore", Label: gitText("ignorePath"), Disabled: b.mode == "" || b.busy})
	}
	items = append(items, ui.MenuItem{Divider: true},
		ui.MenuItem{Key: "locate", Label: gitText("locate"), Icon: lucide.File},
		ui.MenuItem{Key: "reveal", Label: gitText("reveal"), Icon: lucide.FolderOpen, Disabled: remote},
		ui.MenuItem{Key: "copy", Label: gitText("copyPath"), Icon: lucide.Copy},
		ui.MenuItem{Key: "history", Label: gitText("fileHistory"), Icon: lucide.History})
	contextMenuAtWith(c, owner.ID(), point, items, func(key string) {
		switch key {
		case string(action):
			w.requestGitWrite(gitFileWrite(sel, action), nil, nil)
		case "discard":
			w.discardGitChange(gitFileWrite(sel, ipc.GitDiscardFile))
		case "ignore":
			w.requestGitWrite(gitFileWrite(sel, ipc.GitIgnorePath), nil, nil)
		case "resolve":
			w.showGitTerminalAction(ipc.GitWriteRequest{})
		case "history":
			w.startFileGitHistory(sel.Path, true)
		case "copy":
			if remote && w.manager != nil {
				w.fileActionError(clipboard.WriteText(w.manager.app, path.Join(w.inspection.git.root.Path, string(sel.Path))))
			} else {
				w.fileContextAction(key, string(sel.Path), &sel)
			}
		default:
			w.fileContextAction(key, string(sel.Path), &sel)
		}
	}, ui.ContextMenuOptions{Width: 240, NoAutoSelect: true})
}

func (w *Window) discardGitChange(req ipc.GitWriteRequest) {
	label := ""
	if len(req.Paths) > 0 {
		label = inspectLabel(string(req.Paths[0]))
	}
	w.confirmGitAction(gitText("discard"), gitText("discardPrompt", "path", label), func() {
		w.requestGitWrite(req, nil, nil)
	})
}
