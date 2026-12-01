package window

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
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

func (w *Window) gitDiscoveryPanel(c *ui.Context) {
	g := &w.inspection.git
	ui.Column(c, func() {
		ui.Row(c, func() {
			ui.Text(c, "发现的仓库")
			ui.Input(c, &g.discoveryFilter).Placeholder("按路径或分支过滤").A11yLabel("过滤仓库")
		}, layout.Middle(), layout.Gap(10))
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
			inspectionEmpty(c, "三级目录内没有发现 Git 仓库")
		}
		filter := strings.ToLower(strings.TrimSpace(g.discoveryFilter))
		ui.Scroll(c, func() {
			for _, item := range g.discovery.Entries {
				relative := string(item.Path)
				if !strings.Contains(strings.ToLower(relative+" "+item.Branch), filter) {
					continue
				}
				ui.Key(c, relative, func() {
					w.discoveredRepositoryRow(c, item)
				})
			}
		}, layout.Fill())
	}, layout.Fill(), layout.Pad(12), layout.Gap(8))
}

func (w *Window) discoveredRepositoryRow(c *ui.Context, item ipc.GitRepositoryEntry) {
	relative := string(item.Path)
	kind := map[string]string{"repository": "仓库", "worktree": "工作树", "submodule": "子模块"}[item.Kind]
	g := &w.inspection.git
	ui.Row(c, func() {
		if item.Kind == "repository" {
			icon := lucide.ChevronRight
			if g.expandedRepository == relative {
				icon = lucide.ChevronDown
			}
			if ui.Button(c, "").Icon(icon).A11yLabel("工作树 · " + inspectLabel(relative)).Small().Text().Clicked() {
				w.toggleDiscoveredWorktrees(relative)
			}
		}
		button := ui.Button(c, inspectLabel(filepath.Base(relative))).Small().Text()
		if button.Clicked() {
			w.openInspectionTab(model.GitTab, item.Path)
		}
		if point, ok := c.ContextMenuFor(button.ID()); ok {
			ui.ContextMenuAt(c, button.ID(), point, []ui.MenuItem{
				{Key: "terminal", Label: "在新终端标签页中打开"},
				{Key: "files", Label: "在文件标签页中打开"},
				{Key: "copy", Label: "复制路径"},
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
		ui.Text(c, inspectLabel(relative)).Secondary().Ellipsis().Layout(layout.Fill())
		ui.Tag(c, kind).Color("outline")
		ui.Text(c, item.Branch).Secondary()
		ui.Text(c, fmt.Sprintf("%d 项改动", item.Changes)).Secondary()
	}, layout.Gap(8), layout.Middle())
	if g.expandedRepository == relative {
		entries, loaded := g.discoveredWorktrees[relative]
		ui.Column(c, func() {
			if !loaded {
				inspectionEmpty(c, "正在读取工作树…")
			} else if len(entries) == 0 {
				inspectionEmpty(c, "扫描范围内没有其他工作树")
			}
			for _, entry := range entries {
				ui.Key(c, string(entry.Path), func() { w.discoveredRepositoryRow(c, entry) })
			}
		}, layout.PadVH(2, 20), layout.Gap(2))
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
	choice := ui.Dropdown(c, items).Trigger(ui.TriggerClick).Body(func() {
		ui.Button(c, "其他工作树").Small()
	}).Clicked()
	if choice != "" {
		w.requestInspection("tabs:worktree", ipc.Control{Op: "openGitWorktree", TabKind: model.GitTab, Inspect: ipc.InspectionRequest{Path: []byte(choice)}}, func(reply inspectionReply) {
			if reply.err != nil {
				w.problem = reply.err.Error()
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
