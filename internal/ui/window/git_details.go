package window

import (
	"bytes"
	"fmt"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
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
		inspectionEmpty(c, i18n.Text("git.loadingCommit"))
		return
	}
	commit := g.commit
	added, removed := 0, 0
	for _, change := range g.changes {
		added += change.Added
		removed += change.Removed
	}
	countStyle := c.TextStyle(c.Theme.FontSizeSM, text.Regular)
	countWidth := max(float32(36), text.Width(fmt.Sprintf("+%d", added), countStyle), text.Width(fmt.Sprintf("−%d", removed), countStyle)) + 2
	ui.Scroll(c, func() {
		ui.Column(c, func() {
			ui.Text(c, commit.Subject).Size(16).Weight(text.Medium)
			ui.Text(c, commit.Author+" · "+time.Unix(commit.UnixTime, 0).Local().Format("2006-01-02 15:04")).Secondary().Ellipsis()
			ui.Text(c, commit.ID).Secondary().Size(12).Ellipsis()
		}, layout.Gap(6), layout.Shrink(0))
		if commit.Message != "" && commit.Message != commit.Subject {
			ui.Text(c, commit.Message).Layout(layout.Shrink(0))
		}
		ui.Row(c, func() {
			ui.Text(c, i18n.Count("git.fileCount", len(g.changes))).Weight(text.Medium).NoWrap().Layout(layout.Shrink(0))
			gitLineCounts(c, added, removed)
		}, layout.Gap(10), layout.Middle(), layout.PadVH(5, 0), layout.Shrink(0))
		for _, change := range g.changes {
			if len(g.historyPath) != 0 && !bytes.Equal(change.Path, g.historyPath) && !bytes.Equal(change.Previous, g.historyPath) {
				continue
			}
			ui.Row(c, func() {
				if gitTextButton(c, inspectLabel(string(change.Path)), lucide.FileDiff) {
					w.selectGit(makeGitFileRow(change, change.Index, ipc.CommitDiff, commit.ID).selection)
				}
				gitLineCountColumns(c, change.Added, change.Removed, countWidth)
			}, layout.H(32), layout.Shrink(0), layout.Middle(), layout.Gap(8), layout.PadSE(0, 0, 4))
		}
	}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.PadSE(0, 0, 12))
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
		toolButton(c, lucide.ArrowLeft, i18n.Text("git.backToList"), false, func() { g.allChanges = false })
		ui.Text(c, i18n.Count("git.allFileCount", g.count)).Weight(text.Medium)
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
					inspectionEmpty(c, i18n.Text("git.loadingDiff"))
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
		w.changeGitWorkbenchView(gitWorkbenchHistory)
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
