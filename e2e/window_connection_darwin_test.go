package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
)

func TestE2EWindowAppliesSessionsWhileSubscribing(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" {
		t.Skip("set TANGO_E2E=1")
	}
	root, err := os.MkdirTemp("", "ohtty-startup-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := ipc.Listen(profile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	subscribe := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	state := model.State{SchemaVersion: 1, Revision: 1}
	state.Sessions = []model.Session{{
		ID: "session", Name: "Saved startup session", HostID: "local", Dir: filepath.Clean(root), NameMode: "manual",
		Root: &model.Node{PaneID: "pane"}, Panes: []model.Pane{{ID: "pane", Status: model.Interrupted}},
	}}
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := ipc.ServerHandshake(conn, "fixture"); err != nil {
			return
		}
		for {
			frame, err := ipc.ReadFrame(conn, ipc.MaxFrame)
			if err != nil {
				return
			}
			var request ipc.Control
			if err := ipc.Decode(frame.Payload, &request); err != nil {
				return
			}
			if request.Op == "attentionSync" {
				close(subscribe)
				<-release
			}
			var result ipc.Result
			if request.Op == "list" {
				result.State = &state
			}
			if err := ipc.WriteFrame(conn, ipc.Marshal(ipc.Response, frame.ID, 0, 0, result)); err != nil {
				return
			}
		}
	}()
	automation.Launch(t, repositoryRoot, "--data-dir", root)
	select {
	case <-subscribe:
	case <-time.After(5 * time.Second):
		t.Fatal("window did not request the optional attention subscription")
	}
	// The window saves its selected session after applying the startup
	// snapshot. This also works while the Mac's display is asleep.
	for deadline := time.Now().Add(900 * time.Millisecond); time.Now().Before(deadline); {
		var saved struct {
			Workspaces map[string]struct{ Active string }
		}
		data, _ := os.ReadFile(filepath.Join(root, "window.json"))
		if json.Unmarshal(data, &saved) == nil && saved.Workspaces["0"].Active == "session" {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("window did not apply the startup session while the optional subscription was pending")
}
