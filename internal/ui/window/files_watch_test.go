package window

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/ui"
)

func TestFileTabWatchRequests(t *testing.T) {
	for _, count := range []int{1, 12} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			var group fileTabGroup
			for n := range count {
				group.commitOpen(group.planOpen(fmt.Sprintf("%d.go", n), fileFixedTab))
			}
			group.activate(group.tabs[0])
			seedWorkspaceDocument(t, &group.active.document)
			start := time.Unix(1, 0)
			group.active.document.nextCheck = start.Add(workspaceWatchInterval)
			var sent []string
			send := func(tab *fileTab) { sent = append(sent, tab.path) }
			for _, elapsed := range []time.Duration{1199, 1200, 2400, 3600} {
				group.checkDue(start.Add(elapsed*time.Millisecond), send)
			}
			if !slices.Equal(sent, []string{"0.go", "0.go", "0.go"}) {
				t.Fatalf("requests with %d tabs: %v", count, sent)
			}
		})
	}
}

func TestFileTabWatchMissingRefreshesDirectoryAndGitOnce(t *testing.T) {
	for _, parent := range []string{".", "src"} {
		t.Run(parent, func(t *testing.T) {
			profile, err := ipc.NewProfile(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			// Inspection requests register synchronously while the unstarted app
			// holds their asynchronous callbacks on its event queue.
			w := Window{
				ctx:     t.Context(),
				manager: &Manager{app: &tango.App{}, profile: profile},
				client:  &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.LocalHello().Capabilities}},
			}
			owner := filePageKey{"session", "files"}
			w.view.session, w.view.tab = owner.session, owner.tab
			group := &fileTabGroup{owner: owner, root: profile.Root}
			name := "notes.go"
			if parent != "." {
				name = parent + "/" + name
			}
			tab := group.commitOpen(group.planOpen(name, fileFixedTab))
			seedWorkspaceDocument(t, &tab.document)
			tab.document.text.Insert("draft")
			v := &w.inspection
			v.page = filesPage
			v.files.root.Path = group.root
			v.files.activeDocument = &tab.document
			v.files.directories = map[string]*ipc.Directory{
				parent: {Entries: []ipc.DirectoryEntry{{Name: []byte("notes.go")}}},
			}
			v.fileGroups = map[filePageKey]*fileTabGroup{owner: group}
			t.Cleanup(func() { v.cancelCalls("") })

			missing := inspectionReply{data: &ipc.InspectionResult{DocumentStatus: "missing"}}
			w.applyFileDocumentReply(group, tab, missing)
			key := "files:dir:" + parent
			directoryCall := v.requests[key]
			due := v.files.git.due
			if !tab.document.deleted || directoryCall == nil || len(v.requests) != 1 || due.IsZero() {
				t.Fatalf("missing reply did not request one parent directory refresh and queue Git: requests=%v, due=%v", v.requests, due)
			}
			var start time.Time
			driver := ui.NewDriver(func(c *ui.Context) {
				start = c.Now()
				w.fileGitRefresh(c)
			}, ui.DriverOptions{})
			driver.Frame()
			driver.Advance(due.Sub(start) - time.Nanosecond)
			driver.Frame()
			if v.requests["files:git-status"] != nil {
				t.Fatal("Git status bypassed the coalescing delay")
			}
			driver.Advance(time.Nanosecond)
			driver.Frame()
			if v.requests["files:git-status"] == nil || !v.files.git.due.IsZero() {
				t.Fatal("coalesced Git status did not start")
			}
			v.cancelCalls("files:git-status")
			w.applyFileDocumentReply(group, tab, missing)
			driver.Advance(workspaceWatchInterval)
			driver.Frame()
			if v.requests[key] != directoryCall || len(v.requests) != 1 || !v.files.git.due.IsZero() {
				t.Fatal("the next missing reply repeated a directory or Git refresh")
			}
		})
	}
}
