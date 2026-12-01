package window

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/editor"
	"github.com/tangoui/tango/ui/editor/diffview"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

type gitInspection struct {
	discovery                       *ipc.GitDiscovery
	discoveryFilter, discoveryError string
	discoveryLoading                bool
	worktrees                       []ipc.GitRepositoryEntry
	discoveredWorktrees             map[string][]ipc.GitRepositoryEntry
	expandedRepository              string

	directory                                     string
	root                                          ipc.InspectionRoot
	status                                        *ipc.GitStatus
	statusError, logError, commitError, diffError string
	count                                         int
	commits                                       []ipc.GitCommit
	changes                                       []ipc.GitChange
	diff                                          *ipc.GitDiff
	inline                                        *diffview.State
	patch                                         *editor.State
	hunks                                         []gitHunk
	hunkIndex                                     int
}

type gitTabSummary struct {
	directory, branch string
	count             int
}

func (w *Window) refreshGitTabs(session *model.Session, refresh bool) {
	if session == nil {
		return
	}
	for _, tab := range session.Tabs {
		if tab.Kind != model.GitTab || tab.ID == w.view.tab {
			continue
		}
		key := "git:summary:" + tab.ID
		if !refresh && (w.gitSummaries[tab.ID].directory == tab.Directory || w.inspection.requests[key] != nil) {
			continue
		}
		w.requestInspection(key, ipc.Control{Op: "gitStatus", TabID: tab.ID}, func(reply inspectionReply) {
			var status *ipc.GitStatus
			if reply.err == nil {
				status = reply.data.Status
			}
			w.rememberGitSummary(tab.ID, tab.Directory, status)
		})
	}
}

func (w *Window) rememberGitSummary(tabID, directory string, status *ipc.GitStatus) {
	if w.gitSummaries == nil {
		w.gitSummaries = make(map[string]gitTabSummary)
	}
	summary := gitTabSummary{directory: directory}
	if status != nil {
		summary.branch, summary.count = status.Branch, gitChangeCount(status)
		if status.Detached {
			summary.branch = "分离 HEAD"
		}
	}
	w.gitSummaries[tabID] = summary
}

func (w *Window) gitControl(op string, request ipc.InspectionRequest) ipc.Control {
	g := &w.inspection.git
	if op != "gitStatus" {
		request.Root = g.root.Path
	}
	return ipc.Control{Op: op, Inspect: request}
}

type gitHunk struct {
	title              string
	newLine, patchLine int
}

func gitChangeCount(status *ipc.GitStatus) int {
	if status == nil {
		return 0
	}
	paths := make(map[string]struct{}, len(status.Changes))
	for _, change := range status.Changes {
		paths[string(change.Path)] = struct{}{}
	}
	return len(paths)
}

func gitHunks(patch []byte) []gitHunk {
	var result []gitHunk
	i := 0
	for line := range bytes.SplitSeq(patch, []byte{'\n'}) {
		if bytes.HasPrefix(line, []byte("@@ -")) {
			oldRange, right, ok := bytes.Cut(line, []byte(" +"))
			field, _, rightOK := bytes.Cut(right, []byte(" @@"))
			if ok && rightOK && len(oldRange) > 4 {
				number, _, _ := bytes.Cut(field, []byte{','})
				if n, err := strconv.Atoi(string(number)); err == nil {
					result = append(result, gitHunk{title: string(line), newLine: n, patchLine: i})
				}
			}
		}
		i++
	}
	return result
}

func (g *gitInspection) closeDiff() {
	if g.inline != nil {
		g.inline.Close()
		g.inline = nil
	}
	if g.patch != nil {
		g.patch.Close()
		g.patch = nil
	}
	g.diff, g.hunks, g.hunkIndex = nil, nil, 0
}

func (w *Window) refreshGit(history bool) {
	v := &w.inspection
	if w.client == nil || w.client.Welcome.Capabilities&ipc.GitV1 == 0 {
		return
	}
	g := &v.git
	tabID := v.tab
	w.requestInspection("git:status", w.gitControl("gitStatus", ipc.InspectionRequest{}), func(reply inspectionReply) {
		g.statusError = ""
		if reply.err != nil {
			g.statusError = reply.err.Error()
			return
		}
		g.status = reply.data.Status
		g.root = reply.data.Root
		g.count = gitChangeCount(g.status)
		if g.status != nil {
			if !g.status.Repository && v.page == gitPage {
				w.requestGitDiscovery()
			} else if history && v.page == gitPage && !w.isRemoteInspectionTab() {
				w.loadGitWorktrees()
			}
		}
		w.rememberGitSummary(tabID, g.directory, g.status)
		if g.status != nil && g.status.Repository {
			if w.branches == nil {
				w.branches = make(map[string]string)
			}
			w.branches[v.session] = g.status.Branch
		} else {
			delete(w.branches, v.session)
		}
	})
	if v.page != gitPage && !history {
		return
	}
	w.requestInspection("git:log", w.gitControl("gitLog", ipc.InspectionRequest{}), func(reply inspectionReply) {
		g.logError = ""
		if reply.err != nil {
			g.logError = reply.err.Error()
			return
		}
		g.commits = reply.data.Commits
	})
	sel := w.inspectionPreference().Git
	if sel.Commit != "" {
		w.loadCommit(sel.Commit)
	}
	if len(sel.Path) != 0 {
		w.loadDiff(sel)
	}
}

func (w *Window) loadCommit(id string) {
	g := &w.inspection.git
	g.commitError = ""
	w.requestInspection("git:commit", w.gitControl("gitCommitFiles", ipc.InspectionRequest{Commit: id}), func(reply inspectionReply) {
		if reply.err != nil {
			g.commitError = reply.err.Error()
			return
		}
		g.changes = reply.data.Changes
	})
}

func (w *Window) loadDiff(sel gitSelection) {
	g := &w.inspection.git
	g.diffError = ""
	w.requestInspection("git:diff", w.gitControl("gitDiff", ipc.InspectionRequest{
		Diff: sel.Kind, Commit: sel.Commit, Path: sel.Path, Previous: sel.Previous,
	}), func(reply inspectionReply) {
		if reply.err != nil {
			g.closeDiff()
			g.diffError = reply.err.Error()
			return
		}
		next := reply.data.Diff
		if g.diff != nil && next != nil && g.diff.Binary == next.Binary && g.diff.Truncated == next.Truncated &&
			bytes.Equal(g.diff.Patch, next.Patch) && bytes.Equal(g.diff.Before, next.Before) && bytes.Equal(g.diff.After, next.After) {
			return
		}
		g.closeDiff()
		g.diff = next
		if next != nil {
			g.hunks = gitHunks(next.Patch)
		}
	})
}

func (w *Window) selectGit(sel gitSelection) {
	pref := w.inspectionPreference()
	g := &w.inspection.git
	if sel.Commit != pref.Git.Commit {
		w.inspection.cancelCalls("git:commit")
		g.changes, g.commitError = nil, ""
		if sel.Commit != "" {
			w.loadCommit(sel.Commit)
		}
	}
	g.closeDiff()
	g.diffError = ""
	pref.Git = sel
	w.saveInspectionPreference(pref)
	w.inspection.cancelCalls("git:diff")
	if len(sel.Path) > 0 {
		w.loadDiff(sel)
	}
	w.invalidate()
}

func (w *Window) gitPage(c *ui.Context) {
	g := &w.inspection.git
	ui.Row(c, func() {
		label := inspectLabel(homePath(w.home, g.directory))
		ui.Tooltip(c, label, func() {
			ui.Text(c, label).Size(c.Theme.FontSizeSM).Secondary().NoWrap().Ellipsis().Layout(layout.Fill(), layout.MinW(0))
		})
		if s := g.status; s != nil && s.Repository {
			label := s.Branch
			if s.Detached {
				label = "分离 HEAD"
				if len(s.Head) >= 8 {
					label += " · " + s.Head[:8]
				}
			}
			ui.Text(c, "⎇ "+label).Size(c.Theme.FontSizeSM).Secondary().Ellipsis().Layout(layout.MinW(0))
			if s.Upstream != "" {
				ui.Text(c, fmt.Sprintf("%s  ↑%d ↓%d", s.Upstream, s.Ahead, s.Behind)).Size(c.Theme.FontSizeSM).Secondary().Ellipsis()
			}
		}
		w.worktreeMenu(c)
		if ui.Button(c, "刷新").Small().A11yLabel("刷新 Git").Clicked() {
			w.refreshGit(true)
		}
	}, layout.PadVH(4, 10), layout.Gap(8), layout.Middle()).Bg(c.Theme.BgContainer)
	switch {
	case g.statusError != "":
		gitEmpty(c, g.statusError)
	case g.status == nil:
		gitEmpty(c, "正在读取 Git 状态…")
	case !g.status.Repository:
		if w.client != nil && w.client.Welcome.Capabilities&ipc.GitDiscoveryV1 != 0 {
			w.gitDiscoveryPanel(c)
		} else {
			gitEmpty(c, "该目录不在 Git 工作树内")
		}
	default:
		w.inspectionSplit(c, func() { w.gitList(c) }, func() { w.gitDiff(c) })
	}
}

func gitEmpty(c *ui.Context, label string) {
	ui.Column(c, func() { inspectionEmpty(c, label) }, layout.Fill(), layout.Center(), layout.MinH(0))
}

type gitListRow struct {
	title, detail, code string
	selection           gitSelection
	commit              bool
}

func (g *gitInspection) rows(selected gitSelection) []gitListRow {
	rows := make([]gitListRow, 0, len(g.status.Changes)+len(g.commits)+len(g.changes)+6)
	for _, kind := range []ipc.DiffKind{ipc.WorktreeDiff, ipc.StagedDiff} {
		heading := len(rows)
		label := "工作区改动"
		if kind == ipc.StagedDiff {
			label = "已暂存"
		}
		rows = append(rows, gitListRow{})
		for _, change := range g.status.Changes {
			code := change.Worktree
			if kind == ipc.StagedDiff {
				code = change.Index
				if code == "U" {
					continue
				}
			}
			if code == "" {
				continue
			}
			diffKind := kind
			if code == "?" {
				diffKind = ipc.UntrackedDiff
			}
			rows = append(rows, makeGitFileRow(change, code, diffKind, ""))
		}
		rows[heading].title = fmt.Sprintf("%s · %d", label, len(rows)-heading-1)
	}
	rows = append(rows, gitListRow{title: "最近提交"})
	if g.logError != "" {
		rows = append(rows, gitListRow{detail: g.logError})
	} else if len(g.commits) == 0 {
		rows = append(rows, gitListRow{detail: "无提交"})
	}
	for _, commit := range g.commits {
		label := commit.Subject
		if label == "" {
			label = "无提交说明"
		}
		rows = append(rows, gitListRow{title: label, detail: commit.ID[:min(8, len(commit.ID))], commit: true,
			selection: gitSelection{Kind: ipc.CommitDiff, Commit: commit.ID}})
		if selected.Commit != commit.ID {
			continue
		}
		if g.commitError != "" {
			rows = append(rows, gitListRow{detail: g.commitError})
		}
		for _, change := range g.changes {
			rows = append(rows, makeGitFileRow(change, change.Index, ipc.CommitDiff, commit.ID))
		}
	}
	return rows
}

func makeGitFileRow(change ipc.GitChange, code string, kind ipc.DiffKind, commit string) gitListRow {
	name := inspectLabel(string(change.Path))
	if len(change.Previous) != 0 {
		name = inspectLabel(string(change.Previous)) + " → " + name
	}
	previous := change.Previous
	if kind == ipc.WorktreeDiff && change.Worktree != "R" && change.Worktree != "C" {
		previous = nil
	}
	return gitListRow{title: name, code: code, selection: gitSelection{
		Kind: kind, Path: change.Path, Previous: previous, Commit: commit,
	}}
}

func gitStatusColor(th *theme.Theme, code string) theme.Color {
	switch code {
	case "A", "?":
		return th.Success.Text
	case "D", "U":
		return th.Error.Text
	case "R", "C":
		return th.Primary.Text
	default:
		return th.Warning.Text
	}
}

func (w *Window) gitList(c *ui.Context) {
	g := &w.inspection.git
	pref := w.inspectionPreference()
	rows := g.rows(pref.Git)
	ui.Column(c, func() {
		ui.VirtualList(c, len(rows), 28, func(i int) {
			row := rows[i]
			if row.selection.Kind == "" {
				if row.title != "" {
					ui.Text(c, row.title).Size(c.Theme.FontSizeSM).Weight(text.Medium).Secondary().Ellipsis()
				} else {
					ui.Text(c, row.detail).Size(c.Theme.FontSizeSM).Secondary().Ellipsis()
				}
				return
			}
			ui.Row(c, func() {
				if row.code != "" {
					ui.Text(c, row.code).Size(c.Theme.FontSizeSM).Color(gitStatusColor(c.Theme, row.code)).Layout(layout.W(19))
				}
				if row.commit {
					ui.Text(c, row.detail).Size(c.Theme.FontSizeSM).Secondary().NoWrap().Layout(layout.W(66))
				}
				b := ui.Div(c, layout.Dir(layout.Row), layout.Middle(), layout.PadVH(0, 6), layout.Grow(1), layout.MinW(0), layout.H(25)).
					Radius(c.Theme.RadiusSM)
				label := row.title
				if row.code != "" {
					label = string(row.selection.Kind) + " " + row.code + " " + label
				}
				b.Semantics(a11y.RoleButton, label)
				b.Body(func() { ui.Text(c, row.title).NoWrap().Ellipsis().Layout(layout.MinW(0)) })
				action := b.Focusable(input.CursorPointer)
				if !row.commit {
					w.gitContextMenu(c, b, row.selection)
				}
				if row.selection.Kind == pref.Git.Kind && row.selection.Commit == pref.Git.Commit && bytes.Equal(row.selection.Path, pref.Git.Path) {
					b.Bg(c.Theme.ItemSelectedBg).A11yState(a11y.Selected)
				} else if action.Hovered {
					b.Bg(c.Theme.ItemHoverBg)
				}
				if action.FocusVisible {
					b.Border(1, c.Theme.FocusRing)
				}
				if action.Clicked {
					if row.commit && pref.Git.Commit == row.selection.Commit && len(pref.Git.Path) == 0 {
						w.selectGit(gitSelection{})
					} else {
						w.selectGit(row.selection)
					}
				}
			}, layout.Fill(), layout.MinW(0), layout.Middle())
		}, layout.Fill(), layout.MinH(0)).A11yLabel("Git 文件和提交")
	}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.Pad(8)).Bg(c.Theme.BgContainer)
}

func (w *Window) gitDiff(c *ui.Context) {
	g := &w.inspection.git
	sel := w.inspectionPreference().Git
	ui.Column(c, func() {
		switch {
		case g.diffError != "":
			inspectionEmpty(c, g.diffError)
		case g.diff == nil && w.inspection.requests["git:diff"] != nil:
			inspectionEmpty(c, "正在读取差异…")
		case g.diff == nil && sel.Commit != "":
			inspectionEmpty(c, "选择此提交中的文件查看差异")
		case g.diff == nil:
			inspectionEmpty(c, "选择文件查看差异")
		default:
			w.showGitDiff(c, sel, g)
		}
	}, layout.Fill(), layout.MinW(0), layout.MinH(0), layout.Pad(10), layout.Gap(6)).Bg(c.Theme.BgContainer)
}

func (w *Window) showGitDiff(c *ui.Context, sel gitSelection, g *gitInspection) {
	data := g.diff
	name := inspectLabel(string(sel.Path))
	ui.Text(c, name).Weight(text.Medium).NoWrap().Ellipsis()
	if data.Truncated {
		ui.Text(c, "差异超出预览上限，已截断").Size(c.Theme.FontSizeSM).Secondary()
	}
	if data.Binary {
		ui.Text(c, "二进制差异").Size(c.Theme.FontSizeSM).Secondary()
	}
	if len(data.Patch) == 0 && bytes.Equal(data.Before, data.After) {
		inspectionEmpty(c, "无文本差异")
		return
	}
	th := inspectionEditorTheme(c)
	// An empty Tango document still has one line. Git's hunk already
	// contains exactly the inserted rows when the original has no text.
	addition := len(data.Before) == 0 && len(data.After) > 0 && len(g.hunks) == 1
	usePatch := addition || data.Binary || data.Truncated || (len(g.hunks) == 0 && len(data.Patch) > 0)
	patchStartLine := 0
	if addition {
		patchStartLine = g.hunks[0].patchLine + 1
	}
	if usePatch {
		if g.patch == nil {
			patch := string(data.Patch)
			if addition {
				_, body, _ := strings.Cut(patch, g.hunks[0].title+"\n")
				patch = strings.TrimSuffix(body, "\n")
			}
			g.patch = editor.NewState(patch, "file.diff", th)
			g.patch.Options.RenderLineHighlight = editor.RenderLineHighlightNone
		}
		g.patch.Theme = th
	} else {
		if g.inline == nil {
			left := editor.NewModel(name, string(data.Before), nil)
			right := editor.NewModel(name, string(data.After), nil)
			g.inline = diffview.New(left, right, th)
			g.inline.Options.Mode = diffview.Inline
			g.inline.Options.IgnoreTrimWhitespace = false
			g.inline.Options.HideUnchangedRegions.Enabled = true
			g.inline.Options.RenderMarginRevertIcon = false
			g.inline.Modified.Options.ReadOnly = true
			g.inline.Modified.Options.RenderLineHighlight = editor.RenderLineHighlightNone
		}
		g.inline.Original.Theme, g.inline.Modified.Theme = th, th
	}
	if len(g.hunks) != 0 {
		g.hunkBar(c, usePatch, patchStartLine)
	}
	if usePatch {
		editor.View(c, g.patch).ReadOnly(true).Layout(layout.Fill(), layout.MinH(0)).
			Box().Semantics(a11y.RoleTextbox, "Git 差异").A11yState(a11y.ReadOnly)
	} else {
		box := diffview.View(c, g.inline).Layout(layout.Fill(), layout.MinH(0)).Box().Semantics(a11y.RoleGroup, "Git 差异")
		if _, ready := g.inline.Result(); ready {
			box.A11yState(a11y.ReadOnly)
		} else {
			box.A11yState(a11y.Busy)
		}
	}
}

func (g *gitInspection) hunkBar(c *ui.Context, usePatch bool, patchStartLine int) {
	reveal := func() {
		hunk := g.hunks[g.hunkIndex]
		if usePatch {
			g.patch.RevealLine(max(0, hunk.patchLine-patchStartLine), editor.RevealTop)
		} else {
			g.inline.Modified.RevealLine(max(0, hunk.newLine-1), editor.RevealTop)
		}
	}
	ui.Row(c, func() {
		if ui.Button(c, "‹").Small().A11yLabel("上一处差异").Disabled(g.hunkIndex == 0).Clicked() {
			g.hunkIndex--
			reveal()
		}
		label := inspectLabel(strings.TrimSpace(g.hunks[g.hunkIndex].title))
		if ui.Button(c, label).Small().Text().Layout(layout.Grow(1), layout.MinW(0)).Clicked() {
			reveal()
		}
		if ui.Button(c, "›").Small().A11yLabel("下一处差异").Disabled(g.hunkIndex == len(g.hunks)-1).Clicked() {
			g.hunkIndex++
			reveal()
		}
	}, layout.Middle(), layout.Gap(4), layout.MinW(0)).Bg(c.Theme.BgLayout)
}
