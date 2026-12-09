package window

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/paint"
	"github.com/tangoui/tango/ui/text"
)

type sidebarDragState struct {
	id, kind string
	start    geom.Point
	moving   bool
}

type sidebarDropTarget struct {
	id, group, kind string
	rect            geom.Rect
}

func (w *Window) groupMenu(group model.Group) []ui.MenuItem {
	i := slices.IndexFunc(w.state.Groups, func(g model.Group) bool { return g.ID == group.ID })
	var items []ui.MenuItem
	if i >= 0 {
		items = append(items, ui.MenuItem{Key: "rename", Label: i18n.Text("sidebar.renameGroup"), Icon: lucide.Pencil})
	}
	items = append(items,
		ui.MenuItem{Key: "create", Label: i18n.Text("sidebar.newSessionInThisGroup"), Icon: lucide.Plus},
		ui.MenuItem{Divider: true},
		ui.MenuItem{Key: "collapseAll", Label: i18n.Text("sidebar.collapseAll"), Icon: lucide.ChevronsUp},
		ui.MenuItem{Key: "expandAll", Label: i18n.Text("sidebar.expandAll"), Icon: lucide.ChevronsDown})
	if i > 0 {
		items = append(items, ui.MenuItem{Key: "up", Label: i18n.Text("sidebar.moveUp"), Icon: lucide.ArrowUp})
	}
	if i >= 0 && i+1 < len(w.state.Groups) {
		items = append(items, ui.MenuItem{Key: "down", Label: i18n.Text("sidebar.moveDown"), Icon: lucide.ArrowDown})
	}
	if i >= 0 {
		items = append(items, ui.MenuItem{Divider: true},
			ui.MenuItem{Key: "delete", Label: i18n.Text("sidebar.deleteGroup"), Icon: lucide.Trash2, Danger: true})
	}
	return items
}

func (w *Window) createInGroup(group model.Group) {
	dir := group.Key
	if !filepath.IsAbs(dir) {
		dir = w.defaultDirectory()
	}
	w.call(ipc.Control{Op: "create", GroupID: group.ID, Dir: dir, Command: model.Command{Kind: model.Shell}}, func(r ipc.Result) {
		w.showSession(r.SessionID)
		w.showPane(r.PaneID)
	})
}

func (w *Window) groupAction(group model.Group, key string) {
	req := ipc.Control{GroupID: group.ID}
	switch key {
	case "rename":
		w.groupRenameID, w.groupName, w.groupNameFocus = group.ID, group.Name, true
	case "create":
		w.createInGroup(group)
	case "fold":
		req.Op = "toggleGroup"
		w.call(req, nil)
	case "collapseAll", "expandAll":
		expanded := key == "expandAll"
		apply := func(ipc.Result) {
			if w.expanded == nil {
				w.expanded = make(map[string]bool)
			}
			for _, session := range w.state.Sessions {
				if session.GroupID == group.ID || session.GroupID == "" && group.ID == model.Ungrouped {
					w.expanded[session.ID] = expanded
				}
			}
			w.persistSidebar()
		}
		if expanded && group.Collapsed {
			req.Op = "toggleGroup"
			w.call(req, apply)
		} else {
			apply(ipc.Result{})
		}
	case "up", "down":
		i := slices.IndexFunc(w.state.Groups, func(g model.Group) bool { return g.ID == group.ID })
		if key == "up" {
			i--
		} else {
			i++
		}
		if i >= 0 && i < len(w.state.Groups) {
			req.Op, req.NodeID = "moveGroup", w.state.Groups[i].ID
			w.call(req, nil)
		}
	case "delete":
		w.groupDeleteID, w.groupDeleteOpen = group.ID, true
	}
}

func (w *Window) sidebarGroup(c *ui.Context, group model.Group, total, unread int) {
	id := group.ID
	title := group.Name
	glyph := lucide.Folder
	if group.Auto {
		glyph = lucide.FolderGit2
	}
	if group.Auto && title == "~" {
		title = i18n.Text("sidebar.home")
		glyph = lucide.House
	}
	ui.Key(c, id, func() {
		var header *ui.Box
		header = ui.Row(c, func() {
			if w.groupRenameID == id {
				field := ui.Input(c, &w.groupName).A11yLabel(i18n.Text("sidebar.groupName")).Layout(layout.Grow(1), layout.MinW(0))
				if w.groupNameFocus {
					field.Focus()
					w.groupNameFocus = false
				}
				if field.Submitted() && strings.TrimSpace(w.groupName) != "" {
					w.call(ipc.Control{Op: "renameGroup", GroupID: id, Name: w.groupName}, func(ipc.Result) { w.groupRenameID = "" })
				}
				for _, key := range c.KeysFor(field.ID()) {
					if key.Down && key.Key == input.KeyEscape {
						w.groupRenameID = ""
					}
				}
			} else {
				if id != model.Ungrouped {
					disclosure := lucide.ChevronDown
					if group.Collapsed {
						disclosure = lucide.ChevronRight
					}
					ui.Icon(c, disclosure).Size(10).Color(c.Theme.TextSecondary)
				}
				ui.Icon(c, glyph).Size(13).Color(c.Theme.TextSecondary)
				ui.Text(c, title).Size(12).Weight(text.Semibold).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
				ui.Text(c, fmt.Sprint(total)).Size(10).Secondary()
				if unread != 0 {
					ui.Text(c, fmt.Sprintf("• %d", unread)).Size(10).Color(c.Theme.Error.Base)
				}
			}
			toolButton(c, lucide.Plus, i18n.Text("sidebar.newSessionInGroup", "name", title), w.client == nil, func() { w.createInGroup(group) })
		}, layout.H(sidebarGroupHeight), layout.PadVH(0, 8), layout.Gap(5), layout.Middle()).
			Semantics(a11y.RoleButton, i18n.Text("sidebar.namedGroup", "name", title))
		header.A11y(func(n *a11y.Node) {
			n.Description = i18n.Text("sidebar.groupDescription",
				"sessions", i18n.Count("sidebar.sessionCount", total), "unread", i18n.Count("sidebar.unreadCount", unread))
		})
		if id != model.Ungrouped {
			header.A11yState(a11y.Expandable)
			if !group.Collapsed {
				header.A11yState(a11y.Expanded)
			}
		}
		interaction := header.Focusable(input.CursorPointer)
		if interaction.Hovered {
			header.Bg(c.Theme.ItemHoverBg).Radius(c.Theme.RadiusSM)
		}
		w.trackSidebarDrag(c, header, interaction, sidebarDropTarget{id: id, group: id, kind: "group"})
		if interaction.Clicked && !w.sidebarDrag.moving && id != model.Ungrouped {
			w.groupAction(group, "fold")
		}
		w.sidebarContextFor(c, header.ID(), func() ([]ui.MenuItem, func(string)) {
			return w.groupMenu(group), func(key string) { w.groupAction(group, key) }
		})
	})
}

func (w *Window) trackSidebarDrag(c *ui.Context, row *ui.Box, interaction ui.Interaction, target sidebarDropTarget) {
	target.rect = row.Rect()
	w.sidebarTargets = append(w.sidebarTargets, target)
	pointer, _ := c.Pointer()
	if target.group != "attention" && target.id != model.Ungrouped {
		for _, event := range c.PointerEvents() {
			if event.Kind == input.Press && event.Button == input.ButtonLeft && target.rect.Contains(event.Pos) {
				// The group title and row content can take the hit on
				// behalf of the accessible row.
				w.sidebarDrag = sidebarDragState{id: target.id, kind: target.kind, start: event.Pos}
			}
		}
	}
	drag := &w.sidebarDrag
	if drag.id == target.id && drag.kind == target.kind {
		dy := pointer.Y - drag.start.Y
		if dy > ui.DragSlop || dy < -ui.DragSlop {
			drag.moving = true
		}
	}
	if drag.moving && target.group != "attention" && target.rect.Contains(pointer) {
		if drag.kind == "group" && target.kind == "group" || drag.kind == "session" {
			row.PaintOver(func(list *paint.List, rect geom.Rect) {
				list.Fill(geom.R(rect.X+7, rect.Y, rect.W-14, 2), geom.Rad(1), c.Theme.Primary.Base)
			})
		}
	}
}

func (w *Window) finishSidebarDrag(c *ui.Context) {
	for _, event := range c.PointerEvents() {
		if event.Kind == input.Cancel {
			w.sidebarDrag = sidebarDragState{}
			return
		}
		if event.Kind != input.Release || event.Button != input.ButtonLeft {
			continue
		}
		drag := w.sidebarDrag
		w.sidebarDrag = sidebarDragState{}
		dy := event.Pos.Y - drag.start.Y
		if drag.id == "" || !drag.moving && dy <= ui.DragSlop && dy >= -ui.DragSlop {
			return
		}
		for _, target := range w.sidebarTargets {
			if !target.rect.Contains(event.Pos) || target.group == "attention" || target.id == drag.id {
				continue
			}
			switch drag.kind {
			case "group":
				if target.kind == "group" && target.id != model.Ungrouped {
					w.call(ipc.Control{Op: "moveGroup", GroupID: drag.id, NodeID: target.id}, nil)
				}
			case "session":
				before := ""
				if target.kind == "session" {
					before = target.id
				}
				w.call(ipc.Control{Op: "moveSession", SessionID: drag.id, GroupID: target.group, NodeID: before}, nil)
			}
			return
		}
	}
}

func (w *Window) groupDialogs(c *ui.Context) {
	open := w.groupCreateOpen
	create := adaptiveModal(c, &w.groupCreateOpen, i18n.Text("sidebar.newGroup"), confirmWidth).
		OkText(i18n.Text("sidebar.create")).CancelText(i18n.Text("sidebar.cancel")).
		MaskClosable(!w.busy).Keyboard(!w.busy).Closable(!w.busy).ConfirmLoading(w.busy)
	scrollModalBody(c, create, true, func() {
		ui.Input(c, &w.groupCreateName).A11yLabel(i18n.Text("sidebar.newGroupName")).Disabled(w.busy)
	})
	w.groupCreateDismiss.finish(c, &w.groupCreateOpen, create.Cancelled(), w.groupCreateName != "")
	if open && !w.groupCreateOpen {
		w.groupCreateFor, w.groupCreateName = "", ""
	}
	if create.Ok() && !create.Cancelled() && strings.TrimSpace(w.groupCreateName) != "" {
		w.call(ipc.Control{Op: "createGroup", SessionID: w.groupCreateFor, Name: w.groupCreateName}, func(ipc.Result) {
			w.groupCreateOpen, w.groupCreateFor, w.groupCreateName = false, "", ""
		})
	}
	remove := adaptiveModal(c, &w.groupDeleteOpen, i18n.Text("sidebar.confirmDeleteGroup"), confirmWidth).OkText(i18n.Text("sidebar.delete")).CancelText(i18n.Text("sidebar.cancel"))
	scrollModalBody(c, remove, true, func() { ui.Text(c, i18n.Text("sidebar.deleteGroupDescription")) })
	if remove.Ok() {
		w.call(ipc.Control{Op: "deleteGroup", GroupID: w.groupDeleteID}, nil)
		w.groupDeleteOpen = false
	}
}
