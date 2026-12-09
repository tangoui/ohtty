package window

import (
	"context"
	"errors"
	"image"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	editortheme "github.com/tangoui/tango/ui/editor/theme"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/layout"
)

const (
	terminalPage    = "terminal"
	filesPage       = "files"
	gitPage         = "git"
	gitRefreshDelay = 250 * time.Millisecond
)

type inspectionPreference struct {
	GitChanges, GitHistory gitSelection        `json:",omitzero"`
	RespectIgnore          bool                `json:",omitempty"`
	ShowHidden             bool                `json:",omitempty"`
	NoFileWrap             bool                `json:",omitempty"`
	NoFileMinimap          bool                `json:",omitempty"`
	FilesWidth             float32             `json:",omitempty"`
	GitWidth               float32             `json:",omitempty"`
	FileTabs               *fileTabsPreference `json:",omitempty"`
	FileRoot               string              `json:",omitempty"`
	File                   []byte              `json:",omitempty"`
	RecentFileRoot         string              `json:",omitempty"`
	RecentFiles            [][]byte            `json:",omitempty"`
	Git                    gitSelection        `json:",omitzero"`
}

type gitSelection struct {
	Kind           ipc.DiffKind
	Commit         string
	Path, Previous []byte
}

type gitRefresh struct {
	version uint64
	until   time.Time
}

func (r *gitRefresh) observe(now time.Time, version uint64) time.Duration {
	if version <= r.version {
		return 0
	}
	r.version = version
	if !r.until.IsZero() {
		return 0
	}
	r.until = now.Add(gitRefreshDelay)
	return gitRefreshDelay
}

func (r *gitRefresh) reset() { r.until = time.Time{} }

type inspectionView struct {
	remoteFiles                   remoteFileView
	session, tab, directory, page string
	client                        *client.Client
	prefs                         map[string]inspectionPreference
	versionMap                    map[string]uint64
	updates                       gitRefresh
	timer                         *time.Timer
	requests                      map[string]*inspectionCall
	fileGroups                    map[filePageKey]*fileTabGroup
	files                         fileInspection
	git                           gitInspection
}

type inspectionCall struct {
	cancel context.CancelFunc
	scoped bool
}

func (w *Window) inspectionPreference() inspectionPreference {
	return w.inspection.prefs[w.view.tab]
}

func (w *Window) saveInspectionPreference(pref inspectionPreference) {
	if w.inspection.prefs == nil {
		w.inspection.prefs = make(map[string]inspectionPreference)
	}
	w.inspection.prefs[w.view.tab] = pref
	w.persistSidebar()
}

func (w *Window) updateGitVersions(versions map[string]uint64) {
	v := &w.inspection
	v.versionMap = versions
	if v.session == "" || v.session != w.view.session {
		return
	}
	version := versions[v.session]
	if version > v.updates.version {
		w.queueFileGitRefresh()
	}
	if delay := v.updates.observe(time.Now(), version); delay > 0 {
		session := v.session
		remote := w.client
		var timer *time.Timer
		timer = time.AfterFunc(delay, func() {
			w.post(func() {
				if v.session == session && v.client == remote && v.timer == timer {
					v.timer = nil
					v.updates.reset()
					w.refreshGitTabs(w.state.Session(session), true)
					if v.page == gitPage {
						w.refreshGit(false)
					}
				}
			})
		})
		v.timer = timer
	}
}

func (v *inspectionView) cancelCalls(prefix string) {
	for key, call := range v.requests {
		if len(key) >= len(prefix) && key[:len(prefix)] == prefix {
			call.cancel()
			delete(v.requests, key)
		}
	}
}

func (v *inspectionView) reset() {
	v.stopActiveDocumentRead()
	if v.timer != nil {
		v.timer.Stop()
		v.timer = nil
	}
	for key, call := range v.requests {
		if !call.scoped {
			call.cancel()
			delete(v.requests, key)
		}
	}
	v.files.closePreview()
	v.git.closeDiff()
	v.git.closeAllDiffs()
	v.git.workbench.edit.close()
	v.remoteFiles.viewer.closePreview()
	v.files, v.git = fileInspection{}, gitInspection{}
	v.remoteFiles = remoteFileView{}
}

func (w *Window) syncInspection(session *model.Session, tab *model.Tab) {
	v := &w.inspection
	page, id, directory := terminalPage, "", session.Dir
	if tab != nil {
		id = tab.ID
		if !tab.IsTerminal() {
			page, directory = string(tab.Kind), tab.Directory
		}
	}
	if v.session != session.ID || v.tab != id || v.directory != directory || v.client != w.client {
		if v.client != w.client {
			w.gitSummaries = nil
		}
		if v.page == gitPage {
			if draft := w.gitDrafts[v.git.workbench.draftKey]; draft != nil {
				draft.stopGitMessage()
			}
		}
		v.reset()
		v.client, v.session, v.tab, v.directory, v.page = w.client, session.ID, id, directory, page
		v.updates = gitRefresh{version: v.versionMap[session.ID]}
		if page == terminalPage {
			w.focusPending = true
		}
		if page == string(model.SFTPTab) {
			w.loadSFTP()
		}
		if page == gitPage {
			v.git.directory = directory
			w.refreshGit(true)
		}
	}
	if page == filesPage {
		w.syncFiles(session, tab, w.inspectionPreference())
	}
	w.refreshGitTabs(session, false)
}

type inspectionReply struct {
	transfers                []ipc.FileTransfer
	data                     *ipc.InspectionResult
	state                    *model.State
	sessionID, tabID, paneID string
	image                    image.Image
	err                      error
}

func (w *Window) requestInspection(key string, req ipc.Control, ready func(inspectionReply)) {
	w.requestInspectionProgress(key, req, nil, ready)
}

func (w *Window) requestInspectionProgress(key string, req ipc.Control, progress func([]ipc.FileMatch), ready func(inspectionReply)) {
	w.requestInspectionScoped(key, req, progress, nil, ready)
}

func (w *Window) requestInspectionScoped(key string, req ipc.Control, progress func([]ipc.FileMatch), owns func() bool, ready func(inspectionReply)) bool {
	v := &w.inspection
	if w.client == nil || w.ctx == nil || w.manager == nil ||
		w.client.Welcome.Capabilities&ipc.InspectionCapability(req.Op) == 0 {
		return false
	}
	if previous := v.requests[key]; previous != nil {
		previous.cancel()
	}
	if v.requests == nil {
		v.requests = make(map[string]*inspectionCall)
	}
	originSession, originTab := w.view.session, w.view.tab
	if req.SessionID == "" {
		req.SessionID = originSession
	}
	if req.TabID == "" {
		req.TabID = w.view.tab
	}
	if w.aiInspectionTab != nil && req.PaneID == "" && req.SessionID == w.view.session && req.TabID == w.view.tab {
		req.PaneID = w.view.pane
	}
	timeout := 6 * time.Second
	if progress != nil {
		timeout = 13 * time.Second
	}
	ctx, cancel := context.WithTimeout(w.ctx, timeout)
	call := &inspectionCall{cancel: cancel, scoped: owns != nil}
	v.requests[key] = call
	profile, remote := w.manager.profile, w.client
	go func() {
		defer cancel()
		reply := inspectionReply{}
		conn, err := client.DialWindow(ctx, profile)
		if err == nil {
			if conn.Welcome.Instance != remote.Welcome.Instance {
				err = errors.New(i18n.Text("remote.serviceRestarted"))
			} else {
				var result ipc.Result
				if req.Op == "discoverGit" {
					err = conn.DiscoverGit(ctx, req, &result, func(entry ipc.GitRepositoryEntry) {
						w.post(func() {
							if v.requests[key] == call && w.view.tab == originTab {
								w.addDiscoveredRepository(entry)
							}
						})
					})
				} else if progress != nil {
					err = conn.SearchWorkspaceFiles(ctx, req, &result, func(batch []ipc.FileMatch) {
						w.post(func() {
							if v.requests[key] == call && w.view.session == originSession && w.view.tab == originTab {
								progress(batch)
							}
						})
					})
				} else {
					err = conn.Call(ctx, req, &result)
				}
				reply.data = result.Inspect
				reply.transfers = result.Transfers
				reply.state = result.State
				reply.sessionID, reply.tabID, reply.paneID = result.SessionID, result.TabID, result.PaneID
				if err == nil && reply.data == nil {
					err = ipc.ErrProtocol
				}
				if reply.data != nil && reply.data.File != nil {
					reply.image = decodeFileImage(reply.data.File)
				}
			}
			conn.Close()
		}
		reply.err = err
		w.post(func() {
			if v.requests[key] != call {
				return
			}
			delete(v.requests, key)
			if owns != nil && owns() || owns == nil &&
				v.client == remote && w.client == remote && w.view.session == originSession && w.view.tab == originTab {
				ready(reply)
			}
		})
	}()
	return true
}

// inspectionEmpty is an inline status line. It never shrinks below its text,
// so it cannot collapse and paint over neighbouring headers or rows.
func inspectionEmpty(c *ui.Context, label string) {
	ui.Text(c, label).Secondary().Layout(layout.Shrink(0), layout.MinW(0), layout.PadVH(6, 12))
}

// inspectionPlaceholder fills the remaining space of a list or preview pane
// with a centred icon and caption.
func inspectionPlaceholder(c *ui.Context, glyph *icon.Icon, label string) {
	ui.Column(c, func() {
		ui.Icon(c, glyph).Size(28).Color(c.Theme.TextQuaternary)
		ui.Text(c, label).Size(c.Theme.FontSizeSM).Secondary()
	}, layout.Fill(), layout.MinH(0), layout.Center(), layout.Gap(8))
}

func inspectionEditorTheme(c *ui.Context) *editortheme.Theme {
	if c.Theme.Dark {
		return editortheme.Base("vs-dark")
	}
	return editortheme.Base("vs")
}
