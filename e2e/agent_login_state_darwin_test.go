package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/client"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EQwenChatAuthentication(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is used by the Qwen fixture")
	}
	binary := filepath.Join(t.TempDir(), "ohtty")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-tags", "tango_dev", "-o", binary, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			root, err := os.MkdirTemp("/tmp", "ohtty-t61-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(root) })
			home, data, work := filepath.Join(root, "home"), filepath.Join(root, "data"), filepath.Join(root, "work")
			for _, dir := range []string{home, data, work} {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(root, "qwen"), []byte("#!"+python+"\n"+qwenLoginFixture), 0700); err != nil {
				t.Fatal(err)
			}
			env := []string{"HOME=" + home, "XDG_CONFIG_HOME=" + home, "XDG_DATA_HOME=" + home,
				"TMPDIR=" + root, "SHELL=/bin/zsh", "PATH=" + root + ":/usr/bin:/bin:/usr/sbin:/sbin",
				"TERM=xterm-256color", "LANG=en_US.UTF-8"}
			profile, err := ipc.NewProfile(data)
			if err != nil {
				t.Fatal(err)
			}
			service := exec.Command(binary, "daemon", "--data-dir", data)
			service.Dir, service.Env = work, env
			service.Stderr = os.Stderr
			if err := service.Start(); err != nil {
				t.Fatal(err)
			}
			stopped := make(chan struct{})
			go func() { _ = service.Wait(); close(stopped) }()
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if remote, err := client.Dial(ctx, profile); err == nil {
					_ = remote.Call(ctx, ipc.Control{Op: "shutdownAll"}, nil)
					remote.Close()
				}
				select {
				case <-stopped:
				case <-ctx.Done():
					_ = service.Process.Kill()
					<-stopped
				}
			})
			var remote *client.Client
			waitT34(t, "isolated daemon", func() bool {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				remote, err = client.Dial(ctx, profile)
				return err == nil
			})
			t.Cleanup(remote.Close)
			call := func(request ipc.Control) ipc.Result {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 38*time.Second)
				defer cancel()
				var result ipc.Result
				if err := remote.Call(ctx, request, &result); err != nil {
					t.Fatalf("%s: %v", request.Op, err)
				}
				return result
			}
			terminal := call(ipc.Control{Op: "create", Dir: work, Name: "Qwen 项目",
				Command: model.Command{Kind: model.AgentTool, AgentName: "qwen-code"}})
			app := automation.LaunchOptions(t, binary, automation.Options{Args: []string{
				"--data-dir", data, "--session", terminal.SessionID, "--appearance", appearance,
			}, Env: env})
			win := ohttyWindow(app)
			waitTerminalText(t, win, "Connect a Provider")
			win.Find(a11y.RoleRadio, "聊天").Click()
			status := win.Find(a11y.RoleText, "Qwen Code 需要登录")
			status.Wait()
			back := win.Find(a11y.RoleButton, "回到终端")
			back.Wait()
			if win.Find(a11y.RoleButton, "重试").Exists() {
				t.Fatal("login screen offered generic takeover retry")
			}
			state := call(ipc.Control{Op: "list"}).State
			pane := state.Session(terminal.SessionID).Pane(terminal.PaneID)
			if pane.Status != model.Running || state.Conversations[pane.ConversationID].Owner.Instance != pane.ID {
				t.Fatalf("login screen lost its source terminal: %+v", pane)
			}
			if evidence := os.Getenv("OHTTY_T61_EVIDENCE"); evidence != "" {
				win.SaveScreenshot(filepath.Join(evidence, "qwen-login-"+appearance+".png"))
			}
			back.Click()
			status.WaitGone()
			waitTerminalText(t, win, "Connect a Provider")

			if appearance == "light" {
				created := call(ipc.Control{Op: "chatCreate", SessionID: terminal.SessionID, Dir: work,
					Chat: ipc.ChatRequest{AgentID: "qwen-code", Trusted: true}})
				id := created.State.Session(created.SessionID).Tab(created.TabID).ConversationID
				if chat := created.State.Conversations[id]; !chat.ChatAuthRequired {
					t.Fatalf("ACP session/new did not preserve authentication failure: %+v", chat)
				}
				win.Find(a11y.RoleTab, "新对话").Last().Click()
				status.Wait()
				win.Find(a11y.RoleButton, "打开终端").Wait()

				auth := filepath.Join(work, "fixture-authenticated")
				if err := os.WriteFile(auth, nil, 0600); err != nil {
					t.Fatal(err)
				}
				win.Find(a11y.RoleButton, "登录后重试").Click()
				status.WaitGone()
				woken := call(ipc.Control{Op: "list"}).State.Conversations[id]
				if woken.ChatAuthRequired || woken.Key.NativeID != mockChatThread {
					t.Fatalf("authenticated retry did not resume chat: %+v", woken)
				}
				resumed := call(ipc.Control{Op: "chatToTerminal", SessionID: created.SessionID, TabID: created.TabID,
					Chat: ipc.ChatRequest{ConversationID: id, Generation: woken.Owner.Generation}})
				stream, err := remote.Attach(t.Context(), resumed.PaneID, false)
				if err != nil {
					t.Fatal(err)
				}
				requirePTYText(t, stream, "Type your message")
				stream.Close()
				if err := os.Remove(auth); err != nil {
					t.Fatal(err)
				}
				loaded := call(ipc.Control{Op: "terminalToChat", SessionID: created.SessionID, PaneID: resumed.PaneID,
					Chat: ipc.ChatRequest{ConversationID: id, Trusted: true, Takeover: true}})
				if chat := loaded.State.Conversations[id]; !chat.ChatAuthRequired || chat.Owner.Instance != resumed.PaneID {
					t.Fatalf("ACP session/load did not preserve authentication failure and ownership: %+v", chat)
				}
			}
		})
	}
}

const qwenLoginFixture = `
import json, os, sys, termios, tty
if sys.argv[1:] == ["--version"]:
    print("0.29.2")
elif sys.argv[1:] == ["--help"]:
    print("--acp --session-id --resume")
elif sys.argv[1:] == ["--acp"]:
    for line in sys.stdin:
        request = json.loads(line)
        response = {"jsonrpc": "2.0", "id": request["id"]}
        if request["method"] == "initialize":
            response["result"] = {"protocolVersion": 1, "agentCapabilities": {"loadSession": True}}
        else:
            assert request["method"] in ("session/new", "session/load")
            if os.path.exists("fixture-authenticated"):
                response["result"] = {"sessionId": "12345678-1234-1234-1234-123456789012"}
            else:
                response["error"] = {"code": -32000, "message": "Authentication required"}
        print(json.dumps(response), flush=True)
elif "--resume" in sys.argv:
    original = termios.tcgetattr(0)
    tty.setraw(0)
    try:
        line = "────────"
        print(line + "\r\n> Type your message\r\n" + line + "\x1b[2;3H", end="", flush=True)
        typed = b""
        while True:
            ch = os.read(0, 1)
            if ch == b"\r":
                assert typed == b"/quit", typed
                break
            assert ch
            if not typed:
                print("\x1b[K", end="", flush=True)
            typed += ch
            os.write(1, ch)
    finally:
        termios.tcsetattr(0, termios.TCSANOW, original)
else:
    tty.setraw(0)
    print("\x1b[?25l│ Connect a Provider │\r\n"
          "│ › Qwen Account with Subscription │\r\n"
          "│   QwenCloud │\r\n"
          "│   Third-party Providers │\r\n"
          "│ Terms of Services and Privacy Notice │", end="", flush=True)
    unexpected = os.read(0, 256)
    assert not unexpected, unexpected
`
