package window

import (
	"bytes"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/editor"
	"github.com/tangoui/tango/ui/editor/diffview"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/paint"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

type gitInspection struct {
	workbench                       gitWorkbenchState
	watch                           gitWatchThrottle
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
	diffLines                                     int
	inline                                        *diffview.State
	patch                                         *editor.State
	hunks                                         []gitHunk
	hunkIndex                                     int
	parallel, ignoreWhitespace, allChanges        bool
	groups                                        map[string]bool
	focusRow                                      string
	historyPath                                   []byte
	historyHead                                   string
	historyMore                                   bool
	commit                                        *ipc.GitCommit
	allDiffs                                      map[string]*gitInspection
	allClosed                                     map[string]bool
}

type gitTabSummary struct {
	directory, branch string
	count             int
	detached          bool
}

func (s gitTabSummary) branchLabel() string {
	if s.detached {
		return i18n.Text("git.detached")
	}
	return s.branch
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
		summary.detached = status.Detached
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
	title                       string
	oldLine, newLine, patchLine int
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
				oldNumber, _, _ := bytes.Cut(oldRange[4:], []byte{','})
				if n, err := strconv.Atoi(string(number)); err == nil {
					old, _ := strconv.Atoi(string(oldNumber))
					result = append(result, gitHunk{title: string(line), oldLine: old, newLine: n, patchLine: i})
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

func (g *gitInspection) closeAllDiffs() {
	for _, diff := range g.allDiffs {
		diff.closeDiff()
	}
	g.allDiffs = nil
}

func (w *Window) refreshGit(history bool) {
	v := &w.inspection
	if w.client == nil || w.client.Welcome.Capabilities&ipc.GitV1 == 0 {
		return
	}
	v.git.watch.clearPending()
	w.requestInspection("git:status", w.gitControl("gitStatus", ipc.InspectionRequest{}), func(reply inspectionReply) {
		w.applyGitStatusReply(reply, true, history, nil)
	})
	if v.page != gitPage && !history {
		return
	}
	w.loadGitHistory(false)
	sel := w.inspectionPreference().Git
	if sel.Commit != "" {
		w.loadCommit(sel.Commit)
	}
	if len(sel.Path) != 0 {
		w.loadDiff(sel)
	}
}

func (w *Window) refreshGitStatus(changed map[string]bool) {
	w.requestInspection("git:status", w.gitControl("gitStatus", ipc.InspectionRequest{}), func(reply inspectionReply) {
		w.applyGitStatusReply(reply, false, false, changed)
	})
}

func (w *Window) applyGitStatusReply(reply inspectionReply, full, history bool, changed map[string]bool) {
	v := &w.inspection
	g := &v.git
	g.statusError = ""
	if reply.err != nil {
		g.statusError = reply.err.Error()
		return
	}
	g.status = reply.data.Status
	g.root = reply.data.Root
	g.workbench.mode = reply.data.GitWriteMode
	g.count = gitChangeCount(g.status)
	if full {
		w.inspection.cancelCalls("git:all:")
		g.closeAllDiffs()
		if g.status != nil && g.status.Repository && (history || w.gitDraft().generation.status == "") {
			w.checkGitMessageStatus()
		}
	} else {
		w.refreshChangedGitDiffs(changed)
	}
	if g.status != nil {
		if !g.status.Repository && v.page == gitPage {
			w.requestGitDiscovery()
		} else if history && v.page == gitPage && !w.isRemoteInspectionTab() {
			w.loadGitWorktrees()
		}
	}
	w.rememberGitSummary(v.tab, g.directory, g.status)
	if g.status != nil && g.status.Repository {
		if w.branches == nil {
			w.branches = make(map[string]string)
		}
		w.branches[v.session] = g.status.Branch
	} else {
		delete(w.branches, v.session)
	}
}

func (w *Window) refreshChangedGitDiffs(changed map[string]bool) {
	if len(changed) == 0 {
		return
	}
	sel := w.inspectionPreference().Git
	if sel.Commit == "" && (gitWatchedPathChanged(changed, string(sel.Path)) || gitWatchedPathChanged(changed, string(sel.Previous))) {
		w.loadDiff(sel)
	}
	g := &w.inspection.git
	for key, diff := range g.allDiffs {
		p := key[strings.LastIndexByte(key, 0)+1:]
		if gitWatchedPathChanged(changed, p) {
			w.inspection.cancelCalls("git:all:" + key)
			diff.closeDiff()
			delete(g.allDiffs, key)
		}
	}
}

func gitWatchedPathChanged(changed map[string]bool, name string) bool {
	for name != "" && name != "." {
		if changed[name] {
			return true
		}
		name = path.Dir(name)
	}
	return false
}

func (w *Window) loadGitHistory(appendPage bool) {
	g := &w.inspection.git
	request := ipc.InspectionRequest{Path: g.historyPath}
	if appendPage {
		request.Offset, request.HistoryHead = len(g.commits), g.historyHead
	}
	w.requestInspection("git:log", w.gitControl("gitLog", request), func(reply inspectionReply) {
		g.logError = ""
		if reply.err != nil {
			g.logError = reply.err.Error()
			return
		}
		if page := reply.data.History; page != nil {
			if appendPage && !page.Reset {
				g.commits = append(g.commits, page.Commits...)
			} else {
				g.commits = page.Commits
			}
			g.historyHead, g.historyMore = page.Head, page.More
			if appendPage && len(page.Commits) == 0 {
				// An empty page cannot advance the scroll-triggered loading.
				g.historyMore = false
			}
		} else {
			g.commits, g.historyMore = reply.data.Commits, false
		}
	})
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
		g.commit = reply.data.Commit
		if g.commit == nil {
			for _, item := range g.commits {
				if item.ID == id {
					g.commit = &item
					break
				}
			}
		}
	})
}

func (w *Window) loadDiff(sel gitSelection) {
	g := &w.inspection.git
	g.diffError = ""
	w.requestInspection("git:diff", w.gitControl("gitDiff", ipc.InspectionRequest{
		Diff: sel.Kind, Commit: sel.Commit, Path: sel.Path, Previous: sel.Previous, IgnoreWhitespace: g.ignoreWhitespace,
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
		var top float64
		if g.inline != nil {
			top = g.inline.Modified.ScrollTop()
		} else if g.patch != nil {
			top = g.patch.ScrollTop()
		}
		g.workbench.diffScroll = top
		g.workbench.selectedLines = nil
		g.workbench.preview = gitWorkbenchPreview{}
		g.closeDiff()
		g.setGitDiff(next)
	})
}

func (w *Window) selectGit(sel gitSelection) {
	pref := w.inspectionPreference()
	g := &w.inspection.git
	g.allChanges = false
	if sel.Commit != pref.Git.Commit {
		w.inspection.cancelCalls("git:commit")
		g.changes, g.commitError = nil, ""
		g.commit = nil
		if sel.Commit != "" {
			w.loadCommit(sel.Commit)
		}
	}
	g.closeDiff()
	g.workbench.edit.close()
	g.workbench.diffScroll = 0
	g.workbench.preview = gitWorkbenchPreview{}
	g.workbench.lineSelect, g.workbench.selectedLines = false, nil
	g.diffError = ""
	pref.Git = sel
	w.saveInspectionPreference(pref)
	w.inspection.cancelCalls("git:diff")
	if len(sel.Path) > 0 {
		w.loadDiff(sel)
	}
	w.invalidate()
}

func (g *gitInspection) setGitDiff(data *ipc.GitDiff) {
	g.diff = data
	if data != nil {
		g.hunks = gitHunks(data.Patch)
		g.diffLines = bytes.Count(data.After, []byte{'\n'}) + 1
	}
}

func (w *Window) gitPage(c *ui.Context) {
	g := &w.inspection.git
	switch {
	case g.statusError != "":
		gitEmpty(c, g.statusError)
	case g.status == nil:
		gitEmpty(c, gitText("loading"))
	case !g.status.Repository:
		if w.client != nil && w.client.Welcome.Capabilities&ipc.GitDiscoveryV1 != 0 {
			w.gitDiscoveryPanel(c)
		} else {
			toolButton(c, lucide.RefreshCw, gitText("refresh"), false, func() { w.refreshGit(true) })
			gitEmpty(c, gitText("noRepo"))
		}
	default:
		w.gitWorkbench(c)
	}
}

func gitEmpty(c *ui.Context, label string) {
	ui.Column(c, func() { inspectionEmpty(c, label) }, layout.Fill(), layout.Center(), layout.MinH(0))
}

type gitListRow struct {
	title, detail, code string
	group, author       string
	at                  int64
	added, removed      int
	selection           gitSelection
	commit              bool
}

func (g *gitInspection) changeRows() []gitListRow {
	if g.status == nil {
		return nil
	}
	type changeGroup struct {
		key  string
		rows []gitListRow
	}
	groups := []changeGroup{{key: "git.workingTreeChanges"}, {key: "git.staged"}, {key: "git.untracked"}, {key: "git.conflicts"}}
	for _, change := range g.status.Changes {
		if change.Index == "U" || change.Worktree == "U" {
			groups[3].rows = append(groups[3].rows, makeGitFileRow(change, "U", ipc.WorktreeDiff, ""))
			continue
		}
		if change.Worktree == "?" || change.Index == "?" {
			groups[2].rows = append(groups[2].rows, makeGitFileRow(change, "?", ipc.UntrackedDiff, ""))
			continue
		}
		if change.Worktree != "" {
			groups[0].rows = append(groups[0].rows, makeGitFileRow(change, change.Worktree, ipc.WorktreeDiff, ""))
		}
		if change.Index != "" {
			groups[1].rows = append(groups[1].rows, makeGitFileRow(change, change.Index, ipc.StagedDiff, ""))
		}
	}
	var rows []gitListRow
	for _, group := range groups {
		if len(group.rows) == 0 {
			continue
		}
		rows = append(rows, gitListRow{title: fmt.Sprintf("%s · %d", i18n.Text(group.key), len(group.rows)), group: group.key})
		if !g.groups[group.key] {
			rows = append(rows, group.rows...)
		}
	}
	return rows
}

func (g *gitInspection) rows(selected gitSelection) []gitListRow {
	var rows []gitListRow
	if len(g.historyPath) == 0 && g.workbench.activeView() != gitWorkbenchHistory {
		rows = g.changeRows()
	}
	group := gitHistoryGroup(g)
	rows = append(rows, gitListRow{title: i18n.Text(group), group: group})
	if g.groups[group] {
		return rows
	}
	if g.logError != "" {
		rows = append(rows, gitListRow{detail: g.logError})
	} else if len(g.commits) == 0 {
		rows = append(rows, gitListRow{detail: i18n.Text("git.noCommits")})
	}
	for _, commit := range g.commits {
		label := commit.Subject
		if label == "" {
			label = i18n.Text("git.noCommitMessage")
		}
		rows = append(rows, gitListRow{title: label, detail: commit.ID[:min(8, len(commit.ID))], author: commit.Author, at: commit.UnixTime, commit: true,
			selection: gitSelection{Kind: ipc.CommitDiff, Commit: commit.ID}})
		if selected.Commit != commit.ID {
			continue
		}
		if g.commitError != "" {
			rows = append(rows, gitListRow{detail: g.commitError})
		}
		for _, change := range g.changes {
			if len(g.historyPath) != 0 && !bytes.Equal(change.Path, g.historyPath) && !bytes.Equal(change.Previous, g.historyPath) {
				continue
			}
			rows = append(rows, makeGitFileRow(change, change.Index, ipc.CommitDiff, commit.ID))
		}
	}
	return rows
}

func makeGitFileRow(change ipc.GitChange, code string, kind ipc.DiffKind, commit string) gitListRow {
	dir, name := path.Split(string(change.Path))
	if len(change.Previous) != 0 && path.Base(string(change.Previous)) != name {
		name = path.Base(string(change.Previous)) + " → " + name
	}
	previous := change.Previous
	if kind == ipc.WorktreeDiff && change.Worktree != "R" && change.Worktree != "C" {
		previous = nil
	}
	return gitListRow{title: inspectLabel(name), detail: inspectLabel(strings.TrimSuffix(dir, "/")), code: code, added: change.Added, removed: change.Removed,
		selection: gitSelection{Kind: kind, Path: change.Path, Previous: previous, Commit: commit}}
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
		if len(g.historyPath) != 0 {
			ui.Text(c, inspectLabel(string(g.historyPath))).Secondary().Ellipsis().Layout(layout.Shrink(0))
			if ui.Button(c, i18n.Text("git.returnChanges")).Small().Text().Layout(layout.Shrink(0)).Clicked() {
				g.historyPath, g.commits, g.historyMore = nil, nil, false
				w.selectGit(gitSelection{})
				w.loadGitHistory(false)
			}
		} else if w.gitAllChangesRow(c, g.count) {
			g.allChanges = true
		}
		var scrollTo = -1
		vlist := ui.VirtualList(c, len(rows), 32, func(i int) {
			row := rows[i]
			if row.selection.Kind == "" {
				if row.group != "" {
					if gitSectionHeader(c, row.title, g.groups[row.group]) {
						if g.groups == nil {
							g.groups = make(map[string]bool)
						}
						g.groups[row.group] = !g.groups[row.group]
					}
				} else {
					ui.Text(c, row.detail).Size(c.Theme.FontSizeSM).Secondary().Ellipsis()
				}
				return
			}
			ui.Row(c, func() {
				if row.code != "" {
					ui.Text(c, row.code).Size(c.Theme.FontSizeSM).Color(gitStatusColor(c.Theme, row.code)).Layout(layout.W(19))
				}
				b := ui.Div(c, layout.Dir(layout.Row), layout.Middle(), layout.Gap(6), layout.PadVH(0, 6), layout.Grow(1), layout.MinW(0), layout.H(30)).
					Radius(c.Theme.RadiusSM)
				label := row.title
				if row.code != "" {
					label = string(row.selection.Kind) + " " + row.code + " " + label
				}
				b.Semantics(a11y.RoleButton, label)
				b.Body(func() {
					if row.commit {
						tip := row.title + " · " + row.author + " · " + time.Unix(row.at, 0).Local().Format("2006-01-02 15:04") + " · " + row.selection.Commit
						ui.Tooltip(c, tip, func() {
							ui.Text(c, row.title).NoWrap().Ellipsis().Layout(layout.MinW(0))
						}).Style(layout.Grow(1), layout.MinW(0))
					} else {
						ui.Text(c, row.title).NoWrap().Ellipsis().Layout(layout.MinW(0), layout.Grow(1))
					}
					if row.commit {
						ui.Text(c, row.detail).Size(c.Theme.FontSizeSM).Secondary().NoWrap().Layout(layout.Shrink(0))
					} else if row.detail != "" {
						ui.Text(c, row.detail).Size(c.Theme.FontSizeSM).Secondary().NoWrap().Ellipsis().Layout(layout.MinW(0), layout.MaxW(88))
					}
					if row.selection.Commit != "" && !row.commit {
						gitLineCounts(c, row.added, row.removed)
					}
				})
				action := b.Focusable(input.CursorPointer)
				key := gitRowKey(row.selection)
				if g.focusRow == key {
					c.SetFocus(b.ID())
					g.focusRow = ""
				}
				for _, event := range c.KeysFor(b.ID()) {
					if !event.Down {
						continue
					}
					if event.Key == input.KeyUp || event.Key == input.KeyDown {
						step := 1
						if event.Key == input.KeyUp {
							step = -1
						}
						for n := i + step; n >= 0 && n < len(rows); n += step {
							if rows[n].selection.Kind != "" {
								g.focusRow = gitRowKey(rows[n].selection)
								scrollTo = n
								c.Invalidator()()
								break
							}
						}
					}
				}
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
			}, layout.Fill(), layout.H(32), layout.MinW(0), layout.Middle(),
				layout.PadSE(0, gitCommitFileInset(row), 8)).Clip()
		}, layout.Fill(), layout.MinH(0)).A11yLabel(i18n.Text("git.filesAndCommits"))
		if scrollTo >= 0 {
			vlist.ScrollToIndex(scrollTo)
		}
		// Older commits load as the list nears its end instead of behind a button.
		loading := w.inspection.requests["git:log"] != nil
		if _, end := vlist.Range(); gitHistoryNeedsMore(g.historyMore && len(g.commits) > 0 && g.logError == "" && !g.groups[gitHistoryGroup(g)], loading, end, len(rows)) {
			w.loadGitHistory(true)
		}
		if loading && g.historyMore && len(g.commits) > 0 {
			ui.Row(c, func() {
				ui.Icon(c, lucide.LoaderCircle).Size(14).Spin().Color(c.Theme.TextTertiary)
				ui.Text(c, i18n.Text("git.loadingCommits")).Size(c.Theme.FontSizeSM).Secondary()
			}, layout.H(28), layout.Shrink(0), layout.Middle(), layout.Gap(6), layout.PadVH(0, 6))
		}
	}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.Pad(8)).Bg(c.Theme.BgContainer)
}

func gitCommitFileInset(row gitListRow) float32 {
	if row.selection.Commit != "" && !row.commit {
		return 10
	}
	return 0
}

func gitRowKey(sel gitSelection) string {
	return string(sel.Kind) + "\x00" + sel.Commit + "\x00" + string(sel.Path)
}

func gitLineCounts(c *ui.Context, added, removed int) {
	gitLineCountColumns(c, added, removed, 0)
}

func gitLineCountColumns(c *ui.Context, added, removed int, width float32) {
	ui.Text(c, fmt.Sprintf("+%d", added)).Color(c.Theme.Success.Text).Size(c.Theme.FontSizeSM).NoWrap().
		Align(ui.AlignEnd).Layout(layout.MinW(width), layout.Shrink(0))
	ui.Text(c, fmt.Sprintf("−%d", removed)).Color(c.Theme.Error.Text).Size(c.Theme.FontSizeSM).NoWrap().
		Align(ui.AlignEnd).Layout(layout.MinW(width), layout.Shrink(0))
}

func (w *Window) gitDiff(c *ui.Context) {
	g := &w.inspection.git
	sel := w.inspectionPreference().Git
	ui.Column(c, func() {
		switch {
		case g.diffError != "":
			inspectionEmpty(c, g.diffError)
		case g.diff == nil && w.inspection.requests["git:diff"] != nil:
			inspectionEmpty(c, i18n.Text("git.loadingDiff"))
		case g.diff == nil && sel.Commit != "":
			w.gitCommitDetail(c)
		case g.diff == nil:
			inspectionEmpty(c, i18n.Text("git.selectFile"))
		default:
			if g.workbench.activeView() == gitWorkbenchChanges && sel.Kind != ipc.CommitDiff {
				w.gitWorkbenchDiff(c, sel, g)
			} else {
				w.showGitDiff(c, sel, g)
			}
		}
	}, layout.Fill(), layout.MinW(0), layout.MinH(0), layout.Pad(10), layout.Gap(6)).Bg(c.Theme.BgContainer)
}

func (w *Window) showGitDiff(c *ui.Context, sel gitSelection, g *gitInspection) {
	data := g.diff
	name := inspectLabel(string(sel.Path))
	ui.Row(c, func() {
		ui.Text(c, name).Weight(text.Medium).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		gitLineCounts(c, data.Added, data.Removed)
	}, layout.H(24), layout.Shrink(0), layout.Middle(), layout.Gap(8))
	if data.Truncated {
		ui.Text(c, i18n.Text("git.diffTruncated")).Size(c.Theme.FontSizeSM).Secondary()
	}
	if data.Binary {
		ui.Text(c, i18n.Text("git.binaryDiff")).Size(c.Theme.FontSizeSM).Secondary()
	}
	if len(data.Patch) == 0 && (bytes.Equal(data.Before, data.After) || w.inspection.git.ignoreWhitespace) {
		inspectionEmpty(c, i18n.Text("git.noTextDiff"))
		return
	}
	th := inspectionEditorTheme(c)
	// An empty Tango document still has one line. Git's hunk already
	// contains exactly the inserted rows when the original has no text.
	addition := len(data.Before) == 0 && len(data.After) > 0 && len(g.hunks) == 1
	usePatch := addition || data.Binary || data.Truncated || (len(g.hunks) == 0 && len(data.Patch) > 0)
	if usePatch {
		if g.patch == nil {
			patch := string(data.Patch)
			if addition {
				_, body, _ := strings.Cut(patch, g.hunks[0].title+"\n")
				patch = strings.TrimSuffix(body, "\n")
			}
			g.patch = editor.NewState(patch, "file.diff", th)
			g.patch.Options.RenderLineHighlight = editor.RenderLineHighlightNone
			g.patch.SetScrollTop(g.workbench.diffScroll)
		}
		g.patch.Theme = th
	} else {
		if g.inline == nil {
			before := string(data.Before)
			if w.inspection.git.ignoreWhitespace {
				before = gitDisplayBefore(data, g.hunks)
			}
			left := editor.NewModel(name, before, nil)
			right := editor.NewModel(name, string(data.After), nil)
			g.inline = diffview.New(left, right, th)
			g.inline.Options.UseInlineWhenSpaceIsLimited = false
			g.inline.Options.RenderOverviewRuler = false
			g.inline.Original.Options.OverviewRulerLanes = 0
			g.inline.Modified.Options.OverviewRulerLanes = 0
			g.inline.Original.Options.LineNumbersMinChars = 3
			g.inline.Modified.Options.LineNumbersMinChars = 3
			g.inline.Options.HideUnchangedRegions.Enabled = true
			g.inline.Options.RenderMarginRevertIcon = false
			g.inline.Modified.Options.ReadOnly = true
			g.inline.Modified.Options.RenderLineHighlight = editor.RenderLineHighlightNone
			g.inline.Modified.SetScrollTop(g.workbench.diffScroll)
		}
		g.inline.Options.Mode = diffview.Inline
		if w.inspection.git.parallel {
			g.inline.Options.Mode = diffview.SideBySide
		}
		// Tango starts the first diff when New returns. Wait for that result
		// before changing options that replace its worker's compute function.
		if _, ready := g.inline.Result(); ready && g.inline.Options.IgnoreTrimWhitespace != w.inspection.git.ignoreWhitespace {
			g.inline.Options.IgnoreTrimWhitespace = w.inspection.git.ignoreWhitespace
		}
		g.inline.Original.Theme, g.inline.Modified.Theme = th, th
	}
	if len(g.hunks) != 0 {
		g.hunkBar(c)
	}
	if addition && w.inspection.git.parallel {
		ui.Row(c, func() {
			ui.Column(c, func() { ui.Text(c, i18n.Text("git.originalEmpty")).Secondary() }, layout.W(0), layout.Grow(1), layout.MinW(0), layout.Pad(8)).Bg(c.Theme.BgLayout)
			editor.View(c, g.patch).ReadOnly(true).Layout(layout.W(0), layout.Grow(1), layout.MinW(0), layout.MinH(0)).Box().Semantics(a11y.RoleTextbox, i18n.Text("git.addedContent"))
		}, layout.Fill(), layout.MinH(0), layout.Gap(1))
	} else if usePatch {
		editor.View(c, g.patch).ReadOnly(true).Layout(layout.Fill(), layout.MinH(0)).
			Box().Semantics(a11y.RoleTextbox, i18n.Text("git.diff")).A11yState(a11y.ReadOnly)
	} else {
		ui.Row(c, func() {
			box := diffview.View(c, g.inline).Labels(i18n.Text("git.original"), i18n.Text("git.modified")).Layout(layout.Fill(), layout.MinW(0), layout.MinH(0)).Box().Semantics(a11y.RoleGroup, i18n.Text("git.diff"))
			if _, ready := g.inline.Result(); ready {
				box.A11yState(a11y.ReadOnly)
			} else {
				box.A11yState(a11y.Busy)
			}
			w.gitDiffOverview(c, g)
		}, layout.Fill(), layout.MinH(0), layout.MinW(0))
	}
}

func (w *Window) gitDiffOverview(c *ui.Context, g *gitInspection) {
	view := g.inline
	deletion, insertion := c.Theme.Error.Text, c.Theme.Success.Text
	lines := max(1, g.diffLines)
	ui.Div(c, layout.W(8), layout.Shrink(0), layout.MinH(0)).A11yHidden().PaintOver(func(list *paint.List, rect geom.Rect) {
		if rect.H < 2 {
			return
		}
		result, _ := view.Result()
		for _, change := range result.Changes {
			y := rect.Y + float32(change.Modified.Start-1)*rect.H/float32(lines)
			y = min(max(y, rect.Y), rect.Bottom()-2)
			h := min(12, rect.Bottom()-y, max(2, float32(change.Modified.Len())*rect.H/float32(lines)))
			if !change.Original.Empty() {
				list.Fill(geom.Rect{X: rect.X + 1, Y: y, W: 3, H: h}, geom.Radii{}, deletion)
			}
			if !change.Modified.Empty() {
				list.Fill(geom.Rect{X: rect.X + 4, Y: y, W: 3, H: h}, geom.Radii{}, insertion)
			}
		}
	})
}

func (g *gitInspection) hunkBar(c *ui.Context) {
	ui.Row(c, func() {
		if ui.Button(c, "").Icon(lucide.ChevronLeft).Small().Text().A11yLabel(i18n.Text("git.previousDiff")).
			Layout(layout.Size(26, 26), layout.Shrink(0)).Disabled(g.hunkIndex == 0).Clicked() {
			g.moveHunk(-1)
		}
		label := inspectLabel(strings.TrimSpace(g.hunks[g.hunkIndex].title))
		if gitTextButton(c, label, nil) {
			g.moveHunk(0)
		}
		if ui.Button(c, "").Icon(lucide.ChevronRight).Small().Text().A11yLabel(i18n.Text("git.nextDiff")).
			Layout(layout.Size(26, 26), layout.Shrink(0)).Disabled(g.hunkIndex == len(g.hunks)-1).Clicked() {
			g.moveHunk(1)
		}
	}, layout.H(32), layout.Shrink(0), layout.Middle(), layout.Gap(4), layout.PadVH(0, 3), layout.MinW(0)).
		Bg(c.Theme.BgLayout).Radius(c.Theme.RadiusSM)
}

func gitTextButton(c *ui.Context, label string, glyph *icon.Icon) bool {
	button := ui.Row(c, func() {
		if glyph != nil {
			ui.Icon(c, glyph).Size(14)
		}
		ui.Text(c, label).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
	}, layout.Grow(1), layout.MinW(0), layout.H(28), layout.Middle(), layout.PadVH(0, 6), layout.Gap(6)).
		Clip().Radius(c.Theme.RadiusSM).Semantics(a11y.RoleButton, label)
	action := button.Focusable(input.CursorPointer)
	if action.Hovered {
		button.Bg(c.Theme.ItemHoverBg)
	}
	if action.FocusVisible {
		button.Border(1, c.Theme.FocusRing)
	}
	return action.Clicked
}

func (g *gitInspection) moveHunk(delta int) {
	if len(g.hunks) == 0 {
		return
	}
	g.hunkIndex = max(0, min(len(g.hunks)-1, g.hunkIndex+delta))
	hunk := g.hunks[g.hunkIndex]
	if g.patch != nil {
		start := 0
		if len(g.diff.Before) == 0 && len(g.diff.After) > 0 && len(g.hunks) == 1 {
			start = hunk.patchLine + 1
		}
		g.patch.RevealLine(max(0, hunk.patchLine-start), editor.RevealTop)
	} else if g.inline != nil {
		g.inline.Modified.RevealLine(max(0, hunk.newLine-1), editor.RevealTop)
	}
}

// gitHistoryGroup is the collapsible section that holds the loaded commits.
func gitHistoryGroup(g *gitInspection) string {
	if len(g.historyPath) != 0 {
		return "git.fileHistory"
	}
	return "git.commitHistory"
}

// gitHistoryPrefetch is how many rows before the end of the list the next page
// of commits is requested, so scrolling rarely reaches an empty end.
const gitHistoryPrefetch = 5

// gitHistoryNeedsMore reports whether the rendered range reaches close enough
// to the end of the list to request the next page of commits.
func gitHistoryNeedsMore(more, loading bool, end, rows int) bool {
	return more && !loading && end >= rows-gitHistoryPrefetch
}

// gitAllChangesRow draws "all changes" as a list row matching the commit rows
// and reports a click.
func (w *Window) gitAllChangesRow(c *ui.Context, count int) bool {
	label := i18n.Text("git.allChanges")
	// The right margin matches the commit rows' end padding so counts and hashes line up.
	b := ui.Div(c, layout.Dir(layout.Row), layout.Middle(), layout.Gap(6), layout.PadVH(0, 6), layout.H(30), layout.Shrink(0), layout.MinW(0),
		layout.Margin(geom.Insets{Right: 8})).Radius(c.Theme.RadiusSM)
	b.Semantics(a11y.RoleButton, label)
	if count == 0 {
		b.A11yState(a11y.Disabled)
	}
	b.Body(func() {
		ui.Icon(c, lucide.Files).Size(16).Color(c.Theme.TextSecondary)
		name := ui.Text(c, label).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		if count == 0 {
			name.Secondary()
		} else {
			ui.Text(c, strconv.Itoa(count)).Size(c.Theme.FontSizeSM).Secondary().NoWrap().Layout(layout.Shrink(0))
		}
	})
	if count == 0 {
		return false
	}
	action := b.Focusable(input.CursorPointer)
	if action.Hovered {
		b.Bg(c.Theme.ItemHoverBg)
	}
	if action.FocusVisible {
		b.Border(1, c.Theme.FocusRing)
	}
	return action.Clicked
}

// gitSectionHeader draws a small collapsible section label and reports a click.
func gitSectionHeader(c *ui.Context, title string, collapsed bool) bool {
	glyph := lucide.ChevronDown
	if collapsed {
		glyph = lucide.ChevronRight
	}
	b := ui.Div(c, layout.Dir(layout.Row), layout.Middle(), layout.Gap(4), layout.PadVH(0, 6), layout.H(28), layout.MinW(0)).
		Radius(c.Theme.RadiusSM)
	b.Semantics(a11y.RoleButton, title)
	if !collapsed {
		b.A11yState(a11y.Expanded)
	}
	b.Body(func() {
		ui.Icon(c, glyph).Size(14).Color(c.Theme.TextTertiary)
		ui.Text(c, title).Size(c.Theme.FontSizeSM).Weight(text.Medium).Secondary().NoWrap()
	})
	action := b.Focusable(input.CursorPointer)
	if action.FocusVisible {
		b.Border(1, c.Theme.FocusRing)
	}
	return action.Clicked
}
