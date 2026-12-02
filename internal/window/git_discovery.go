package window

import (
	"bytes"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

func (w *Window) requestGitDiscovery() {
	g := &w.inspection.git
	if w.client == nil || w.client.Welcome.Capabilities&ipc.GitDiscoveryV1 == 0 {
		return
	}
	g.discoveryLoading = true
	g.discovery = &ipc.GitDiscovery{}
	w.requestInspection("git:discovery", w.gitControl("discoverGit", ipc.InspectionRequest{}), func(reply inspectionReply) {
		g.discoveryLoading = false
		if reply.err != nil {
			g.discoveryError = reply.err.Error()
			return
		}
		g.discoveryError = ""
		g.discovery = reply.data.Repositories
	})
}

type discoveredRepository struct {
	entry    ipc.GitRepositoryEntry
	children []ipc.GitRepositoryEntry
}

func groupGitRepositories(entries []ipc.GitRepositoryEntry) []discoveredRepository {
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, func(a, b ipc.GitRepositoryEntry) int { return bytes.Compare(a.Path, b.Path) })
	parents := make(map[string][]ipc.GitRepositoryEntry)
	roots := make(map[string]bool)
	for _, item := range sorted {
		roots[string(item.Path)] = item.Kind == "repository"
	}
	var rows []discoveredRepository
	for _, item := range sorted {
		parent := string(item.Parent)
		if parent == "" && item.Kind == "submodule" {
			for dir := path.Dir(string(item.Path)); dir != "."; dir = path.Dir(dir) {
				if roots[dir] {
					parent = dir
					break
				}
			}
		}
		if item.Kind != "repository" && roots[parent] {
			parents[parent] = append(parents[parent], item)
		} else {
			rows = append(rows, discoveredRepository{entry: item})
		}
	}
	for i := range rows {
		rows[i].children = parents[string(rows[i].entry.Path)]
	}
	return rows
}

func (w *Window) gitDiscoveryPanel(c *ui.Context) {
	g := &w.inspection.git
	ui.Column(c, func() {
		ui.Row(c, func() {
			ui.Text(c, "发现的仓库").Weight(text.Medium)
			ui.Input(c, &g.discoveryFilter).Placeholder("搜索仓库或分支").A11yLabel("过滤仓库").Layout(layout.Grow(1), layout.MaxW(280))
		}, layout.Middle(), layout.Gap(12), layout.PadVH(4, 12))
		if g.discoveryLoading {
			inspectionEmpty(c, "扫描中…")
		}
		if g.discoveryError != "" {
			inspectionEmpty(c, g.discoveryError)
		}
		if g.discovery == nil {
			return
		}
		if g.discovery.Limited {
			inspectionEmpty(c, "已达到扫描上限")
		}
		if !g.discoveryLoading && len(g.discovery.Entries) == 0 {
			ui.Column(c, func() {
				ui.Text(c, "三级目录内没有发现 Git 仓库").Secondary()
				if ui.Button(c, "刷新").Icon(lucide.RefreshCw).Small().Text().Clicked() {
					w.requestGitDiscovery()
				}
			}, layout.Center(), layout.Fill(), layout.Gap(6))
			return
		}
		filter := strings.ToLower(strings.TrimSpace(g.discoveryFilter))
		match := func(item ipc.GitRepositoryEntry) bool {
			return strings.Contains(strings.ToLower(string(item.Path)+" "+item.Branch), filter)
		}
		ui.Scroll(c, func() {
			for _, group := range groupGitRepositories(g.discovery.Entries) {
				if !match(group.entry) && !slices.ContainsFunc(group.children, match) {
					continue
				}
				name := string(group.entry.Path)
				ui.Key(c, name, func() {
					w.discoveredRepositoryRow(c, group.entry, false)
					if g.expandedRepository != name && filter == "" {
						return
					}
					children := slices.Clone(group.children)
					for _, item := range g.discoveredWorktrees[name] {
						if !slices.ContainsFunc(children, func(known ipc.GitRepositoryEntry) bool { return bytes.Equal(item.Path, known.Path) }) {
							children = append(children, item)
						}
					}
					slices.SortFunc(children, func(a, b ipc.GitRepositoryEntry) int { return bytes.Compare(a.Path, b.Path) })
					_, loaded := g.discoveredWorktrees[name]
					if len(children) == 0 && filter == "" {
						if !loaded {
							inspectionEmpty(c, "正在读取工作树…")
						} else {
							inspectionEmpty(c, "没有其他工作树")
						}
					}
					for _, item := range children {
						if filter == "" || match(group.entry) || match(item) {
							ui.Key(c, string(item.Path), func() { w.discoveredRepositoryRow(c, item, true) })
						}
					}
				})
			}
		}, layout.Fill(), layout.PadVH(2, 8))
	}, layout.Fill(), layout.Gap(6))
}

func (w *Window) discoveredRepositoryRow(c *ui.Context, item ipc.GitRepositoryEntry, child bool) {
	relative := string(item.Path)
	kind := map[string]string{"repository": "仓库", "worktree": "工作树", "submodule": "子模块"}[item.Kind]
	row := ui.Div(c, layout.Dir(layout.Row), layout.Fill(), layout.H(32), layout.Middle(), layout.PadVH(0, 5), layout.Gap(8)).
		Radius(c.Theme.RadiusSM).Semantics(a11y.RoleButton, inspectLabel(relative))
	action := row.Focusable(input.CursorPointer)
	if action.Hovered {
		row.Bg(c.Theme.ItemHoverBg)
	}
	if action.FocusVisible {
		row.Border(1, c.Theme.FocusRing)
	}
	row.Body(func() {
		if item.Kind == "repository" {
			icon := lucide.ChevronRight
			if w.inspection.git.expandedRepository == relative {
				icon = lucide.ChevronDown
			}
			if ui.Button(c, "").Icon(icon).A11yLabel("工作树 · " + inspectLabel(relative)).Small().Text().Layout(layout.W(24)).Clicked() {
				w.toggleDiscoveredWorktrees(relative)
			}
		} else if child {
			ui.Div(c, layout.W(42))
		} else {
			ui.Div(c, layout.W(24))
		}
		ui.Icon(c, lucide.GitBranch).Size(16)
		ui.Text(c, inspectLabel(filepath.Base(relative))).Weight(text.Medium).NoWrap().Ellipsis().Layout(layout.MaxW(160))
		ui.Text(c, inspectLabel(relative)).Secondary().NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		ui.Row(c, func() { ui.Tag(c, kind).Color("outline") }, layout.W(64), layout.Shrink(0))
		ui.Text(c, item.Branch).Secondary().NoWrap().Ellipsis().Layout(layout.W(114), layout.Shrink(0))
		count := ui.Text(c, fmt.Sprintf("%d 项改动", item.Changes)).NoWrap().Layout(layout.W(72), layout.Shrink(0))
		if item.Changes == 0 {
			count.Secondary()
		}
	})
	if action.Clicked {
		w.openInspectionTab(model.GitTab, item.Path)
	}
	if point, ok := itemContextPoint(c, row, c.KeysFor(row.ID())); ok {
		contextMenuAt(c, row.ID(), point, []ui.MenuItem{
			{Key: "terminal", Label: "在新终端标签页中打开", Icon: lucide.Terminal},
			{Key: "files", Label: "在文件标签页中打开", Icon: lucide.Folder},
			{Key: "copy", Label: "复制路径", Icon: lucide.Copy},
		}, func(action string) {
			switch action {
			case "terminal":
				w.fileContextAction("terminal-tab", relative, &gitSelection{Path: item.Path})
			case "files":
				w.openInspectionTab(model.FilesTab, item.Path)
			case "copy":
				w.fileContextAction("copy", relative, &gitSelection{Path: item.Path})
			}
		})
	}
}

func (w *Window) toggleDiscoveredWorktrees(relative string) {
	g := &w.inspection.git
	if g.expandedRepository == relative {
		g.expandedRepository = ""
		return
	}
	g.expandedRepository = relative
	if g.discoveredWorktrees == nil {
		g.discoveredWorktrees = make(map[string][]ipc.GitRepositoryEntry)
	}
	w.requestInspection("git:discovery:worktrees:"+relative, w.gitControl("gitWorktrees", ipc.InspectionRequest{Path: []byte(relative)}), func(reply inspectionReply) {
		g.discoveredWorktrees[relative] = nil
		if reply.err != nil {
			g.discoveryError = reply.err.Error()
			return
		}
		if reply.data.Repositories != nil {
			g.discoveredWorktrees[relative] = slices.DeleteFunc(reply.data.Repositories.Entries, func(entry ipc.GitRepositoryEntry) bool {
				return string(entry.Path) == relative
			})
		}
	})
}

func (w *Window) loadGitWorktrees() {
	g := &w.inspection.git
	w.requestInspection("git:worktrees", w.gitControl("gitWorktrees", ipc.InspectionRequest{}), func(reply inspectionReply) {
		if reply.err == nil && reply.data.Repositories != nil {
			g.worktrees = reply.data.Repositories.Entries
		}
	})
}

func (w *Window) worktreeMenu(c *ui.Context) {
	g := &w.inspection.git
	var items []ui.MenuItem
	for _, item := range g.worktrees {
		path := string(item.Path)
		if path != g.directory {
			items = append(items, ui.MenuItem{Key: path, Label: inspectLabel(filepath.Base(path)) + " · " + item.Branch})
		}
	}
	if len(items) == 0 {
		return
	}
	choice := dismissibleDropdown(c, ui.Dropdown(c, items).Trigger(ui.TriggerClick), func() {
		ui.Button(c, "其他工作树").Small()
	}).Clicked()
	if choice != "" {
		w.requestInspection("tabs:worktree", ipc.Control{Op: "openGitWorktree", TabKind: model.GitTab, Inspect: ipc.InspectionRequest{Path: []byte(choice)}}, func(reply inspectionReply) {
			if reply.err != nil {
				w.reportProblem(reply.err.Error())
				return
			}
			if reply.state != nil {
				w.update(*reply.state)
			}
			w.activateTabLocally(reply.tabID)
		})
	}
}

func (w *Window) addDiscoveredRepository(entry ipc.GitRepositoryEntry) {
	g := &w.inspection.git
	if g.discovery == nil {
		g.discovery = &ipc.GitDiscovery{}
	}
	g.discovery.Entries = append(g.discovery.Entries, entry)
	slices.SortFunc(g.discovery.Entries, func(a, b ipc.GitRepositoryEntry) int { return bytes.Compare(a.Path, b.Path) })
}
