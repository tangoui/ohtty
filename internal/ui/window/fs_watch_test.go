package window

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/fswatch"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/input"
)

type fakeFSWatcher struct{ stops int }

func (s *fakeFSWatcher) Stop() { s.stops++ }

type fsWatchFixture struct {
	w       *Window
	d       *ui.Driver
	root    string
	started []*fakeFSWatcher
}

func newFSWatchFixture(t *testing.T, page string) *fsWatchFixture {
	t.Helper()
	profile, err := ipc.NewProfile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &Window{
		ctx: t.Context(), manager: &Manager{app: &tango.App{}, profile: profile},
		client: &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.LocalHello().Capabilities}},
		view:   selection{session: "session", tab: "tab"},
		state:  model.State{Sessions: []model.Session{{ID: "session", Tabs: []model.Tab{{ID: "tab"}}}}},
	}
	w.inspection.session, w.inspection.tab, w.inspection.page = "session", "tab", page
	root := t.TempDir()
	w.inspection.git.root.Path = root
	w.inspection.git.status = &ipc.GitStatus{Repository: true}
	w.inspection.files.root.Path = root
	w.inspection.files.directories = map[string]*ipc.Directory{".": {}, "src": {}}
	f := &fsWatchFixture{w: w, root: root}
	f.d = ui.NewDriver(w.syncFSWatch, ui.DriverOptions{Width: 40, Height: 40})
	w.fsWatch.start = func(_ string, _ fswatch.Options, _ func(fswatch.Batch)) (fswatch.Stopper, error) {
		s := &fakeFSWatcher{}
		f.started = append(f.started, s)
		return s, nil
	}
	t.Cleanup(func() {
		w.fsWatch.stop()
		w.inspection.cancelCalls("")
	})
	return f
}

func (f *fsWatchFixture) advance(d time.Duration) {
	f.d.Advance(d)
	f.d.Frame()
}

func (f *fsWatchFixture) batch(kind fsWatchKind, batch fswatch.Batch) {
	f.w.applyFSBatch(fsWatchTarget{root: f.root, kind: kind}, batch, f.d.Now())
}

func TestFSWatchTargetsLocalOnly(t *testing.T) {
	f := newFSWatchFixture(t, gitPage)
	if got := f.w.fsWatchTargets(); !slices.Equal(got, []fsWatchTarget{{f.root, fsWatchGit}}) {
		t.Fatalf("local targets = %+v", got)
	}
	f.w.state.Sessions[0].Tabs[0].HostID = "remote"
	for _, page := range []string{gitPage, filesPage} {
		f.w.inspection.page = page
		f.d.Frame()
		if got := f.w.fsWatchTargets(); len(got) != 0 || len(f.started) != 0 {
			t.Fatalf("remote %s: %v targets, %d watcher starts", page, got, len(f.started))
		}
	}
}

func TestFSWatchSharedRoot(t *testing.T) {
	f := newFSWatchFixture(t, gitPage)
	f.d.Frame()
	f.w.inspection.page = filesPage
	f.d.Frame()
	if len(f.started) != 1 || f.started[0].stops != 0 {
		t.Fatalf("switching pages recreated the shared watcher: %v", f.started)
	}
}

func TestFSWatchLinger(t *testing.T) {
	f := newFSWatchFixture(t, gitPage)
	f.d.Frame()
	f.w.inspection.page = terminalPage
	f.d.Frame()
	f.advance(500 * time.Millisecond)
	if len(f.started) != 1 || f.started[0].stops != 0 {
		t.Fatal("watcher stopped before the linger deadline")
	}
	f.w.inspection.page = gitPage
	f.d.Frame()
	f.advance(300 * time.Millisecond)
	if len(f.started) != 1 || f.started[0].stops != 0 {
		t.Fatal("watcher was not reused when the page came back")
	}
	f.w.inspection.page = terminalPage
	f.d.Frame()
	f.advance(800 * time.Millisecond)
	if f.started[0].stops != 1 {
		t.Fatal("watcher was not stopped after the linger deadline")
	}
}

func TestFSWatchGitDirForLinkedWorktree(t *testing.T) {
	base := t.TempDir()
	common := filepath.Join(base, "main", ".git")
	gitDir := filepath.Join(common, "worktrees", "w")
	root := filepath.Join(base, "linked")
	for _, dir := range []string{gitDir, root} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	relative, err := filepath.Rel(root, gitDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, pointer := range []string{gitDir, relative} {
		if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: "+pointer+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(gitDir, "commondir"), []byte("../..\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if git, shared := gitDirFor(root); git != gitDir || shared != common {
			t.Fatalf("gitDirFor(%q) = %q, %q", root, git, shared)
		}
	}
	if git, shared := gitDirFor(filepath.Dir(common)); git != "" || shared != "" {
		t.Fatalf("ordinary repository returned external Git directories: %q, %q", git, shared)
	}
}

func TestFSWatchFilesRouting(t *testing.T) {
	f := newFSWatchFixture(t, filesPage)
	f.d.Frame()
	v := &f.w.inspection
	f.batch(fsWatchFiles, fswatch.Batch{Dirs: []string{"src", "other"}, Worktree: true})
	if len(v.requests) != 1 || v.requests["files:dir:src"] == nil || v.files.git.due.IsZero() {
		t.Fatalf("expected a src refresh and queued Git refresh, got %v", v.requests)
	}
	v.cancelCalls("")
	f.batch(fsWatchFiles, fswatch.Batch{Overflow: true})
	if len(v.requests) != 2 || v.requests["files:dir:src"] == nil || v.requests["files:dir:."] == nil {
		t.Fatalf("overflow should refresh both loaded directories, got %v", v.requests)
	}
	v.cancelCalls("")
	v.files.git.due = time.Time{}
	v.files.changesOnly, v.files.git.index.repository = true, true
	f.batch(fsWatchFiles, fswatch.Batch{Overflow: true})
	if len(v.requests) != 0 || v.files.git.due.IsZero() {
		t.Fatalf("changes-only view should refresh its Git index: %v", v.requests)
	}
}

func TestFSWatchReplacedDirectoryRefreshesLoadedDescendants(t *testing.T) {
	f := newFSWatchFixture(t, filesPage)
	f.d.Frame()
	v := &f.w.inspection
	v.files.directories["src/sub"] = &ipc.Directory{}
	v.files.directories["src-other"] = &ipc.Directory{}
	f.batch(fsWatchFiles, fswatch.Batch{Dirs: []string{"."}, Files: []string{"src"}, Worktree: true})
	for _, dir := range []string{".", "src", "src/sub"} {
		if v.requests["files:dir:"+dir] == nil {
			t.Errorf("replaced directory did not refresh %q", dir)
		}
	}
	if len(v.requests) != 3 {
		t.Fatalf("unexpected requests: %v", v.requests)
	}
}

func TestFSWatchOpenFileRouting(t *testing.T) {
	f := newFSWatchFixture(t, filesPage)
	f.d.Frame()
	owner := filePageKey{"session", "tab"}
	group := &fileTabGroup{owner: owner, root: f.root}
	background := group.commitOpen(group.planOpen("src/b.go", fileFixedTab))
	background.document.nextCheck = f.d.Now().Add(workspaceWatchInterval)
	active := group.commitOpen(group.planOpen("src/a.go", fileFixedTab))
	f.w.inspection.fileGroups = map[filePageKey]*fileTabGroup{owner: group}
	f.batch(fsWatchFiles, fswatch.Batch{Files: []string{"src/b.go"}})
	if f.w.inspection.requests[activeDocumentRead] != nil || background.document.nextCheck.After(f.d.Now()) {
		t.Fatal("background edit should only mark that tab for a check")
	}
	f.batch(fsWatchFiles, fswatch.Batch{Files: []string{"src/a.go"}})
	if f.w.inspection.requests[activeDocumentRead] == nil || !active.document.loading {
		t.Fatal("active edit did not start a document check")
	}
}

func TestFSWatchGitRouting(t *testing.T) {
	f := newFSWatchFixture(t, gitPage)
	f.d.Frame()
	v := &f.w.inspection
	f.batch(fsWatchGit, fswatch.Batch{Worktree: true, Files: []string{"a.go"}})
	f.advance(250 * time.Millisecond)
	status := v.requests["git:status"]
	if status == nil || v.requests["git:log"] != nil {
		t.Fatalf("worktree refresh should request only status, got %v", v.requests)
	}
	f.batch(fsWatchGit, fswatch.Batch{GitMeta: true})
	f.advance(250 * time.Millisecond)
	if v.requests["git:status"] != status || v.requests["git:log"] != nil {
		t.Fatal("watch refresh replaced an in-flight status request")
	}
	v.cancelCalls("git:status")
	f.d.Frame()
	if v.requests["git:status"] == nil || v.requests["git:log"] == nil {
		t.Fatalf("metadata refresh should request status and history, got %v", v.requests)
	}
}

func TestFSWatchErrFallsBackToPolling(t *testing.T) {
	f := newFSWatchFixture(t, filesPage)
	f.d.Frame()
	v := &f.w.inspection
	f.batch(fsWatchFiles, fswatch.Batch{Err: errors.New("watch failed")})
	f.advance(3 * time.Second)
	if len(v.requests) != 2 || f.started[0].stops != 1 {
		t.Fatalf("polling did not refresh after a terminal error: %v", v.requests)
	}
	v.cancelCalls("")
	f.d.Inject(input.WindowFocus{Focused: false})
	f.advance(3 * time.Second)
	if len(v.requests) != 0 {
		t.Fatalf("unfocused window polled: %v", v.requests)
	}
	f.advance(54 * time.Second)
	if len(f.started) != 2 || len(v.requests) != 0 {
		t.Fatalf("expected one watch retry and no polling: starts=%d requests=%v", len(f.started), v.requests)
	}
}

func TestFSWatchFocusRegain(t *testing.T) {
	f := newFSWatchFixture(t, filesPage)
	f.d.Frame()
	f.d.Inject(input.WindowFocus{Focused: false})
	f.d.Frame()
	f.d.Inject(input.WindowFocus{Focused: true})
	f.d.Frame()
	v := &f.w.inspection
	rootCall := v.requests["files:dir:."]
	if len(v.requests) != 2 || rootCall == nil || v.requests["files:dir:src"] == nil {
		t.Fatalf("focus regain should refresh each loaded directory, got %v", v.requests)
	}
	f.d.Frame()
	if len(v.requests) != 2 || v.requests["files:dir:."] != rootCall {
		t.Fatalf("continued focus requested another refresh: %v", v.requests)
	}
}

func TestFSWatchReadyRefreshesSnapshotOnce(t *testing.T) {
	f := newFSWatchFixture(t, filesPage)
	f.d.Frame()
	root := f.w.fsWatch.roots[f.root]
	f.w.fsWatchReady(f.root, root, root.generation)
	f.d.Frame()
	v := &f.w.inspection
	call := v.requests["files:dir:."]
	if call == nil || v.requests["files:dir:src"] == nil {
		t.Fatalf("ready watch did not refresh the initial snapshot: %v", v.requests)
	}
	f.d.Frame()
	if v.requests["files:dir:."] != call {
		t.Fatal("ready watch refreshed again")
	}
}

func TestFSWatchGitPushMergesWithNativeChanges(t *testing.T) {
	f := newFSWatchFixture(t, gitPage)
	f.d.Frame()
	v := &f.w.inspection
	f.w.updateWatchGitVersions(map[string]uint64{"session": 1}, f.d.Now())
	if v.timer != nil {
		t.Fatal("local push should use the same queue as native changes")
	}
	f.advance(300 * time.Millisecond)
	f.batch(fsWatchGit, fswatch.Batch{GitMeta: true})
	f.advance(250 * time.Millisecond)
	call := v.requests["git:status"]
	if call == nil || v.requests["git:log"] == nil {
		t.Fatal("merged refresh did not request status and history")
	}
	v.cancelCalls("")
	f.advance(time.Second)
	if len(v.requests) != 0 {
		t.Fatalf("merged refresh ran a second time: %v", v.requests)
	}
}

func TestFSWatchNoiseOverflowLeavesGitAlone(t *testing.T) {
	f := newFSWatchFixture(t, gitPage)
	f.d.Frame()
	f.batch(fsWatchGit, fswatch.Batch{Overflow: true, NoiseOnly: true})
	f.advance(time.Second)
	if len(f.w.inspection.requests) != 0 {
		t.Fatalf("noise overflow triggered a Git refresh: %v", f.w.inspection.requests)
	}
}
