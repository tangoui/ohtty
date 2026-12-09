package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/tango/ui/terminal/vt"
)

func TestInspectionRootModes(t *testing.T) {
	session, other := t.TempDir(), t.TempDir()
	d := Daemon{state: model.State{Sessions: []model.Session{{
		ID: "session", Dir: session, Panes: []model.Pane{{ID: "pane", CurrentDir: other}},
	}}}}
	req := ipc.Control{Op: "listDir", SessionID: "session", PaneID: "pane"}
	root, info, err := d.openInspectionRoot(req)
	if err != nil || info.Path != other || info.Fallback != "" {
		t.Fatalf("follow root = %+v, %v", info, err)
	}
	root.Close()
	req.Inspect.UseSessionDir = true
	root, info, err = d.openInspectionRoot(req)
	if err != nil || info.Path != session {
		t.Fatalf("session root = %+v, %v", info, err)
	}
	root.Close()
	req.Inspect.UseSessionDir = false
	d.state.Sessions[0].Panes[0].CurrentDirRemote = true
	root, info, err = d.openInspectionRoot(req)
	if err != nil || info.Path != session || info.Fallback != "remote" {
		t.Fatalf("remote root = %+v, %v", info, err)
	}
	root.Close()
	req.PaneID = "other"
	if _, _, err := d.openInspectionRoot(req); err == nil {
		t.Fatal("accepted pane from another session")
	}
}

func TestGitRefreshDoesNotDependOnNotifications(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	state := model.NewState()
	state.Settings.Notifications.Disabled = true
	state.Sessions = []model.Session{{ID: "s", Name: "Fixture", HostID: "local", Dir: dir,
		Root: &model.Node{PaneID: "p"}, Panes: []model.Pane{{ID: "p", Status: model.Running, Command: model.Command{Kind: model.Shell}}}}}
	if err := db.Save(state); err != nil {
		t.Fatal(err)
	}
	d, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	d.state.Sessions[0].Panes[0].Status = model.Running
	term := &terminal{sessionID: "s", paneID: "p", instance: "fixture"}
	d.terminals["p"] = term
	d.handleTerminalEvents(term, []vt.Event{{Kind: vt.EventCommandStart}, {Kind: vt.EventCommandEnd, HasExitCode: true}})
	if d.gitVersions["s"] != 1 || len(d.state.Attention.Latest) != 0 {
		t.Fatalf("short command: versions %v, attention %+v", d.gitVersions, d.state.Attention)
	}
	report := ipc.HookReport{Agent: model.Codex, Instance: "fixture", TurnID: "one", Reason: model.Done}
	for range 2 {
		if err := d.receiveHook("s", "p", report); err != nil {
			t.Fatal(err)
		}
	}
	if d.gitVersions["s"] != 2 || d.gitVersions["other"] != 0 {
		t.Fatalf("hook versions: %v", d.gitVersions)
	}
}

func TestInspectionPathsStayInRoot(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, path := range []string{"../file", "a/../file", "/file", "C:/file", "a\x00/file"} {
		if _, err := inspectionPath([]byte(path), false); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := root.OpenRoot("escape"); err == nil {
		t.Fatal("opened escaping symlink")
	}
}

func TestResolveInspectionPathRejectsEscapingAndProtectedTargets(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile("document", []byte("value"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := root.Mkdir(".git", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".git", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	got, err := resolveInspectionPath(root, []byte("document"))
	if err != nil || string(got.Relative) != "document" || got.Directory {
		t.Fatalf("resolve = %+v %v", got, err)
	}
	for _, value := range []string{"../secret", filepath.Join(outside, "secret"), "escape/secret", "alias"} {
		if _, err := resolveInspectionPath(root, []byte(value)); err == nil {
			t.Errorf("resolved protected path %q", value)
		}
	}
}
