package e2e

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/cstrings"
	"github.com/ebitengine/purego/objc"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	appentry "github.com/tangoui/ohtty/internal/ui/app"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
	"howett.net/plist"
)

type notificationTarget struct {
	Session, Pane, Tab string
	Sequence           uint64
}

func TestE2ENotificationClick(t *testing.T) {
	root, _, remote := workspaceFixtureWithState(t, func(dir string) model.State {
		state := model.NewState()
		state.Conversations = map[string]model.Conversation{"fixture-conversation": {
			ID: "fixture-conversation", CWD: dir, Title: "Fixture conversation",
			Key:   model.ConversationKey{AgentID: "codex", HostID: "local", ProfileID: "fixture"},
			Owner: model.ConversationOwner{Surface: "chat", Instance: "fixture-conversation"},
		}}
		state.Sessions = []model.Session{{ID: "fixture-chat-session", Name: "Notification chat workspace",
			Dir: dir, HostID: "local", ActiveTab: "fixture-chat-tab", Tabs: []model.Tab{
				{ID: "fixture-chat-tab", Kind: model.ChatTab, ConversationID: "fixture-conversation"},
			}}}
		return state
	})
	t.Setenv("HOME", root)
	background := "1"
	if os.Getenv("OHTTY_CLICK_FOREGROUND") == "1" {
		background = "0"
	}
	t.Setenv("TANGO_LAUNCH_BACKGROUND", background)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	call := func(req ipc.Control) ipc.Result {
		t.Helper()
		var result ipc.Result
		if err := remote.Call(ctx, req, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	created := call(ipc.Control{Op: "create", Name: "Notification terminal workspace", Dir: root, Command: model.Command{Kind: model.Shell}})
	tab := call(ipc.Control{Op: "createTab", SessionID: created.SessionID, Command: model.Command{Kind: model.Shell}})
	right := call(ipc.Control{Op: "split", SessionID: created.SessionID, PaneID: tab.PaneID, Direction: model.Across})
	call(ipc.Control{Op: "selectTab", SessionID: created.SessionID, TabID: created.TabID})

	// A unique fixture bundle lets the real helper-to-main LaunchServices
	// hop run without reusing any installed application or notifications.
	bundle := filepath.Join(root, "NotificationFixture.app")
	mainProgram := writeNotificationFixtureBundle(t, bundle, "com.ohtty.test.notification."+filepath.Base(root), false)
	helper := writeNotificationFixtureBundle(t, filepath.Join(bundle, "Contents", "Helpers", "ohtty.app"),
		"com.ohtty.test.notification.helper."+filepath.Base(root), true)
	shellEnv := []string{
		"HOME=" + root, "PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"TMPDIR=" + os.TempDir(), "TANGO_LAUNCH_BACKGROUND=" + background,
	}
	build := exec.CommandContext(ctx, "go", "build", "-tags", "tango_dev", "-o", mainProgram, repositoryRoot)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build notification fixture: %v\n%s", err, out)
	}
	testProgram, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/bin/cp", testProgram, helper).CombinedOutput(); err != nil {
		t.Fatalf("copy callback fixture: %v\n%s", err, out)
	}
	var previousApp string
	if background == "0" {
		previousApp = notificationForegroundApp(t)
	}
	app := automation.LaunchOptions(t, mainProgram, automation.Options{
		Args: []string{"--data-dir", root, "--session", created.SessionID},
		Env:  shellEnv,
	})
	win := ohttyWindow(app)
	waitTerminalPanes(t, win, 1)

	click := func(target notificationTarget) {
		t.Helper()
		data, err := json.Marshal(target)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, helper, "-test.run", "^TestNotificationClickFixtureHelper$")
		cmd.Env = append(shellEnv, "OHTTY_CLICK_FIXTURE="+root, "OHTTY_CLICK_DATA="+string(data))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("simulate click: %v\n%s", err, out)
		}
	}
	openPrevious := func() {
		t.Helper()
		if err := exec.Command("/usr/bin/open", previousApp).Run(); err != nil {
			t.Errorf("restore frontmost application: %v", err)
		}
	}
	if background == "0" {
		defer openPrevious()
		openPrevious()
		waitForNotificationWindowFocus(t, app, false)
	}

	click(notificationTarget{Session: created.SessionID, Tab: tab.TabID, Pane: right.PaneID, Sequence: 999})
	waitTerminalPanes(t, win, 2)
	win.Find(a11y.RoleTextbox, "Terminal").Last().WaitState(a11y.Focused)
	if background == "0" {
		waitForNotificationWindowFocus(t, app, true)
		return
	}
	win.Find(a11y.RoleButton, "设置菜单").Click()
	win.Find(a11y.RoleMenuItem, "设置…").Click()
	win.Find(a11y.RoleButton, "返回应用").Wait()
	click(notificationTarget{Session: "fixture-chat-session", Tab: "fixture-chat-tab", Sequence: 999})
	win.Find(a11y.RoleTextbox, "聊天消息").WaitState(a11y.Focused)

	call(ipc.Control{Op: "closePane", SessionID: created.SessionID, PaneID: right.PaneID})
	click(notificationTarget{Session: created.SessionID, Tab: tab.TabID, Pane: right.PaneID, Sequence: 999})
	waitTerminalPanes(t, win, 1)
	win.Find(a11y.RoleTextbox, "Terminal").WaitState(a11y.Focused)
}

func TestNotificationClickFixtureHelper(t *testing.T) {
	root := os.Getenv("OHTTY_CLICK_FIXTURE")
	if root == "" {
		t.Skip("run by TestE2ENotificationClick")
	}
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(snapshot, data, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	d, err := daemon.Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Shutdown(t.Context()) })
	appentry.NotificationClicked(nil, d, profile, "", os.Getenv("OHTTY_CLICK_DATA"))
}

func writeNotificationFixtureBundle(t *testing.T, bundle, id string, accessory bool) string {
	t.Helper()
	name := "ohtty"
	exe := filepath.Join(bundle, "Contents", "MacOS", name)
	if err := os.MkdirAll(filepath.Dir(exe), 0700); err != nil {
		t.Fatal(err)
	}
	info, err := plist.Marshal(map[string]any{
		"CFBundleIdentifier": id, "CFBundleName": name, "CFBundleExecutable": name, "CFBundlePackageType": "APPL",
		"CFBundleVersion": "1", "LSUIElement": accessory,
	}, plist.XMLFormat)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), info, 0600); err != nil {
		t.Fatalf("write fixture bundle: %v", err)
	}
	return exe
}

func notificationForegroundApp(t *testing.T) string {
	t.Helper()
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
		t.Fatal(err)
	}
	workspace := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace"))
	front := workspace.Send(objc.RegisterName("frontmostApplication"))
	url := front.Send(objc.RegisterName("bundleURL"))
	path := cstrings.NSStringToString(url.Send(objc.RegisterName("path")))
	if path == "" {
		t.Fatal("no frontmost application to restore")
	}
	return path
}

func waitForNotificationWindowFocus(t *testing.T, app *automation.App, want bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		windows := app.Windows()
		if len(windows) == 1 && windows[0].Focused == want {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("expected single window with Focused=%v, got %+v", want, app.Windows())
}
