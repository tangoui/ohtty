package window

import (
	"bytes"
	"context"
	"io"
	"path"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/sys/clipboard"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

type gitWorkbenchView string

const (
	gitWorkbenchChanges  gitWorkbenchView = "changes"
	gitWorkbenchHistory  gitWorkbenchView = "history"
	gitWorkbenchBranches gitWorkbenchView = "branches"
	gitWorkbenchStash    gitWorkbenchView = "stash"
)

type gitWorkbenchState struct {
	revealRow                   string
	draftKey                    string
	worktreesOpen               bool
	findOpen                    bool
	findQuery                   string
	diffScroll                  float64
	preview                     gitWorkbenchPreview
	view                        gitWorkbenchView
	mode                        ipc.GitWriteMode
	busy                        bool
	problem                     string
	pending                     func()
	confirmTitle, confirmDetail string
	undoOpen                    bool
	undo                        []ipc.GitUndoEntry
	toastID                     string
	terminalOpen                bool
	terminalCommand             string
	tree                        bool
	collapsed                   map[string]bool
	lineSelect                  bool
	selectedLines               map[ipc.GitPatchLine]bool
	edit                        gitWorkbenchEdit
}

func (b *gitWorkbenchState) activeView() gitWorkbenchView {
	if b.view == "" {
		return gitWorkbenchChanges
	}
	return b.view
}

func gitText(key string, args ...any) string {
	return i18n.Text("git.workbench."+key, args...)
}

func gitWorkbenchOptions() []ui.Option {
	return []ui.Option{
		{Value: string(gitWorkbenchChanges), Label: gitText("changes")},
		{Value: string(gitWorkbenchHistory), Label: gitText("history")},
		{Value: string(gitWorkbenchBranches), Label: gitText("branches")},
		{Value: string(gitWorkbenchStash), Label: gitText("stash")},
	}
}

func (w *Window) gitRepoKey() string {
	g := &w.inspection.git
	root := g.root.Path
	if root == "" {
		root = g.directory
	}
	if session := w.state.Session(w.view.session); session != nil {
		if tab := session.Tab(w.view.tab); tab != nil && tab.HostID != "" {
			return "ssh:" + tab.HostID + ":" + root
		}
	}
	return "local:" + root
}

func (w *Window) gitWorkbenchWidth(key string) float32 {
	width := w.inspection.prefs["git-workbench:"+key].GitWidth
	if width <= 0 {
		return 280
	}
	return max(220, width)
}

func (w *Window) saveGitWorkbenchWidth(key string, width float32) {
	if w.inspection.prefs == nil {
		w.inspection.prefs = make(map[string]inspectionPreference)
	}
	w.inspection.prefs["git-workbench:"+key] = inspectionPreference{GitWidth: max(220, width)}
	w.persistSidebar()
}

func (w *Window) changeGitWorkbenchView(view gitWorkbenchView) {
	g := &w.inspection.git
	if g.workbench.activeView() == view {
		return
	}
	pref := w.inspectionPreference()
	old := pref.Git
	if view == gitWorkbenchHistory {
		pref.GitChanges = old
		w.saveInspectionPreference(pref)
		w.selectGit(pref.GitHistory)
		w.loadGitHistory(false)
	} else if g.workbench.activeView() == gitWorkbenchHistory {
		pref.GitHistory = old
		w.saveInspectionPreference(pref)
		w.selectGit(pref.GitChanges)
	}
	g.workbench.view = view
}

func (w *Window) gitWorkbench(c *ui.Context) {
	g := &w.inspection.git
	b := &g.workbench
	view := string(b.activeView())
	ui.Row(c, func() {
		ui.Row(c, func() {
			ui.Icon(c, lucide.GitBranch).Size(16)
			ui.Text(c, path.Base(g.root.Path)).Weight(text.Medium).NoWrap().Ellipsis().Layout(layout.MinW(0))
			branch := g.status.Branch
			if g.status.Detached {
				branch = gitText("detached")
			}
			ui.Text(c, branch).Secondary().NoWrap().Ellipsis().Layout(layout.MinW(0), layout.MaxW(150))
			if g.status.Upstream != "" && c.Size().W > 940 {
				ui.Text(c, gitText("tracking", "behind", g.status.Behind, "ahead", g.status.Ahead)).
					Size(c.Theme.FontSizeSM).Secondary().NoWrap()
			}
		}, layout.Grow(1), layout.MinW(0), layout.Middle(), layout.Gap(8)).Clip()
		options := gitWorkbenchOptions()
		if ui.Segmented(c, &view, options).A11yLabel(gitText("views")).Size(ui.Small).Changed() {
			w.changeGitWorkbenchView(gitWorkbenchView(view))
		}
		if c.Size().W > 1240 {
			w.worktreeMenu(c)
		}
		toolButton(c, lucide.RefreshCw, gitText("refresh"), false, func() { w.refreshGit(true) })
		w.gitWorkbenchMenu(c)
	}, layout.H(44), layout.Shrink(0), layout.MinW(0), layout.Middle(), layout.PadVH(4, 8), layout.Gap(6)).Bg(c.Theme.BgContainer)
	if b.mode == ipc.GitWriteTerminal {
		ui.Text(c, gitText("remoteReadOnly")).Secondary().Size(c.Theme.FontSizeSM).Layout(layout.PadVH(4, 10), layout.Shrink(0))
	}
	if b.activeView() == gitWorkbenchHistory {
		ui.Row(c, func() { w.gitDiffLayout(c, w.inspectionPreference().Git) },
			layout.PadVH(4, 8), layout.Middle(), layout.Gap(8), layout.Shrink(0))
	}
	if b.findOpen {
		ui.Row(c, func() {
			ui.Input(c, &b.findQuery).Placeholder(gitText("find")).A11yLabel(gitText("find"))
			if ui.Button(c, gitText("find")).Small().Clicked() {
				w.findGitDiff()
			}
			if ui.Button(c, gitText("close")).Small().Text().Clicked() {
				b.findOpen = false
			}
		}, layout.PadVH(4, 8), layout.Middle(), layout.Gap(6), layout.Shrink(0))
	}
	if b.problem != "" || b.toastID != "" {
		ui.Row(c, func() {
			if b.problem != "" {
				ui.Text(c, b.problem).Secondary().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
				if ui.Button(c, gitText("close")).Text().Small().Clicked() {
					b.problem = ""
				}
				return
			}
			ui.Text(c, gitText("discarded")).Secondary().Layout(layout.Grow(1), layout.MinW(0))
			if ui.Button(c, gitText("restore")).Small().Clicked() {
				w.restoreGitUndo(b.toastID)
			}
			if ui.Button(c, gitText("close")).Text().Small().Clicked() {
				b.toastID = ""
			}
		}, layout.H(34), layout.Shrink(0), layout.Middle(), layout.PadVH(2, 10), layout.Gap(6)).Bg(c.Theme.BgLayout)
	}
	key := w.gitRepoKey()
	split := paneSplit{name: gitText("split"), visible: true, firstMin: 220, secondMin: 260,
		initial: 280, preferred: w.gitWorkbenchWidth(key),
		commit: func(value float32) { w.saveGitWorkbenchWidth(key, value) }}
	switch b.activeView() {
	case gitWorkbenchBranches:
		inspectionPlaceholder(c, lucide.GitBranch, gitText("branchesEmpty"))
	case gitWorkbenchStash:
		inspectionPlaceholder(c, lucide.Archive, gitText("stashEmpty"))
	case gitWorkbenchHistory:
		if g.allChanges {
			w.gitAllChanges(c)
		} else {
			split.body(c, func() { w.gitList(c) }, func() { w.gitDiff(c) })
		}
	default:
		split.body(c, func() { w.gitWorkbenchChanges(c, func() { w.gitCommitComposer(c) }) }, func() { w.gitDiff(c) })
	}
	w.gitWorkbenchDialogs(c)
}

func (w *Window) gitWorkbenchMenu(c *ui.Context) {
	b := &w.inspection.git.workbench
	items := []ui.MenuItem{
		{Key: "undo", Label: gitText("recentUndo"), Icon: lucide.History, Disabled: gitWriteRoute(b.mode, ipc.GitListUndo) == ""},
		{Key: "tree", Label: gitText("tree"), Icon: lucide.FolderTree},
		{Key: "soft-undo", Label: gitText("undoCommit"), Icon: lucide.Undo2,
			Disabled: b.busy || b.mode == "" || w.inspection.git.status.Head == ""},
		{Key: "worktree", Label: gitText("worktrees"), Icon: lucide.GitBranch, Disabled: w.isRemoteInspectionTab()},
	}
	menu := dismissibleDropdown(c, ui.Dropdown(c, items).Trigger(ui.TriggerClick).Size(ui.Small).Check("tree", &b.tree), func() {
		ui.Button(c, "⋯").Small().Text()
	})
	switch menu.Clicked() {
	case "soft-undo":
		w.confirmGitSoftUndo()
	case "undo":
		b.undoOpen = true
		w.loadGitUndo()
	case "worktree":
		w.loadGitWorktrees()
		b.worktreesOpen = true
	}
}

func gitWriteRoute(mode ipc.GitWriteMode, action ipc.GitWriteAction) ipc.GitWriteMode {
	if mode == ipc.GitWriteTerminal && (action == ipc.GitListUndo || action == ipc.GitRestoreUndo) {
		return ""
	}
	return mode
}

func (w *Window) requestGitWrite(req ipc.GitWriteRequest, content []byte, done func(ipc.GitWriteResult)) {
	v := &w.inspection
	b := &v.git.workbench
	mode := gitWriteRoute(b.mode, req.Action)
	if mode == ipc.GitWriteTerminal {
		w.showGitTerminalAction(req)
		return
	}
	conn := w.client
	if mode == "" || b.busy || conn == nil || w.ctx == nil {
		return
	}
	session, tab, root := v.session, v.tab, v.git.root.Path
	scope := ipc.Control{SessionID: session, TabID: tab, Inspect: ipc.InspectionRequest{Root: root}}
	req.ContentBytes = int64(len(content))
	b.busy, b.problem = true, ""
	ctx, cancel := context.WithTimeout(w.ctx, 35*time.Second)
	go func() {
		defer cancel()
		var input io.Reader
		if len(content) != 0 {
			input = bytes.NewReader(content)
		}
		result, err := conn.GitWrite(ctx, scope, req, input)
		w.post(func() {
			if w.client != conn || v.session != session || v.tab != tab || v.git.root.Path != root {
				return
			}
			b.busy = false
			if err != nil {
				b.problem = gitText("requestFailed", "detail", err)
				return
			}
			switch result.Status {
			case ipc.GitWriteSuccess:
				if result.UndoID != "" {
					b.toastID = result.UndoID
				}
			case ipc.GitWriteHookRejected:
			case ipc.GitWriteCredentialsRequired, ipc.GitWriteReadOnly:
				w.showGitTerminalAction(req)
			case ipc.GitWriteIndeterminate:
				b.problem = gitText("unknownResult")
				w.refreshGit(false)
			case ipc.GitWriteConflict:
				switch result.Code {
				case "undo-confirm-large":
					req.Confirmed, req.ConfirmToken = true, result.Token
					w.confirmGitAction(gitText("discard"), gitText("discardLarge"), func() { w.requestGitWrite(req, content, done) })
				case "diff-changed":
					b.problem = gitText("diffChanged")
					w.refreshGit(false)
				case "head-changed":
					b.problem = gitText("headChanged")
					w.refreshGit(true)
				case "file-changed":
					if req.Action != ipc.GitSaveWorktree {
						b.problem = gitText("fileChanged")
					}
				default:
					b.problem = gitText("fileChanged")
				}
			default:
				detail := strings.TrimSpace(string(result.Stderr))
				if detail == "" {
					detail = result.Code
				}
				b.problem = gitText("requestFailed", "detail", detail)
			}
			if done != nil {
				done(result)
			}
		})
	}()
}

func (w *Window) confirmGitAction(title, detail string, run func()) {
	b := &w.inspection.git.workbench
	b.confirmTitle, b.confirmDetail, b.pending = title, detail, run
	w.invalidate()
}

func (w *Window) loadGitUndo() {
	w.requestGitWrite(ipc.GitWriteRequest{Action: ipc.GitListUndo}, nil, func(result ipc.GitWriteResult) {
		w.inspection.git.workbench.undo = result.Undo
	})
}

func (w *Window) restoreGitUndo(id string) {
	w.requestGitWrite(ipc.GitWriteRequest{Action: ipc.GitRestoreUndo, UndoID: id}, nil, func(result ipc.GitWriteResult) {
		b := &w.inspection.git.workbench
		if result.Status == ipc.GitWriteSuccess {
			b.toastID = ""
			if b.undoOpen {
				w.loadGitUndo()
			}
		}
	})
}

func (w *Window) gitWorkbenchDialogs(c *ui.Context) {
	b := &w.inspection.git.workbench
	if b.pending != nil {
		open := true
		modal := adaptiveModal(c, &open, b.confirmTitle, confirmWidth)
		modal.Footer(func() {
			if ui.Button(c, gitText("cancel")).Text().Clicked() {
				b.pending = nil
			}
			if ui.Button(c, gitText("confirm")).Primary().Clicked() {
				run := b.pending
				b.pending = nil
				if run != nil {
					run()
				}
			}
		})
		modal.Body(func() { ui.Text(c, b.confirmDetail) })
		if !open {
			b.pending = nil
		}
	}
	if b.worktreesOpen {
		modal := adaptiveModal(c, &b.worktreesOpen, gitText("worktrees"), confirmWidth)
		modal.Body(func() {
			if len(w.inspection.git.worktrees) < 2 {
				ui.Text(c, gitText("worktreesEmpty")).Secondary()
			}
			for _, item := range w.inspection.git.worktrees {
				if string(item.Path) == w.inspection.git.directory {
					continue
				}
				if ui.Button(c, inspectLabel(string(item.Path))).Small().Text().Clicked() {
					b.worktreesOpen = false
					w.requestInspection("tabs:worktree", ipc.Control{Op: "openGitWorktree", TabKind: model.GitTab, Inspect: ipc.InspectionRequest{Path: item.Path}}, func(reply inspectionReply) {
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
		})
	}
	if b.undoOpen {
		modal := adaptiveModal(c, &b.undoOpen, gitText("recentUndo"), detailWidth).NoFooter()
		scrollModalBody(c, modal, false, func() {
			if len(b.undo) == 0 {
				ui.Text(c, gitText("undoEmpty")).Secondary()
			}
			for _, item := range b.undo {
				ui.Row(c, func() {
					ui.Text(c, inspectLabel(string(item.Path))).Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
					if item.Pending {
						ui.Text(c, gitText("undoPending")).Secondary()
					}
					if ui.Button(c, gitText("restore")).Small().Disabled(b.busy).Clicked() {
						w.restoreGitUndo(item.ID)
					}
				}, layout.H(32), layout.Middle(), layout.Gap(8)).Semantics(a11y.RoleGroup, string(item.Path))
			}
		})
	}
	if b.terminalOpen {
		modal := adaptiveModal(c, &b.terminalOpen, gitText("terminal"), detailWidth)
		modal.Footer(func() {
			if ui.Button(c, gitText("copy")).Small().Clicked() && w.manager != nil {
				w.fileActionError(clipboard.WriteText(w.manager.app, b.terminalCommand))
			}
			if ui.Button(c, gitText("terminal")).Primary().Clicked() {
				b.terminalOpen = false
				w.openGitTerminal()
			}
		})
		modal.Body(func() {
			ui.Text(c, gitText("terminalInstructions")).Secondary()
			ui.Text(c, b.terminalCommand).Layout(layout.MinW(0), layout.Pad(8))
		})
	}
}

func gitShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func (w *Window) showGitTerminalAction(req ipc.GitWriteRequest) {
	b := &w.inspection.git.workbench
	cmd := gitText("terminalPatch")
	switch req.Action {
	case ipc.GitStage, ipc.GitStageAll:
		cmd = "git --literal-pathspecs add -A --"
	case ipc.GitUnstage, ipc.GitUnstageAll:
		cmd = "git --literal-pathspecs restore --staged --"
	case ipc.GitDiscardFile:
		cmd = "git --literal-pathspecs restore --worktree --"
	case ipc.GitReadWorktree, ipc.GitSaveWorktree, ipc.GitIgnorePath:
		cmd = gitText("terminalEdit")
	case ipc.GitCommitChanges:
		cmd = "git commit"
		if req.Amend {
			cmd += " --amend"
		}
		cmd += " -m " + gitShellQuote(req.Message)
	case ipc.GitSoftUndoCommit:
		cmd = gitText("terminalSoftUndo", "head", req.Token)
	}
	if strings.HasPrefix(cmd, "git ") && strings.HasSuffix(cmd, " --") {
		for _, p := range req.Paths {
			cmd += " " + gitShellQuote(string(p))
		}
		if len(req.Paths) == 0 {
			cmd += " ."
		}
	}
	b.terminalCommand = "cd " + gitShellQuote(w.inspection.git.root.Path) + "\n" + cmd
	b.terminalOpen = true
	w.invalidate()
}

func (w *Window) openGitTerminal() {
	if w.isRemoteInspectionTab() {
		if session := w.state.Session(w.view.session); session != nil {
			if tab := session.Tab(w.view.tab); tab != nil {
				w.openSSHHostTerminal(tab.HostID)
			}
		}
		return
	}
	w.fileContextAction("terminal-tab", ".", &gitSelection{})
}
