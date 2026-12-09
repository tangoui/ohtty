package window

import (
	"bytes"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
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

const (
	gitDiscoveryPad          = 5
	gitDiscoveryGap          = 8
	gitDiscoveryToggleWidth  = 24
	gitDiscoveryChildInset   = 18
	gitDiscoveryFilterHeight = 28
)

func (w *Window) gitDiscoveryPanel(c *ui.Context) {
	g := &w.inspection.git
	ui.Column(c, func() {
		ui.Row(c, func() {
			ui.Text(c, i18n.Text("git.discovered")).Weight(text.Medium)
			// The filter matches the 28 pt rescan button and tab pills, so the
			// header stays one compact row.
			th := *c.Theme
			th.ControlHeightSM = gitDiscoveryFilterHeight
			ui.ConfigProvider(c).Theme(&th).Body(func() {
				ui.Input(c, &g.discoveryFilter).Prefix(lucide.Search).Size(ui.Small).Placeholder(i18n.Text("git.search")).
					A11yLabel(i18n.Text("git.filter")).Layout(layout.Grow(1), layout.MaxW(280))
			})
			ui.Div(c, layout.Grow(1))
			w.gitRescanButton(c)
		}, layout.Middle(), layout.Gap(12), layout.PadVH(4, 12))
		if g.discoveryLoading {
			gitDiscoveryNotice(c, lucide.LoaderCircle, i18n.Text("git.scanning"), c.Theme.TextSecondary)
		}
		if g.discoveryError != "" {
			gitDiscoveryNotice(c, lucide.CircleAlert, g.discoveryError, c.Theme.Error.Base)
		}
		if g.discovery == nil {
			return
		}
		if g.discovery.Limited {
			gitDiscoveryNotice(c, lucide.Info, i18n.Text("git.scanLimit"), c.Theme.TextSecondary)
		}
		if !g.discoveryLoading && len(g.discovery.Entries) == 0 {
			ui.Column(c, func() {
				ui.Text(c, i18n.Text("git.noneFound")).Secondary()
				if ui.Button(c, i18n.Text("git.reload")).Icon(lucide.RefreshCw).Small().Text().Clicked() {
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
						ui.Row(c, func() {
							label := i18n.Text("git.loadingWorktrees")
							if loaded {
								label = i18n.Text("git.noWorktrees")
							}
							ui.Text(c, label).Size(c.Theme.FontSizeSM).Secondary().Ellipsis()
						}, layout.H(30), layout.Shrink(0), layout.Middle(),
							layout.PadSE(0, gitDiscoveryPad+gitDiscoveryToggleWidth+gitDiscoveryGap+gitDiscoveryChildInset, gitDiscoveryPad))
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
	kind := map[string]string{"repository": i18n.Text("git.repository"), "worktree": i18n.Text("git.worktree"), "submodule": i18n.Text("git.submodule")}[item.Kind]
	row := ui.Div(c, layout.Dir(layout.Row), layout.Fill(), layout.H(32), layout.Shrink(0), layout.Middle(),
		layout.PadVH(0, gitDiscoveryPad), layout.Gap(gitDiscoveryGap)).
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
			if ui.Button(c, "").Icon(icon).A11yLabel(i18n.Text("git.worktreeLabel", "path", inspectLabel(relative))).Small().Text().Layout(layout.W(gitDiscoveryToggleWidth), layout.Shrink(0)).Clicked() {
				w.toggleDiscoveredWorktrees(relative)
			}
		} else {
			ui.Div(c, layout.W(gitDiscoveryToggleWidth), layout.Shrink(0))
		}
		ui.Row(c, func() {
			ui.Icon(c, lucide.GitBranch).Size(16)
			ui.Text(c, inspectLabel(filepath.Base(relative))).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		}, layout.W(166), layout.MinW(0), layout.Gap(gitDiscoveryGap), layout.Middle(),
			layout.PadSE(0, gitDiscoveryNameInset(child), 0))
		ui.Text(c, inspectLabel(relative)).Secondary().NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		ui.Row(c, func() { ui.Text(c, kind).Size(c.Theme.FontSizeSM).Secondary().NoWrap() }, layout.W(64), layout.Shrink(0))
		ui.Text(c, item.Branch).Secondary().NoWrap().Ellipsis().Layout(layout.W(114), layout.Shrink(0))
		count := ui.Text(c, i18n.Count("git.changedItems", item.Changes)).NoWrap().Ellipsis().Align(ui.AlignEnd).Layout(layout.W(78), layout.Shrink(0))
		if item.Changes == 0 {
			count.Secondary()
		}
	})
	if action.Clicked {
		w.openInspectionTab(model.GitTab, item.Path)
	}
	if point, ok := itemContextPoint(c, row, c.KeysFor(row.ID())); ok {
		contextMenuAt(c, row.ID(), point, []ui.MenuItem{
			{Key: "terminal", Label: i18n.Text("git.openTerminal"), Icon: lucide.Terminal},
			{Key: "files", Label: i18n.Text("git.openFiles"), Icon: lucide.Folder},
			{Key: "copy", Label: i18n.Text("git.copyPath"), Icon: lucide.Copy},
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

func gitDiscoveryNameInset(child bool) float32 {
	if child {
		return gitDiscoveryChildInset
	}
	return 0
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
		ui.Button(c, i18n.Text("git.otherWorktrees")).Small()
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

// gitDiscoveryNotice is a fixed-height status line between the search field
// and the repository list, aligned with the rows' toggle column.
func gitDiscoveryNotice(c *ui.Context, glyph *icon.Icon, label string, color theme.Color) {
	ui.Row(c, func() {
		ui.Icon(c, glyph).Size(14).Color(color)
		ui.Text(c, label).Size(c.Theme.FontSizeSM).Color(color).NoWrap().Ellipsis().Layout(layout.MinW(0))
	}, layout.H(28), layout.Shrink(0), layout.Middle(), layout.Gap(6), layout.PadVH(0, 12+gitDiscoveryPad))
}

// gitRescanButton sits at the end of the discovery header and spins while
// the scan runs.
func (w *Window) gitRescanButton(c *ui.Context) {
	g := &w.inspection.git
	label := i18n.Text("git.rescan")
	ui.Tooltip(c, label, func() {
		ui.Disabled(c, g.discoveryLoading, func() {
			if g.discoveryLoading {
				ui.Row(c, func() {
					ui.Icon(c, lucide.LoaderCircle).Size(16).Color(c.Theme.TextSecondary).Spin()
				}, layout.Size(28, 28), layout.Center()).Semantics(a11y.RoleButton, label)
				return
			}
			if ui.IconButton(c, lucide.RefreshCw, label).Size(28, 16).Clicked() {
				w.refreshGit(true)
			}
		})
	})
}
