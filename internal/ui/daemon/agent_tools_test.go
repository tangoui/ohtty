package daemon

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/tango/sys/pty"
)

func TestToolOperationConfirmation(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var calls int
	d, err := Open(db, func(opt pty.Options) (Process, error) { calls++; return pty.Start(opt) })
	if err != nil {
		t.Fatal(err)
	}
	defer d.Shutdown(context.Background())
	script, body := filepath.Join(dir, "npm"), "#!/bin/sh\nexit 0\n"
	if runtime.GOOS == "windows" {
		// Windows resolves commands through PATHEXT, and npm installs itself as npm.cmd.
		script, body = filepath.Join(dir, "npm.cmd"), "@exit /b 0\r\n"
	}
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	login := filepath.Join(dir, "login")
	if err := os.WriteFile(login, []byte("#!/bin/sh\nprintf 'ohtty-login-path=%s\\n' \"$PATH\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", login)
	preview := d.previewTool(ipc.Control{Dir: dir, ToolRequest: agent.ToolRequest{AgentID: "gemini", Action: "install"}})
	if preview.Error != "" || calls != 0 || preview.ToolPlan == nil {
		t.Fatalf("preview=%+v calls=%d", preview, calls)
	}
	req := ipc.Control{ToolPlanID: preview.ToolPlan.ID, ToolFingerprint: "wrong"}
	if result := d.startTool(req); result.Error == "" || calls != 0 {
		t.Fatalf("started without fingerprint: %+v", result)
	}
	req.ToolFingerprint = preview.ToolPlan.Fingerprint
	result := d.startTool(req)
	if result.Error != "" || calls != 1 || result.TabID == "" {
		t.Fatalf("start=%+v calls=%d", result, calls)
	}
	retry := d.startTool(req)
	if retry.Error != "" || calls != 1 || retry.TabID != result.TabID {
		t.Fatalf("retry=%+v calls=%d", retry, calls)
	}
}

func TestToolOperationDoesNotReplay(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.inventory.close)
	prior := model.Pane{ID: "gone", Status: model.Running, Command: model.Command{Kind: model.ToolOperation, AgentName: "gemini", OperationID: "approved", Text: "安装 Gemini"}}
	d.profile = ipc.Profile{Root: dir}
	got, term := d.recoverPane(&model.Session{Dir: dir, ID: "s"}, prior)
	if term != nil || got.Status != model.Interrupted {
		t.Fatalf("cold operation: %+v term=%v", got, term)
	}
}

func TestRetryLegacyToolUpdate(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	previous := model.Pane{ID: "original-pane", CurrentDir: dir, Status: model.Exited, ExitCode: 7,
		Command: model.Command{Kind: model.ToolOperation, Text: "更新 Pi", AgentName: "pi", OperationID: "original-operation"}}
	tab := model.Tab{ID: "original-tab", Name: "renamed", Kind: model.TerminalTab, Root: &model.Node{PaneID: previous.ID}, Panes: []model.Pane{previous}}
	session := model.Session{ID: "session", Name: "test", Dir: dir, HostID: "local", Tabs: []model.Tab{tab}, ActiveTab: tab.ID}
	state := model.NewState()
	state.Sessions = []model.Session{session}
	if err := db.Save(state); err != nil {
		t.Fatal(err)
	}
	npm := filepath.Join(dir, "npm")
	var launches []pty.Options
	d, err := openDaemon(db, func(opt pty.Options) (Process, error) {
		launches = append(launches, opt)
		return &toolUpdateProcess{closed: make(chan struct{})}, nil
	}, ipc.Profile{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Shutdown(context.Background())
	d.planLocalTool = func(request agent.ToolRequest) (agent.ToolPlan, error) {
		instance := agent.Instance{
			AgentID: "pi", Path: filepath.Join(dir, "pi"), Source: "npm", Fingerprint: "pi-fixture",
			RealPath: filepath.Join(dir, "node_modules", "@earendil-works", "pi-coding-agent", "pi"),
		}
		return agent.PlanToolOperation(request, instance, func(program string) string {
			if program == "npm" {
				return npm
			}
			return ""
		})
	}
	target := ipc.Control{Op: "toolRetryPreview", SessionID: session.ID, TabID: tab.ID, PaneID: previous.ID}
	first := d.control(nil, nil, ipc.AgentToolsV1, target)
	second := d.control(nil, nil, ipc.AgentToolsV1, target)
	if first.ToolPlan == nil || second.ToolPlan == nil || len(launches) != 0 {
		t.Fatalf("preview started a process or failed: %s, %s, %d launches", first.Error, second.Error, len(launches))
	}
	if plan := first.ToolPlan; plan.Request.AgentID != "pi" || plan.Request.Action != "update" {
		t.Fatalf("legacy update produced a different tool operation: %+v", plan)
	}
	start := func(plan *agent.ToolPlan) ipc.Result {
		return d.control(nil, nil, ipc.AgentToolsV1, ipc.Control{Op: "toolStart", ToolPlanID: plan.ID, ToolFingerprint: plan.Fingerprint})
	}
	retried := start(first.ToolPlan)
	if retried.Error != "" || retried.TabID != tab.ID || retried.PaneID == previous.ID || len(launches) != 1 {
		t.Fatalf("retry did not replace the original pane in place: %+v, %d launches", retried, len(launches))
	}
	if launch := launches[0]; launch.Path != npm || !slices.Equal(launch.Args, []string{npm, "install", "--global", "@earendil-works/pi-coding-agent@latest"}) {
		t.Fatalf("unexpected Pi update command: %q %q", launch.Path, launch.Args)
	}
	current := retried.State.Session(session.ID)
	if len(current.Tabs) != 1 || current.Tab(tab.ID).Name != tab.Name || current.Tab(tab.ID).Root.PaneID != retried.PaneID {
		t.Fatalf("retry changed the original tab: %+v", current.Tabs)
	}
	if stale := start(second.ToolPlan); stale.Error == "" || len(launches) != 1 {
		t.Fatalf("an obsolete preview started another attempt: %+v, %d launches", stale, len(launches))
	}
}

type toolUpdateProcess struct {
	closed chan struct{}
	once   sync.Once
}

func (p *toolUpdateProcess) Read([]byte) (int, error)    { <-p.closed; return 0, io.EOF }
func (p *toolUpdateProcess) Write(b []byte) (int, error) { return len(b), nil }
func (p *toolUpdateProcess) Resize(_, _, _, _ int) error { return nil }
func (p *toolUpdateProcess) Wait() (int, error)          { <-p.closed; return 0, nil }
func (p *toolUpdateProcess) Signal(os.Signal) error      { return p.Close() }

func (p *toolUpdateProcess) Close() error {
	p.once.Do(func() { close(p.closed) })
	return nil
}
