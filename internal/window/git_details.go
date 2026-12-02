package window

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

// Git marks matching lines as context when it computes the patch with -w.
// Keep their modified spelling on both sides so the editor highlights the
// same ranges as Git and still draws character changes in the edited lines.
func gitDisplayBefore(data *ipc.GitDiff, hunks []gitHunk) string {
	before := strings.Split(string(data.Before), "\n")
	after := strings.Split(string(data.After), "\n")
	patch := bytes.Split(data.Patch, []byte{'\n'})
	old, new := 0, 0
	match := func() {
		if old < len(before) && new < len(after) {
			withoutSpaces := func(s string) string {
				return strings.Map(func(r rune) rune {
					switch r {
					case ' ', '\t', '\r', '\v', '\f':
						return -1
					default:
						return r
					}
				}, s)
			}
			if withoutSpaces(before[old]) == withoutSpaces(after[new]) {
				before[old] = after[new]
			}
		}
		old++
		new++
	}
	for i, hunk := range hunks {
		oldStart, newStart := max(0, hunk.oldLine-1), max(0, hunk.newLine-1)
		// Zero-length hunk ranges name the line immediately before the change.
		header := strings.Split(hunk.title, " ")
		if len(header) > 2 && strings.HasSuffix(header[1], ",0") {
			oldStart = hunk.oldLine
		}
		if len(header) > 2 && strings.HasSuffix(header[2], ",0") {
			newStart = hunk.newLine
		}
		for old < oldStart && new < newStart {
			match()
		}
		old, new = oldStart, newStart
		end := len(patch)
		if i+1 < len(hunks) {
			end = hunks[i+1].patchLine
		}
		for _, line := range patch[hunk.patchLine+1 : end] {
			if len(line) == 0 {
				continue
			}
			switch line[0] {
			case '-':
				old++
			case '+':
				new++
			case ' ':
				match()
			}
		}
	}
	for old < len(before) && new < len(after) {
		match()
	}
	return strings.Join(before, "\n")
}

func (w *Window) gitCommitDetail(c *ui.Context) {
	g := &w.inspection.git
	if g.commitError != "" {
		inspectionEmpty(c, g.commitError)
		return
	}
	if g.commit == nil {
		inspectionEmpty(c, "正在读取提交…")
		return
	}
	commit := g.commit
	added, removed := 0, 0
	for _, change := range g.changes {
		added += change.Added
		removed += change.Removed
	}
	ui.Text(c, commit.Subject).Size(16).Weight(text.Medium)
	ui.Text(c, commit.Author+" · "+time.Unix(commit.UnixTime, 0).Local().Format("2006-01-02 15:04")).Secondary()
	ui.Text(c, commit.ID).Secondary().Size(12)
	ui.Scroll(c, func() {
		if commit.Message != "" && commit.Message != commit.Subject {
			ui.Text(c, commit.Message)
		}
		ui.Row(c, func() {
			ui.Text(c, fmt.Sprintf("%d 个文件", len(g.changes))).Weight(text.Medium)
			gitLineCounts(c, added, removed)
		}, layout.Gap(8), layout.Middle(), layout.PadVH(5, 0))
		for _, change := range g.changes {
			if len(g.historyPath) != 0 && !bytes.Equal(change.Path, g.historyPath) && !bytes.Equal(change.Previous, g.historyPath) {
				continue
			}
			ui.Row(c, func() {
				if ui.Button(c, inspectLabel(string(change.Path))).Icon(lucide.FileDiff).Small().Text().Layout(layout.Grow(1), layout.MinW(0)).Clicked() {
					w.selectGit(makeGitFileRow(change, change.Index, ipc.CommitDiff, commit.ID).selection)
				}
				gitLineCounts(c, change.Added, change.Removed)
			}, layout.Middle(), layout.Gap(6))
		}
	}, layout.Fill())
}

func (w *Window) gitAllChanges(c *ui.Context) {
	g := &w.inspection.git
	if g.allDiffs == nil {
		g.allDiffs = make(map[string]*gitInspection)
	}
	if g.allClosed == nil {
		g.allClosed = make(map[string]bool)
	}
	ui.Row(c, func() {
		toolButton(c, lucide.ArrowLeft, "返回改动列表", false, func() { g.allChanges = false })
		ui.Text(c, fmt.Sprintf("全部改动 · %d 个文件", g.count)).Weight(text.Medium)
	}, layout.Middle(), layout.Gap(8))
	// Keep the number of diff requests bounded while allowing the user to
	// scroll the file headers immediately.
	pending := 0
	for key := range g.allDiffs {
		if w.inspection.requests["git:all:"+key] != nil {
			pending++
		}
	}
	groups := *g
	groups.groups = nil
	ui.Scroll(c, func() {
		for _, row := range groups.changeRows() {
			sel := row.selection
			if len(sel.Path) == 0 {
				continue
			}
			key := gitRowKey(sel)
			ui.Key(c, key, func() {
				glyph := lucide.ChevronDown
				if g.allClosed[key] {
					glyph = lucide.ChevronRight
				}
				if ui.Button(c, inspectLabel(string(sel.Path))+" · "+row.code).Icon(glyph).Small().Text().Clicked() {
					g.allClosed[key] = !g.allClosed[key]
				}
				if g.allClosed[key] {
					return
				}
				view := g.allDiffs[key]
				if view == nil && pending < 3 && w.client != nil {
					view = &gitInspection{}
					g.allDiffs[key] = view
					pending++
					w.requestInspection("git:all:"+key, w.gitControl("gitDiff", ipc.InspectionRequest{
						Path: sel.Path, Previous: sel.Previous, Diff: sel.Kind, IgnoreWhitespace: g.ignoreWhitespace,
					}), func(reply inspectionReply) {
						if reply.err != nil {
							view.diffError = reply.err.Error()
						} else {
							view.setGitDiff(reply.data.Diff)
						}
					})
				}
				if view == nil || view.diff == nil && view.diffError == "" {
					inspectionEmpty(c, "正在读取差异…")
				} else if view.diffError != "" {
					inspectionEmpty(c, view.diffError)
				} else {
					ui.Column(c, func() { w.showGitDiff(c, sel, view) }, layout.H(260), layout.MinW(0), layout.Gap(5), layout.Pad(7))
				}
			})
		}
	}, layout.Fill(), layout.Pad(8))
}

func (w *Window) startFileGitHistory(relative []byte, git bool) {
	show := func(path []byte) {
		g := &w.inspection.git
		g.historyPath, g.commits, g.historyMore = bytes.Clone(path), nil, false
		w.selectGit(gitSelection{})
		w.loadGitHistory(false)
	}
	if git {
		show(relative)
		return
	}
	w.requestInspection("git:file-history", ipc.Control{Op: "openInspectionTab", TabKind: model.GitTab, Inspect: ipc.InspectionRequest{
		Path: relative, Root: w.inspection.files.root.Path,
	}}, func(reply inspectionReply) {
		if reply.err != nil {
			w.reportProblem(reply.err.Error())
			return
		}
		if reply.state != nil {
			w.update(*reply.state)
		}
		w.activateTabLocally(reply.tabID)
		if reply.data.Path != nil {
			show(reply.data.Path.Relative)
		}
	})
}
