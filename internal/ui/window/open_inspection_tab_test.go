package window

import (
	"testing"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango"
)

// The sidebar menu selects a row and opens a Files or Git tab in one
// click. The tab bar then syncs the inspection view to the newly selected
// row, which must not cancel the open request (it once took two clicks).
func TestOpenInspectionTabSurvivesTheTabSwitchBeforeIt(t *testing.T) {
	for _, kind := range []model.TabKind{model.FilesTab, model.GitTab} {
		t.Run(string(kind), func(t *testing.T) {
			profile, err := ipc.NewProfile(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			session := model.Session{ID: "s", Dir: dir, ActiveTab: "files", Tabs: []model.Tab{
				{ID: "files", Kind: model.FilesTab, Directory: dir},
				{ID: "shell", Kind: model.TerminalTab, Root: &model.Node{PaneID: "p"}},
			}}
			// Callbacks stay queued on the unstarted app.
			w := Window{
				ctx:     t.Context(),
				manager: &Manager{app: &tango.App{}, profile: profile},
				client:  &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.LocalHello().Capabilities}},
				state:   model.State{Sessions: []model.Session{session}},
			}
			w.view.session, w.view.tab = session.ID, "files"
			w.loadCurrentTabs()
			w.syncInspection(&session, session.Tab("files"))
			t.Cleanup(func() { w.inspection.cancelCalls("") })

			// The menu: select the row, then open the tab.
			w.activateTabLocally("shell")
			w.openInspectionTab(kind, nil)
			if w.inspection.requests["tabs:open"] == nil {
				t.Fatal("open request was not sent")
			}
			// The next frame's tab bar syncs to the selected row.
			w.syncInspection(&session, session.Tab("shell"))
			if w.inspection.requests["tabs:open"] == nil {
				t.Fatal("syncing to the selected row cancelled the open request")
			}
		})
	}
}
