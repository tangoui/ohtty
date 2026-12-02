package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/client"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

const mockChatThread = "12345678-1234-1234-1234-123456789012"
const mockForkThread = "22345678-1234-1234-1234-123456789012"

const mockTerminalHandoff = `
def terminal_handoff(thread, prompt, exit_command):
    import os, select, termios, tty
    original = termios.tcgetattr(0)
    tty.setraw(0)
    try:
        print("FIXTURE TERMINAL "+thread, end="\r\n", flush=True)
        working = None
        command = b""
        while True:
            busy = os.path.exists("hold-terminal")
            if working != busy:
                working = busy
                screen = "Working (esc to interrupt)" if busy else prompt+" "
                print("\x1b[2J\x1b[H"+"FIXTURE TERMINAL "+thread+"\r\n"+screen, end="", flush=True)
            if not select.select([0], [], [], 0.05)[0]:
                continue
            ch = os.read(0, 1)
            if ch in (b"", b"\r"):
                assert not busy and command == exit_command, (busy, command)
                return
            assert not busy, command
            command += ch
            os.write(1, ch)
    finally:
        termios.tcsetattr(0, termios.TCSANOW, original)
`

func TestE2EAIChat(t *testing.T) {
	for _, provider := range []string{"codex", "claude"} {
		t.Run(provider, func(t *testing.T) { testAIChatRoundTrip(t, provider, aiChatTestOptions{}) })
	}
}

func TestE2EDirectChatHandoff(t *testing.T) {
	for _, provider := range []string{"codex", "claude"} {
		t.Run(provider, func(t *testing.T) { testAIChatRoundTrip(t, provider, aiChatTestOptions{handoffOnly: true}) })
	}
}

type aiChatTestOptions struct {
	handoffOnly               bool
	splitTheme, composerTheme string
}

func testAIChatRoundTrip(t *testing.T, provider string, opts aiChatTestOptions) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	root, err := os.MkdirTemp("", "oh-chat-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	if opts.splitTheme != "" {
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			t.Fatal(err)
		}
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is used by the mock CLI")
	}
	fixture := filepath.Join(root, provider)
	data := mockTerminalHandoff + `
import json,os,sys
thread="12345678-1234-1234-1234-123456789012"
fork="22345678-1234-1234-1234-123456789012"
if "resume" in sys.argv and "app-server" not in sys.argv:
    resumed = sys.argv[sys.argv.index("resume")+1]
    assert resumed in (thread,fork), sys.argv
    if resumed == thread and not os.path.exists("cleanup-terminal"):
        terminal_handoff(thread, "›", b"/quit")
    else:
        print("FIXTURE TERMINAL "+resumed,flush=True)
    sys.exit(0)
assert sys.argv[1]=="app-server",sys.argv
def emit(obj):
    print(json.dumps(obj),flush=True)
print("New version 1.7.0 is available. Run pi update",flush=True)
for line in sys.stdin:
    req=json.loads(line)
    method=req.get("method","")
    if method == "initialized":
        continue
    if not method:
        if req.get("id")==72:
            emit({"method":"turn/completed","params":{"turn":{"id":"turn","status":"completed"}}})
        continue
    if method == "thread/resume":
        assert req["params"]["threadId"] in (thread,fork), req
    result={}
    if method.startswith("thread/"):
        result={"thread":{"id":fork if method=="thread/fork" else req["params"].get("threadId",thread),"turns":[]},"model":"fixture-one","modelProvider":"local","reasoningEffort":"medium","approvalPolicy":"on-request","sandbox":{"type":"readOnly","networkAccess":False}}
    if method=="configRequirements/read":
        result={"supportsIndependentSpeedModes":True}
    if method=="model/list":
        def model(id,label,efforts,speed):
            return {"model":id,"displayName":label,"defaultReasoningEffort":efforts[0],"supportedReasoningEfforts":[{"reasoningEffort":x} for x in efforts],"serviceTiers":[{"id":"priority","name":"Fast"}] if speed else []}
        result={"data":[model("fixture-one","Fixture One",["low","medium","high","xhigh","max"],True),model("fixture-two","Fixture Two",["low"],False)]}
    if method=="turn/start":
        result={"turn":{"id":"turn"}}
    emit({"id":req["id"],"result":result})
    if method=="thread/start":
        emit({"method":"configWarning","params":{"summary":"Codex CLI 配置使用了旧的模型字段","details":"在 Codex 配置中将旧字段 default_model 改为 model。"}})
    if method=="turn/start":
        emit({"method":"item/agentMessage/delta","params":{"turnId":"turn","itemId":"assistant","delta":"FIXTURE CHAT · 我已经定位到标签切换的问题，先检查测试结果。"}})
        emit({"method":"item/completed","params":{"turnId":"turn","item":{"id":"cmd","type":"commandExecution","command":"git status --short","aggregatedOutput":"fixture tool output"}}})
        emit({"id":72,"method":"item/commandExecution/requestApproval","params":{"turnId":"turn","command":"go test ./internal/window -run TabScroll","availableDecisions":["accept","acceptForSession","decline"]}})
`
	if provider == "claude" {
		data = mockTerminalHandoff + `
import json,os,sys
thread="12345678-1234-1234-1234-123456789012"
if "--resume" in sys.argv and "-p" not in sys.argv:
    assert sys.argv[sys.argv.index("--resume")+1] == thread, sys.argv
    if not os.path.exists("cleanup-terminal"):
        terminal_handoff(thread, "❯", b"/exit")
    else:
        print("FIXTURE TERMINAL "+thread,flush=True)
    sys.exit(0)
assert "-p" in sys.argv, sys.argv
if "--resume" in sys.argv:
    assert sys.argv[sys.argv.index("--resume")+1] == thread
def emit(obj):
    print(json.dumps(obj),flush=True)
bypass="--allow-dangerously-skip-permissions" in sys.argv
if bypass:
    assert "--resume" in sys.argv, sys.argv
emit({"type":"system","subtype":"init","session_id":thread})
for line in sys.stdin:
    req=json.loads(line)
    if req.get("type")=="control_request":
        subtype=req["request"]["subtype"]
        result={}
        if subtype=="initialize":
            result={"current_permission_mode":"default","models":[{"value":"default","resolvedModel":"fixture","displayName":"Fixture"}]}
        if subtype=="set_permission_mode":
            assert bypass or req["request"]["mode"]!="bypassPermissions", req
            result={"mode":req["request"]["mode"]}
        emit({"type":"control_response","response":{"subtype":"success","request_id":req["request_id"],"response":result}})
    if req.get("type")=="user":
        emit({"type":"stream_event","event":{"delta":{"type":"text_delta","text":"FIXTURE CHAT"}}})
        emit({"type":"result","result":"fixture completed"})
`
	}
	if err = os.WriteFile(fixture, []byte("#!"+python+"\n"+data), 0700); err != nil {
		t.Fatal(err)
	}
	if provider == "codex" {
		writeCodexFixtureRollout(t, filepath.Join(root, "codex-home"), root, "Fixture chat", mockChatThread, time.Now())
	}
	binary := filepath.Join(root, "ohtty")
	if packaged := os.Getenv("OHTTY_CHAT_BINARY"); packaged != "" {
		binary = packaged
	} else if output, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, output)
	}
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	launch := func() (*exec.Cmd, *client.Client, <-chan struct{}) {
		t.Helper()
		command := exec.Command(binary, "daemon", "--data-dir", root)
		command.Env = []string{"PATH=" + root + string(os.PathListSeparator) + os.Getenv("PATH"), "HOME=" + root, "TMPDIR=" + root, "LANG=en_US.UTF-8",
			"CODEX_HOME=" + filepath.Join(root, "codex-home"), "CLAUDE_CONFIG_DIR=" + filepath.Join(root, "claude-home")}
		if opts.splitTheme != "" {
			command.Env = append(command.Env, "SHELL=/bin/zsh")
		}
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { _ = command.Wait(); close(done) }()
		t.Cleanup(func() { _ = command.Process.Kill(); <-done })
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		for ctx.Err() == nil {
			remote, err := client.Dial(ctx, profile)
			if err == nil {
				t.Cleanup(remote.Close)
				return command, remote, done
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatal("daemon did not start")
		return nil, nil, nil
	}
	call := func(remote *client.Client, req ipc.Control) ipc.Result {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
		defer cancel()
		var result ipc.Result
		if err := remote.Call(ctx, req, &result); err != nil {
			t.Fatalf("%s: %v", req.Op, err)
		}
		return result
	}
	wait := func(message string, f func() bool) {
		t.Helper()
		for end := time.Now().Add(8 * time.Second); time.Now().Before(end); {
			if f() {
				return
			}
			time.Sleep(35 * time.Millisecond)
		}
		t.Fatal(message)
	}
	daemon, remote, done := launch()
	created := call(remote, ipc.Control{Op: "chatCreate", Dir: root, Chat: ipc.ChatRequest{AgentID: agent.ID(provider), Trusted: true}})
	session, tab := created.SessionID, created.TabID
	conversation := created.State.Session(session).Tab(tab).ConversationID
	history := func(remote *client.Client) ipc.Result {
		return call(remote, ipc.Control{Op: "chatHistory", Chat: ipc.ChatRequest{ConversationID: conversation}})
	}
	var initial ipc.Result
	wait("chat did not publish its identity", func() bool {
		initial = history(remote)
		return initial.ChatHost != nil && initial.ChatHost.NativeID == mockChatThread
	})
	if initial.ChatHost == nil || initial.ChatHost.NativeID != mockChatThread {
		t.Fatalf("wrong session identity: %+v", initial.ChatHost)
	}
	if opts.splitTheme != "" {
		testChatInSplit(t, root, profile, remote, created, conversation, initial.ChatHost.Generation, opts.splitTheme)
		return
	}
	roundTrip := func(initialGeneration uint64) {
		terminal := call(remote, ipc.Control{Op: "chatToTerminal", SessionID: session, TabID: tab, Chat: ipc.ChatRequest{ConversationID: conversation, Generation: initialGeneration, ClientID: "to-terminal"}})
		appearance := "light"
		if provider == "codex" {
			appearance = "dark"
		}
		app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--session", session, "--appearance", appearance)
		win := ohttyWindow(app)
		wantTabs := len(terminal.State.Session(session).Tabs)
		generation := terminal.State.Conversations[conversation].Owner.Generation
		for round := 0; round < 2; round++ {
			waitTerminalText(t, win, "FIXTURE TERMINAL "+mockChatThread)
			if opts.handoffOnly && round == 1 {
				var stale ipc.Result
				err := remote.Call(t.Context(), ipc.Control{Op: "terminalToChat", SessionID: session, PaneID: terminal.PaneID,
					Chat: ipc.ChatRequest{ConversationID: conversation, Generation: generation - 1, Takeover: true, Trusted: true}}, &stale)
				if err == nil || !strings.Contains(err.Error(), "源终端已不再持有此对话") {
					t.Fatalf("stale terminal generation accepted: %v", err)
				}
			}
			if round == 0 {
				if provider == "codex" {
					waitTerminalText(t, win, "Working (esc to interrupt)")
				}
				win.Find(a11y.RoleRadio, "聊天").Click()
			} else {
				selected := win.FindContains(a11y.RoleTab, "").WithState(a11y.Selected)
				bounds := selected.Bounds()
				win.RightClick(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
				win.Find(a11y.RoleMenuItem, "继续用聊天").Click()
			}
			if provider == "codex" && round == 0 {
				win.FindContains(a11y.RoleText, "正在工作或等待输入").Wait()
				win.Find(a11y.RoleTextbox, "聊天消息").WaitState(a11y.Disabled)
				kept := call(remote, ipc.Control{Op: "list"}).State
				entry := kept.Conversations[conversation]
				if entry.Owner.Surface != "terminal" || entry.Owner.Generation != generation ||
					kept.Session(session).Pane(entry.Owner.Instance).Status != model.Running {
					t.Fatalf("busy takeover changed the writer: %+v", entry.Owner)
				}
				if evidence := os.Getenv("OHTTY_T40_EVIDENCE"); evidence != "" {
					win.SaveScreenshot(filepath.Join(evidence, "busy-"+appearance+".png"))
				}
				idle, err := remote.Attach(t.Context(), terminal.PaneID, false)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(filepath.Join(root, "hold-terminal")); err != nil {
					t.Fatal(err)
				}
				requirePTYText(t, idle, "› ")
				idle.Close()
				win.Find(a11y.RoleButton, "重试").Click()
			}
			win.Find(a11y.RoleRadio, "聊天").WaitState(a11y.Checked)
			if win.FindContains(a11y.RoleText, "只读历史").Count() != 0 {
				t.Fatal("chat exposed the old handoff banner")
			}
			var resumed ipc.Result
			wait("the original thread did not resume in chat", func() bool {
				resumed = history(remote)
				return resumed.ChatHost != nil && resumed.ChatHost.NativeID == mockChatThread &&
					resumed.Chat.Conversation.PendingHandoff.ID == ""
			})
			win.Find(a11y.RoleButton, "重试").WaitGone()
			editor := win.Find(a11y.RoleTextbox, "聊天消息")
			if editor.Node().States.Has(a11y.Disabled) {
				t.Fatal("chat composer remained disabled after takeover")
			}
			entry := resumed.Chat.Conversation
			state := call(remote, ipc.Control{Op: "list"}).State
			if entry.ID != conversation || entry.Owner.Generation != generation+1 ||
				len(state.Session(session).Tabs) != wantTabs || state.Session(session).Tab(tab).ConversationID != conversation ||
				state.Session(session).Pane(terminal.PaneID).Status != model.Exited {
				t.Fatalf("takeover changed identity or kept the source writer: %+v", entry)
			}
			if round == 0 && opts.handoffOnly {
				editor.Click()
				win.Type("Continue this conversation after switching")
				win.Press("Enter")
				if provider == "codex" {
					win.Find(a11y.RoleButton, "批准").Click()
				}
				win.FindContains(a11y.RoleParagraph, "FIXTURE CHAT").Wait()
				wait("the resumed chat did not finish its turn", func() bool {
					h := history(remote).ChatHost
					return h != nil && !h.Working && len(h.Pending) == 0
				})
				if provider == "codex" {
					win.Find(a11y.RoleButton, "批准").WaitGone()
					notice := win.Find(a11y.RoleButton, "关闭 CLI 提示")
					if notice.Count() > 0 {
						notice.Click()
						notice.WaitGone()
					}
				}
				if evidence := os.Getenv("OHTTY_T40_EVIDENCE"); evidence != "" {
					win.SaveScreenshot(filepath.Join(evidence, "direct-"+appearance+".png"))
				}
			}
			if round == 1 {
				if err := os.WriteFile(filepath.Join(root, "cleanup-terminal"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if round == 1 {
				win.Press("CmdOrCtrl+Shift+J")
			} else {
				win.Find(a11y.RoleRadio, "终端").Click()
			}
			win.Find(a11y.RoleRadio, "终端").WaitState(a11y.Checked)
			state = call(remote, ipc.Control{Op: "list"}).State
			entry = state.Conversations[conversation]
			if entry.Owner.Surface != "terminal" || entry.Owner.Generation != generation+2 ||
				entry.Key.NativeID != mockChatThread || len(state.Session(session).Tabs) != wantTabs {
				t.Fatalf("return to terminal changed identity: %+v", entry)
			}
			generation = entry.Owner.Generation
		}
		app.Quit()

	}
	if opts.handoffOnly {
		if provider == "codex" {
			if err := os.WriteFile(filepath.Join(root, "hold-terminal"), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		roundTrip(initial.ChatHost.Generation)
		return
	}
	if provider == "codex" {
		call(remote, ipc.Control{Op: "chatDraft", Chat: ipc.ChatRequest{ConversationID: conversation, Text: "来源：pi · 可见输出\n\nNew version 1.7.0 is available. Run pi update"}})
		capture := func(window *automation.Window, state, appearance string) {
			if evidence := os.Getenv("OHTTY_EVIDENCE"); evidence != "" {
				window.SaveScreenshot(filepath.Join(evidence, "t26-chat-"+state+"-"+appearance+".png"))
			}
		}
		open := func(appearance string) (*automation.App, *automation.Window) {
			app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--session", session, "--appearance", appearance)
			return app, ohttyWindow(app)
		}
		checkEmpty := func(window *automation.Window, appearance string) {
			window.Find(a11y.RoleTab, "新对话").WaitState(a11y.Selected)
			window.Find(a11y.RoleButton, "解释这个目录").Wait()
			window.Find(a11y.RoleButton, "移除上下文").Wait()
			window.FindContains(a11y.RoleText, "Codex CLI 配置").Wait()
			if editor := window.Find(a11y.RoleTextbox, "聊天消息"); editor.Node().Value != "" || editor.Bounds().W > 640 {
				t.Fatal("terminal output leaked into the editor or the composer is too wide")
			}
			capture(window, "empty", appearance)
		}
		if appearance := opts.composerTheme; appearance != "" {
			app := automation.LaunchOptions(t, repositoryRoot, automation.Options{
				Args: []string{"--data-dir", root, "--session", session, "--appearance", appearance},
				Env:  []string{"HOME=" + root, "CLAUDE_CONFIG_DIR=" + filepath.Join(root, "claude-home"), "CODEX_HOME=" + filepath.Join(root, "codex-home")},
			})
			checkE2EChatComposer(t, ohttyWindow(app), appearance)
			return
		}
		dark, darkWindow := open("dark")
		checkEmpty(darkWindow, "dark")
		checkE2EChatComposer(t, darkWindow, "dark")
		app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--session", session, "--appearance", "light")
		window := ohttyWindow(app)
		checkEmpty(window, "light")
		checkE2EChatComposer(t, window, "light")
		window.Find(a11y.RoleButton, "查看").Click()
		window.FindContains(a11y.RoleText, "将旧字段 default_model 改为 model").Wait()
		window.Find(a11y.RoleButton, "移除上下文").Click()
		wait("removed context was not persisted", func() bool {
			draft := history(remote).Chat.Conversation
			return draft.Draft == "" && draft.DraftContext == ""
		})
		window.Find(a11y.RoleButton, "关闭 CLI 提示").Click()
		window.FindContains(a11y.RoleText, "Codex CLI 配置").WaitGone()
		composer := window.Find(a11y.RoleTextbox, "聊天消息")
		composer.Click()
		window.Type("fixture chat through the window")
		window.Press("Shift+Enter")
		composer.WaitValue("fixture chat through the window\n")
		window.Press("Enter")
		wait("window did not submit the draft", func() bool {
			for _, event := range history(remote).Chat.Events {
				if event.Kind == "user" && strings.TrimSpace(event.Text) == "fixture chat through the window" {
					return true
				}
			}
			return false
		})
		window.FindContains(a11y.RoleTab, "fixture chat").WaitState(a11y.Selected)
		approval := window.Find(a11y.RoleButton, "批准")
		approval.Wait()
		window.Find(a11y.RoleButton, "工具调用 · git status --short").Wait()
		if window.FindContains(a11y.RoleText, "fixture tool output").Count() != 0 {
			t.Fatal("tool output was expanded by default")
		}
		capture(window, "approval", "light")
		captureComposer(t, window, "stopping", "light")
		app.Quit()
		approval = darkWindow.Find(a11y.RoleButton, "批准")
		approval.Wait()
		darkWindow.Find(a11y.RoleButton, "移除上下文").WaitGone()
		darkWindow.Find(a11y.RoleButton, "工具调用 · git status --short").Wait()
		capture(darkWindow, "approval", "dark")
		captureComposer(t, darkWindow, "stopping", "dark")
		approval.Click()
		approval.WaitGone()
		dark.Quit()
	} else {
		wait("Claude did not announce permission settings", func() bool {
			result := history(remote)
			return result.ChatHost != nil && result.ChatHost.Composer != nil && len(result.ChatHost.Composer.Permissions) > 0
		})
		if initial.ChatHost.ClaudeBypassReady {
			t.Fatal("ordinary startup already enables bypass")
		}
		selection := agent.ComposerSelection{Permission: "bypassPermissions"}
		saved := call(remote, ipc.Control{Op: "chatComposerSave", Chat: ipc.ChatRequest{ConversationID: conversation,
			Generation: initial.ChatHost.Generation, Composer: &selection, ComposerConfirmed: true}})
		choice := saved.State.Conversations[conversation]
		call(remote, ipc.Control{Op: "chatSend", Chat: ipc.ChatRequest{ConversationID: conversation,
			Generation: initial.ChatHost.Generation, Composer: &selection, ComposerRevision: choice.ComposerRevision, ClientID: "first", Text: "hello"}})
		previousGeneration := initial.ChatHost.Generation
		wait("Claude did not resume the same conversation following confirmation", func() bool {
			result := history(remote)
			return result.ChatHost != nil && result.ChatHost.ClaudeBypassReady &&
				result.ChatHost.NativeID == mockChatThread && result.ChatHost.Generation != previousGeneration
		})
		initial = history(remote)
	}
	wait("missing chat output", func() bool {
		for _, event := range history(remote).Chat.Events {
			if strings.Contains(event.Text, "FIXTURE CHAT") {
				return true
			}
		}
		return false
	})
	if err := daemon.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-done
	_, remote, _ = launch()
	next := history(remote)
	if next.ChatHost == nil || next.ChatHost.HostPID != initial.ChatHost.HostPID {
		t.Fatalf("chat host did not survive daemon crash: %+v", next.ChatHost)
	}
	if provider == "codex" {
		child := call(remote, ipc.Control{Op: "chatFork", SessionID: session, Chat: ipc.ChatRequest{ConversationID: conversation, Generation: next.ChatHost.Generation}})
		if child.SessionID != session || child.TabID == tab || child.ChatHost == nil || child.ChatHost.NativeID != mockForkThread {
			t.Fatalf("fork did not create a new provider thread in the same workspace: %+v", child)
		}
		id := child.State.Session(session).Tab(child.TabID).ConversationID
		if child.State.Conversations[id].ParentID != conversation {
			t.Fatal("fork ancestry was not saved")
		}
		call(remote, ipc.Control{Op: "chatToTerminal", SessionID: session, TabID: child.TabID, Chat: ipc.ChatRequest{ConversationID: id, Generation: child.ChatHost.Generation, ClientID: "fork-cleanup"}})
		if err := os.WriteFile(filepath.Join(root, "hold-terminal"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	roundTrip(next.ChatHost.Generation)

	if provider == "codex" {
		call(remote, ipc.Control{Op: "agentDefault", AgentName: "claude"})
		shell := call(remote, ipc.Control{Op: "createTab", SessionID: session, Command: model.Command{Kind: model.Shell}})
		count := len(shell.State.Session(session).Tabs)
		app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--session", session)
		win := ohttyWindow(app)
		term := win.Find(a11y.RoleTextbox, "Terminal").WithState(a11y.Focused)
		term.Wait()
		win.Type("printf 'FIXTURE SHELL CONTEXT\\n'")
		win.Press("Enter")
		waitTerminalText(t, win, "FIXTURE SHELL CONTEXT")
		bounds := term.Bounds()
		win.RightClick(bounds.X+bounds.W/3, bounds.Y+20)
		win.Find(a11y.RoleMenuItem, "交给 AI").Click()
		win.Find(a11y.RoleTab, "新对话").WaitState(a11y.Selected)
		win.Find(a11y.RoleButton, "信任目录并启动").Wait()
		win.Find(a11y.RoleButton, "移除上下文").Wait()
		win.Find(a11y.RoleDialog, "终端上下文").WaitGone()
		result := call(remote, ipc.Control{Op: "list"}).State
		current := result.Session(session)
		entry := result.Conversations[current.Tab(current.ActiveTab).ConversationID]
		if len(current.Tabs) != count+1 || entry.Key.AgentID != "claude" || !strings.Contains(entry.DraftContext, "FIXTURE SHELL CONTEXT") {
			t.Fatal("one shell handoff did not create exactly one draft for the remembered Agent")
		}
		app.Quit()
	}
}
