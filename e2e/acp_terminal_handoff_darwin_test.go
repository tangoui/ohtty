package e2e

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func TestE2EQwenTerminalChatRoundTrip(t *testing.T) {
	if os.Getenv("OHTTY_REAL_QWEN_HANDOFF") != "1" {
		t.Skip("set OHTTY_REAL_QWEN_HANDOFF=1 to exercise the installed Qwen CLI with an isolated local model")
	}
	if _, err := exec.LookPath("qwen"); err != nil {
		t.Fatal(err)
	}
	testACPChatRoundTrip(t, []agent.ID{"qwen-code"}, "")
}

func TestE2EGooseTerminalChatRoundTrip(t *testing.T) {
	if os.Getenv("OHTTY_REAL_GOOSE_HANDOFF") != "1" {
		t.Skip("set OHTTY_REAL_GOOSE_HANDOFF=1 to exercise the installed Goose CLI with an isolated local model")
	}
	if _, err := exec.LookPath("goose"); err != nil {
		t.Fatal(err)
	}
	testACPChatRoundTrip(t, []agent.ID{"goose"}, "")
}

func TestE2EACPTerminalChatRoundTrip(t *testing.T) {
	if os.Getenv("OHTTY_ACP_HANDOFF_FIXTURE") != "1" {
		t.Skip("set OHTTY_ACP_HANDOFF_FIXTURE=1 to exercise the ACP terminal handoff")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	testACPChatRoundTrip(t, []agent.ID{"opencode", "qwen-code", "kimi", "copilot"}, python)
}

func testACPChatRoundTrip(t *testing.T, providers []agent.ID, python string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(t34ModelFixture))
	t.Cleanup(server.Close)
	root, err := os.MkdirTemp("/tmp", "ohtty-acp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	binary := filepath.Join(root, "ohtty")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	fixtures := filepath.Join(root, "bin")
	if python != "" {
		if err := os.Mkdir(fixtures, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", fixtures+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	for _, provider := range providers {
		t.Run(string(provider), func(t *testing.T) {
			marker := "Type your message"
			if provider == "goose" {
				marker = "Enter to send"
			}
			if python != "" {
				item, _ := agent.Lookup(provider)
				script := "#!" + python + "\n" + acpHandoffFixture
				if err := os.WriteFile(filepath.Join(fixtures, item.Program), []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
				marker = "fixture terminal"
			}
			runACPChatRoundTrip(t, root, binary, server.URL, provider, marker)
			if provider == "goose" {
				t.Run("terminal-origin", func(t *testing.T) {
					testGooseTerminalOrigin(t, filepath.Join(root, "terminal-origin"), binary, server.URL)
				})
			}
		})
	}
}

func testGooseTerminalOrigin(t *testing.T, root, binary, server string) {
	t.Helper()
	remote, call, cwd := isolatedAgentFixture(t, root, binary, server, "goose")
	created := call(ipc.Control{Op: "create", Dir: cwd, Command: model.Command{Kind: model.AgentTool, AgentName: "goose"}})
	stream, err := remote.Attach(t.Context(), created.PaneID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	screen := requirePTYTextWithin(t, stream, 20*time.Second, "Enter to send")
	native := regexp.MustCompile(`[0-9]{8}_[0-9]+`).FindString(screen)
	if native == "" {
		t.Fatalf("Goose did not show its native ID\n%s", screen)
	}
	if _, err := stream.Write([]byte("Seed a terminal session\r")); err != nil {
		t.Fatal(err)
	}
	reply, err := remote.Attach(t.Context(), created.PaneID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reply.Close()
	requirePTYTextWithin(t, reply, 20*time.Second, "fixture-ok", "Enter to send")
	request := ipc.ChatRequest{ClientID: "terminal-origin", Trusted: true, Takeover: true}
	resumed := call(ipc.Control{Op: "terminalToChat", SessionID: created.SessionID, PaneID: created.PaneID, Chat: request})
	tab := resumed.State.Session(resumed.SessionID).Tab(resumed.TabID)
	entry := resumed.State.Conversations[tab.ConversationID]
	if entry.Key.NativeID != native || entry.Owner.Surface != "chat" {
		t.Fatalf("terminal-origin handoff lost %q: %+v, problem=%s", native, entry.Owner, resumed.ChatHandoffProblem)
	}
	request.ConversationID = entry.ID
	waitT34(t, "Goose terminal history", func() bool {
		history := call(ipc.Control{Op: "chatHistory", Chat: request})
		return history.ChatHost != nil && history.ChatHost.NativeID == native && hasACPChatText(history, "fixture-ok")
	})
}

func runACPChatRoundTrip(t *testing.T, root, binary, server string, provider agent.ID, terminalMarker string) {
	t.Helper()
	remote, call, cwd := isolatedAgentFixture(t, root, binary, server, provider)
	created := call(ipc.Control{Op: "chatCreate", Dir: cwd, Chat: ipc.ChatRequest{AgentID: provider, Trusted: true}})
	tab := created.State.Session(created.SessionID).Tab(created.TabID)
	source := created.State.Conversations[tab.ConversationID]
	request := ipc.ChatRequest{ConversationID: source.ID, Generation: source.Owner.Generation, ClientID: "seed", Text: "Seed the ACP session"}
	if created.ChatHost == nil || created.ChatHost.HostPID == 0 {
		history := call(ipc.Control{Op: "chatHistory", Chat: request})
		t.Fatalf("chat host did not start: %+v", history.Chat.Events)
	}
	call(ipc.Control{Op: "chatSend", Chat: request})
	waitT34(t, "chat turn", func() bool {
		history := call(ipc.Control{Op: "chatHistory", Chat: request})
		source = call(ipc.Control{Op: "list"}).State.Conversations[tab.ConversationID]
		return history.ChatHost != nil && !history.ChatHost.Working &&
			source.Key.NativeID != "" && hasACPChatText(history, "fixture-ok")
	})
	request.ClientID = "to-terminal"
	terminal := call(ipc.Control{Op: "chatToTerminal", SessionID: created.SessionID, TabID: created.TabID, Chat: request})
	pane := terminal.State.Session(created.SessionID).Pane(terminal.PaneID)
	if pane == nil || pane.AgentID != source.Key.NativeID || pane.Status != model.Running {
		t.Fatalf("terminal did not resume %s: %+v", source.Key.NativeID, pane)
	}
	stream, err := remote.Attach(t.Context(), terminal.PaneID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	screen := requirePTYTextWithin(t, stream, 45*time.Second, "fixture-ok", terminalMarker)
	request = ipc.ChatRequest{ConversationID: source.ID, ClientID: "to-chat", Trusted: true, Takeover: true}
	resumed := call(ipc.Control{Op: "terminalToChat", SessionID: terminal.SessionID, PaneID: terminal.PaneID, Chat: request})
	entry := resumed.State.Conversations[source.ID]
	if entry.Key.NativeID != source.Key.NativeID || entry.Owner.Surface != "chat" {
		t.Fatalf("chat did not reacquire the original ID: owner=%+v problem=%q\n%s", entry.Owner, resumed.ChatHandoffProblem, screen)
	}
	waitT34(t, "replayed history", func() bool {
		history := call(ipc.Control{Op: "chatHistory", Chat: request})
		return history.ChatHost != nil && history.ChatHost.NativeID == source.Key.NativeID && hasACPChatText(history, "fixture-ok")
	})
}

const acpHandoffFixture = `
import json, os, sys, termios, tty

provider = os.path.basename(sys.argv[0])
native = "ses_0123456789ABC" if provider == "opencode" else "12345678-1234-1234-1234-123456789012"
if sys.argv[1:] == ["--help"]:
    sys.exit(0)
if sys.argv[1:] == ["--version"]:
    print("1.0.0")
    sys.exit(0)

if sys.argv[1:] in (["acp"], ["--acp"]):
    def emit(value):
        print(json.dumps({"jsonrpc": "2.0", **value}), flush=True)

    def message():
        emit({"method": "session/update", "params": {"sessionId": native,
              "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "fixture-ok"}}}})

    for line in sys.stdin:
        request = json.loads(line)
        method = request["method"]
        if method == "initialize":
            result = {"protocolVersion": 1, "agentCapabilities": {"loadSession": True}}
        elif method == "session/new":
            result = {"sessionId": native}
        elif method == "session/prompt":
            assert request["params"]["sessionId"] == native
            message()
            result = {"stopReason": "end_turn"}
        elif method == "session/load":
            assert request["params"]["sessionId"] == native
            assert os.path.isfile("released-terminal")
            message()
            result = {}
        else:
            raise AssertionError(method)
        emit({"id": request["id"], "result": result})
    sys.exit(0)

args = {
    "opencode": ["--session", native],
    "qwen": ["--resume", native],
    "kimi": ["--session", native],
    "copilot": ["--resume=" + native],
}
assert sys.argv[1:] == args[provider], sys.argv
exit_command = b"/quit" if provider == "qwen" else b"/exit"
line = "────────"
frames = {
    "opencode": ("┃\r\n┃  \r\n┃  Build · OpenCode\r\nctrl+p commands", "\x1b[4;4H"),
    "qwen": (line + "\r\n> \r\n" + line, "\x1b[4;3H"),
    "kimi": ("── input ────\r\n ", "\x1b[4;2H"),
    "copilot": (line + "\r\n❯ \r\n" + line + "\r\nInteractive · / commands · ? help", "\x1b[4;3H"),
}
original = termios.tcgetattr(0)
try:
    tty.setraw(0)
    screen, cursor = frames[provider]
    print("fixture-ok\r\nfixture terminal\r\n" + screen + cursor, end="", flush=True)
    received = b""
    while True:
        ch = os.read(0, 1)
        assert ch
        if ch == b"\r":
            assert received == exit_command, received
            open("released-terminal", "w").close()
            break
        received += ch
        os.write(1, ch)
finally:
    termios.tcsetattr(0, termios.TCSANOW, original)
`

func hasACPChatText(result ipc.Result, want string) bool {
	if result.Chat == nil {
		return false
	}
	for _, event := range result.Chat.Events {
		if event.Role == "assistant" && event.Text == want {
			return true
		}
	}
	return false
}
