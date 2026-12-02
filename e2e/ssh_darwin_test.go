package e2e

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/client"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
	"golang.org/x/crypto/ssh"
	"golang.org/x/net/proxy"
)

func TestPodmanSSHHostedTerminal(t *testing.T) {
	if os.Getenv("OHTTY_PODMAN_SSH") == "" {
		t.Skip("set OHTTY_PODMAN_SSH=1")
	}
	podman := func(args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "podman", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("fixture Podman command failed: %v\n%s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	image := os.Getenv("OHTTY_PODMAN_IMAGE")
	if image == "" {
		image = "localhost/ohtty-phase4-sshd:fixture"
	}
	id := podman("run", "-d", "-p", "127.0.0.1::22", image, "/bin/sh", "-c",
		"set -e; id ohttyqa >/dev/null 2>&1 || adduser -D -s /bin/bash ohttyqa; echo 'ohttyqa:fixture-password' | chpasswd; mkdir -p /run/sshd; ssh-keygen -A; exec /usr/sbin/sshd -D -e -o PasswordAuthentication=yes -o PermitRootLogin=no -o AllowTcpForwarding=yes -o PermitOpen=any")
	t.Cleanup(func() {
		if t.Failed() {
			if logs, err := exec.Command("podman", "logs", id).CombinedOutput(); err == nil {
				t.Log(string(logs))
			}
		}
		_ = exec.Command("podman", "rm", "-f", id).Run()
	})
	addr := podman("port", id, "22/tcp")
	portText := strings.TrimPrefix(addr, "127.0.0.1:")
	var port int
	if _, err := fmt.Sscanf(portText, "%d", &port); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); ; {
		connection, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
		if err == nil {
			_ = connection.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
			var banner [4]byte
			n, _ := connection.Read(banner[:])
			connection.Close()
			if n > 0 && strings.Contains(string(banner[:n]), "SSH") {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("Podman sshd did not start")
		}
		time.Sleep(100 * time.Millisecond)
	}
	root, err := os.MkdirTemp("", "oh-ssh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	binary := filepath.Join(root, "ohtty")
	if output, err := exec.Command("go", "build", "-o", binary, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("fixture build: %v %s", err, output)
	}
	profile, _ := ipc.NewProfile(root)
	launch := func() (*exec.Cmd, *client.Client, <-chan struct{}) {
		t.Helper()
		cmd := exec.Command(binary, "daemon", "--data-dir", root)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stopped := make(chan struct{})
		go func() { _ = cmd.Wait(); close(stopped) }()
		t.Cleanup(func() {
			select {
			case <-stopped:
			default:
				_ = cmd.Process.Kill()
				<-stopped
			}
		})
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		for ctx.Err() == nil {
			remote, err := client.Dial(ctx, profile)
			if err == nil {
				t.Cleanup(remote.Close)
				return cmd, remote, stopped
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatal("fixture daemon was not ready")
		return nil, nil, nil
	}
	daemon, remote, stopped := launch()
	call := func(r ipc.Control) ipc.Result {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		var result ipc.Result
		connection := remote
		if ipc.InspectionCapability(r.Op) != 0 {
			var err error
			connection, err = client.Dial(ctx, profile)
			if err != nil {
				t.Fatal(err)
			}
			defer connection.Close()
		}
		if err := connection.Call(ctx, r, &result); err != nil {
			t.Fatalf("%s: %v", r.Op, err)
		}
		return result
	}
	name := "fixture"
	host := model.SSHHost{ID: name, Name: name, Host: "127.0.0.1", Port: port, User: "ohttyqa", Auth: "password", IntegrateShell: true}
	settings := call(ipc.Control{Op: "list"}).State.Settings
	settings.Notifications.Disabled = true
	settings.Notifications.CompletionSeconds = 1
	call(ipc.Control{Op: "settings", Settings: settings})
	call(ipc.Control{Op: "saveSSHHost", SSHHost: host})
	probe := ipc.Control{Op: "testSSHHost", SSHHost: host, SSHSecret: "fixture-password"}
	if err := remote.Call(t.Context(), probe, nil); err == nil || !strings.Contains(err.Error(), "主机指纹尚未信任") {
		t.Fatalf("connection probe accepted an unknown key: %v", err)
	}
	if len(call(ipc.Control{Op: "listSSHKnown"}).SSHKnown) != 0 {
		t.Fatal("connection probe persisted the unknown key")
	}
	created := call(ipc.Control{Op: "createSSHTab", Name: name})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var fixture ipc.Control
		fixture.Op = "shutdownAll"
		_ = remote.Call(ctx, fixture, nil)
	}()
	waitStage := func(stage string) model.SSHStatus {
		t.Helper()
		for deadline := time.Now().Add(9 * time.Second); time.Now().Before(deadline); {
			status := call(ipc.Control{Op: "sshStatus", SessionID: created.SessionID, PaneID: created.PaneID}).SSH
			if status.Stage == stage && (stage != "auth" || status.PromptID != 0) {
				return *status
			}
			if status.Stage == "failed" {
				t.Fatalf("fixture stage: %s", status.Message)
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("SSH stage %q did not arrive", stage)
		return model.SSHStatus{}
	}
	reply := func(stage, answer string) {
		state := waitStage(stage)
		call(ipc.Control{Op: "sshAnswer", SessionID: created.SessionID, PaneID: created.PaneID, Sequence: state.PromptID, SSHAnswers: []string{answer}})
	}
	reply("trust", "yes")
	reply("auth", "fixture-password")
	waitStage("ready")
	known := call(ipc.Control{Op: "listSSHKnown"}).SSHKnown
	if len(known) != 1 || known[0].TrustedAt == nil {
		t.Fatalf("confirmed fingerprint is missing its trust timestamp: %+v", known)
	}
	call(probe)
	if os.Getenv("OHTTY_SSH_PICKER_EVIDENCE") != "" {
		podman("exec", "--user", host.User, id, "git", "-C", "/home/"+host.User, "init", "-b", "main")
		verifySSHPicker(t, root, host, call)
		return
	}
	testRemoteAIToolOperation(t, podman, id, created, remote)
	attach := func() *client.Stream {
		t.Helper()
		stream, err := remote.Attach(t.Context(), created.PaneID, false)
		if err != nil {
			t.Fatal(err)
		}
		return stream
	}
	stream := attach()
	if _, err := stream.Write([]byte("OHTTY_TOKEN=fixture-continuity; printf 'REMOTE_%s\\n' START; printf 'FIXTURE_PID=%s\\n' \"$$\"; printf 'PID_%s\\n' READY\ncd /tmp\nsleep 3\n")); err != nil {
		t.Fatal(err)
	}
	first := requirePTYText(t, stream, "REMOTE_START", "FIXTURE_PID=", "PID_READY")
	pid := regexp.MustCompile("FIXTURE_PID=[0-9]+").FindString(first)
	if pid == "" {
		t.Fatal("the initial remote shell did not report its PID")
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		state := call(ipc.Control{Op: "list"}).State
		pane := state.Session(created.SessionID).Pane(created.PaneID)
		if pane.CurrentDir == "/tmp" && pane.CurrentDirRemote {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("remote OSC 7 directory was %q", pane.CurrentDir)
		}
		time.Sleep(40 * time.Millisecond)
	}
	for deadline := time.Now().Add(6 * time.Second); ; {
		state := call(ipc.Control{Op: "list"}).State
		event := state.Attention.Latest[created.PaneID]
		if event.Reason == model.Done && event.TabID == created.TabID && strings.Contains(event.Summary, "sleep 3") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("remote OSC 133 completion did not reach the SSH tab: %+v", event)
		}
		time.Sleep(45 * time.Millisecond)
	}
	if err := daemon.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-stopped
	_, remote, _ = launch()
	waitStage("ready")
	stream = attach()
	if _, err := stream.Write([]byte("printf 'PRESERVED=%s\\n' \"$OHTTY_TOKEN\"; printf 'AFTER_%s=%s\\n' FIXTURE_PID \"$$\"\n")); err != nil {
		t.Fatal(err)
	}
	requirePTYText(t, stream, "PRESERVED=fixture-continuity", "AFTER_"+pid)

	split := call(ipc.Control{Op: "split", SessionID: created.SessionID, PaneID: created.PaneID, Direction: model.Across})
	if tab := split.State.Session(created.SessionID).TabForPane(split.PaneID); tab == nil || tab.Kind != model.SSHTab || len(tab.Panes) != 2 {
		t.Fatal("expected a second pane in the same SSH tab")
	}
	call(ipc.Control{Op: "closePane", SessionID: created.SessionID, PaneID: split.PaneID})

	podman("pause", id)
	t.Cleanup(func() { _ = exec.Command("podman", "unpause", id).Run() })
	waitStage("reconnecting")
	podman("unpause", id)
	waitStage("ready")
	stream = attach()
	if _, err := stream.Write([]byte("printf 'AFTER_%s=%s\\n' PAUSE \"$$\"\n")); err != nil {
		t.Fatal(err)
	}
	requirePTYText(t, stream, "AFTER_PAUSE="+strings.TrimPrefix(pid, "FIXTURE_PID="))

	podman("restart", id)
	reply("auth", "fixture-password")
	waitStage("ready")
	stream = attach()
	if _, err := stream.Write([]byte("printf 'RESTARTED_%s=%s\\n' TOKEN \"$OHTTY_TOKEN\"\n")); err != nil {
		t.Fatal(err)
	}
	requirePTYText(t, stream, "已打开新 Shell", "RESTARTED_TOKEN=")

	if os.Getenv("OHTTY_PODMAN_TOOLS") != "" {
		podman("exec", "--user", "ohttyqa", id, "/bin/sh", "-c",
			"set -e; mkdir -p /home/ohttyqa/tools-fixture; cd /home/ohttyqa/tools-fixture; git init -b main; printf 'old\\n' > sample.txt; git add sample.txt; git -c user.name=Fixture -c user.email=fixture@example.invalid commit -m fixture; printf 'new\\n' > sample.txt")
		remoteToolFixture(t, call, created, root, func(remotePort int) string {
			return podman("exec", "--user", "ohttyqa", id, "sh", "-c", `printf '%s\n' fixture-request | nc -w 4 127.0.0.1 "$1"`, "sh", fmt.Sprint(remotePort))
		}, func(paused bool) {
			if paused {
				podman("pause", id)
			} else {
				podman("unpause", id)
			}
		})
	}

	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pemBlock, err := ssh.MarshalPrivateKey(privateKey, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(root, "fixture-key")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(pemBlock), 0600); err != nil {
		t.Fatal(err)
	}
	public, err := ssh.NewPublicKey(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	podman("exec", id, "/bin/sh", "-c",
		"set -e; d=/home/ohttyqa/.ssh; mkdir -p \"$d\"; chmod 700 \"$d\"; printf '%s' \"$1\" > \"$d/authorized_keys\"; chmod 600 \"$d/authorized_keys\"; chown -R ohttyqa \"$d\"",
		"fixture", string(ssh.MarshalAuthorizedKey(public)))
	keyHost := model.SSHHost{ID: "key-fixture", Name: "key-fixture", Host: "127.0.0.1", Port: port,
		User: "ohttyqa", Auth: "key", IdentityFile: keyPath}
	call(ipc.Control{Op: "saveSSHHost", SSHHost: keyHost})
	original := created
	created = call(ipc.Control{Op: "createSSHTab", Name: keyHost.ID, SessionID: original.SessionID})
	waitStage("ready")
	call(ipc.Control{Op: "closePane", SessionID: created.SessionID, PaneID: created.PaneID})

	podman("exec", id, "/bin/sh", "-c", "rm -f /etc/ssh/ssh_host_*_key /etc/ssh/ssh_host_*_key.pub; ssh-keygen -A")
	podman("restart", id)
	created = original
	for deadline := time.Now().Add(10 * time.Second); ; {
		status := call(ipc.Control{Op: "sshStatus", SessionID: created.SessionID, PaneID: created.PaneID}).SSH
		if status.Stage == "failed" {
			if !strings.Contains(status.Message, "主机指纹不匹配") || status.PromptID != 0 {
				t.Fatalf("unexpected changed key result: %+v", status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("changed server key did not block the connection")
		}
		time.Sleep(40 * time.Millisecond)
	}
	state, err := os.ReadFile(filepath.Join(root, "state.json"))
	if err != nil || strings.Contains(string(state), "fixture-password") {
		t.Fatal("password was recorded in state")
	}
}

func verifySSHPicker(t *testing.T, root string, host model.SSHHost, call func(ipc.Control) ipc.Result) {
	t.Helper()
	workspace := call(ipc.Control{Op: "create", Name: "SSH 选择器", Dir: root, Command: model.Command{Kind: model.Shell}})
	host.Name, host.Production = "Staging fixture", true
	call(ipc.Control{Op: "saveSSHHost", SSHHost: host})
	for _, appearance := range []string{"light", "dark"} {
		app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--session", workspace.SessionID, "--appearance", appearance)
		win := ohttyWindow(app)
		open := func() {
			win.Find(a11y.RoleButton, "新建标签页选项").Click()
			win.Find(a11y.RoleTextbox, "搜索 AI 工具").WaitState(a11y.Focused)
		}
		save := func(name string) {
			// Accessibility can publish the modal before its opening animation.
			time.Sleep(240 * time.Millisecond)
			win.SaveScreenshot(filepath.Join(os.Getenv("OHTTY_SSH_PICKER_EVIDENCE"), name+"-"+appearance+".png"))
		}
		open()
		win.Find(a11y.RoleButton, "SSH 主机…").Wait()
		win.Type("ssh 主机")
		win.Find(a11y.RoleButton, "SSH 主机…").WaitState(a11y.Selected)
		win.Press("Enter")
		win.Find(a11y.RoleTextbox, "搜索 SSH 主机").WaitState(a11y.Focused)
		win.Find(a11y.RoleButton, "SSH · Staging fixture").WaitState(a11y.Selected)
		save("host-list")
		win.Press("Escape")
		win.Find(a11y.RoleDialog, "选择 SSH 主机").WaitGone()
		open()
		win.Type("staging fixture")
		win.Find(a11y.RoleButton, "SSH · Staging fixture").WaitState(a11y.Selected)
		save("host-search")
		win.Press("Enter")
		win.Find(a11y.RoleDialog, "新建标签页").WaitGone()
		win.Find(a11y.RoleButton, "提交认证").Wait()
		state := call(ipc.Control{Op: "list"}).State.Session(workspace.SessionID)
		opened := state.Tab(state.ActiveTab)
		if opened == nil || opened.Kind != model.SSHTab || opened.HostID != host.ID || len(opened.Panes) == 0 {
			t.Fatalf("search did not create a workspace SSH tab: %+v", opened)
		}
		pane := opened.Panes[0].ID
		request := ipc.Control{Op: "sshStatus", SessionID: workspace.SessionID, PaneID: pane}
		status := call(request).SSH
		request.Op, request.Sequence, request.SSHAnswers = "sshAnswer", status.PromptID, []string{"fixture-password"}
		call(request)
		for deadline := time.Now().Add(6 * time.Second); ; {
			status = call(ipc.Control{Op: "sshStatus", SessionID: workspace.SessionID, PaneID: pane}).SSH
			if status.Stage == "ready" {
				break
			}
			if status.Stage == "failed" || time.Now().After(deadline) {
				t.Fatalf("SSH picker connection did not become ready: %+v", status)
			}
			time.Sleep(35 * time.Millisecond)
		}
		open()
		win.Type("远程")
		win.Find(a11y.RoleButton, "远程文件").Wait()
		win.Find(a11y.RoleButton, "远程 Git").Wait()
		save("remote-actions")
		win.Find(a11y.RoleButton, "远程 Git").Click()
		win.FindContains(a11y.RoleTab, "Git · ").WaitState(a11y.Selected)
		open()
		win.Type("远程文件")
		win.Find(a11y.RoleButton, "远程文件").WaitState(a11y.Selected)
		win.Press("Enter")
		win.FindContains(a11y.RoleTab, "远程文件 · ").WaitState(a11y.Selected)
		source := call(ipc.Control{Op: "list"}).State.Session(workspace.SessionID).Tab(opened.ID)
		dir := source.Panes[0].CurrentDir
		if dir == "" || !source.Panes[0].CurrentDirRemote {
			t.Fatalf("source SSH shell did not report its remote directory: %+v", source.Panes[0])
		}
		sourceTab := win.Find(a11y.RoleTab, host.Name+" · "+dir)
		sourceTab.Click()
		sourceTab.WaitState(a11y.Selected)
		for _, trigger := range []struct {
			name string
			run  func()
		}{
			{"button", func() { win.Find(a11y.RoleButton, "新建标签页").Click() }},
			{"shortcut", func() { win.Press("CmdOrCtrl+T") }},
		} {
			before := call(ipc.Control{Op: "list"}).State.Session(workspace.SessionID)
			trigger.run()
			for deadline := time.Now().Add(5 * time.Second); ; {
				current := call(ipc.Control{Op: "list"}).State.Session(workspace.SessionID)
				if len(current.Tabs) > len(before.Tabs) {
					tab := current.Tab(current.ActiveTab)
					if tab.Kind != model.SSHTab || tab.HostID != host.ID || len(tab.Panes) != 1 ||
						tab.Panes[0].Command.Kind != model.Shell || tab.Panes[0].CurrentDir != dir || !tab.Panes[0].CurrentDirRemote {
						t.Fatalf("%s created the wrong shell tab: %+v", trigger.name, tab)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s did not create a new SSH shell tab", trigger.name)
				}
				time.Sleep(25 * time.Millisecond)
			}
			win.Find(a11y.RoleButton, "提交认证").Wait()
			sourceTab.Click()
			sourceTab.WaitState(a11y.Selected)
		}
		app.Quit()
		updated := call(ipc.Control{Op: "list"}).State.Session(workspace.SessionID)
		var tabs []string
		for _, tab := range updated.Tabs {
			if tab.HostID == host.ID {
				tabs = append(tabs, tab.ID)
			}
		}
		call(ipc.Control{Op: "closeTabs", SessionID: workspace.SessionID, IDs: tabs})
	}
}

func testRemoteAIToolOperation(t *testing.T, podman func(...string) string, container string, source ipc.Result, remote *client.Client) {
	t.Helper()
	const prepare = `set -e
ln -s /tmp/ohtty-ai-fixture/node_modules/@openai/codex/bin/codex /usr/local/bin/codex
cat >/usr/local/bin/npm <<'SH'
#!/bin/sh
set -e
target=/tmp/ohtty-ai-fixture/node_modules/@openai/codex/bin/codex
case "$1" in
root) printf '%s\n' /tmp/ohtty-ai-fixture/node_modules ;;
install)
  mkdir -p "$(dirname "$target")"
  cat >"$target" <<'COD'
#!/bin/sh
if [ "$1" = --version ]; then printf '%s\n' 'codex 0.31.0'; else printf '%s\n' AGENT_ON_SSH; fi
COD
  chmod 755 "$target"
  printf '%s\n' TOOL_ON_SSH ;;
uninstall) rm -f "$target"; printf '%s\n' UNINSTALL_ON_SSH ;;
*) exit 2 ;;
esac
SH
chmod 755 /usr/local/bin/npm`
	podman("exec", container, "sh", "-c", prepare)
	call := func(request ipc.Control) ipc.Result {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
		defer cancel()
		var result ipc.Result
		if err := remote.Call(ctx, request, &result); err != nil {
			t.Fatalf("%s: %v", request.Op, err)
		}
		return result
	}
	request := ipc.Control{Op: "remoteAgentInventory", SessionID: source.SessionID, TabID: source.TabID, AgentName: "codex", AgentProbe: true}
	waitInventory := func(installed bool) {
		t.Helper()
		for deadline := time.Now().Add(14 * time.Second); ; {
			result := call(request)
			if result.Inventory != nil && !result.Inventory.Refreshing {
				if result.Inventory.Problem != "" {
					t.Fatal(result.Inventory.Problem)
				}
				if len(result.Agents) == 1 {
					row := result.Agents[0].Selected()
					if (row.Path != "") == installed && (!installed || row.Version == "0.31.0") {
						return
					}
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("remote inventory installed=%t: %+v", installed, result)
			}
			time.Sleep(35 * time.Millisecond)
		}
	}
	waitInventory(false)
	for _, operation := range []string{"install", "uninstall"} {
		preview := call(ipc.Control{Op: "remoteToolPreview", SessionID: source.SessionID, TabID: source.TabID,
			ToolRequest: agent.ToolRequest{AgentID: "codex", Action: operation}}).ToolPlan
		if preview == nil || preview.HostID != "fixture" {
			t.Fatalf("invalid remote confirmation: %+v", preview)
		}
		started := call(ipc.Control{Op: "toolStart", ToolPlanID: preview.ID, ToolFingerprint: preview.Fingerprint})
		for deadline := time.Now().Add(8 * time.Second); ; {
			status := call(ipc.Control{Op: "sshStatus", SessionID: source.SessionID, PaneID: started.PaneID}).SSH
			if status.Stage == "auth" && status.PromptID != 0 {
				call(ipc.Control{Op: "sshAnswer", SessionID: source.SessionID, PaneID: started.PaneID, Sequence: status.PromptID, SSHAnswers: []string{"fixture-password"}})
				break
			}
			if status.Stage == "ready" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("operation SSH host was not ready: %+v", status)
			}
			time.Sleep(35 * time.Millisecond)
		}
		stream, err := remote.Attach(t.Context(), started.PaneID, false)
		if err != nil {
			t.Fatal(err)
		}
		want := "TOOL_ON_SSH"
		if operation == "uninstall" {
			want = "UNINSTALL_ON_SSH"
		}
		requirePTYText(t, stream, want)
		stream.Close()
		waitInventory(operation == "install")
		call(ipc.Control{Op: "closeTabs", SessionID: source.SessionID, IDs: []string{started.TabID}})
	}
	call(ipc.Control{Op: "selectTab", SessionID: source.SessionID, TabID: source.TabID})
}

func remoteToolFixture(t *testing.T, call func(ipc.Control) ipc.Result, created ipc.Result, local string, readRemote func(int) string, pause func(bool)) {
	t.Helper()
	do := func(op, tabID string) ipc.Control {
		return ipc.Control{Op: op, SessionID: created.SessionID, TabID: tabID, PaneID: created.PaneID}
	}
	open := do("openRemoteTab", created.TabID)
	open.TabKind = model.SFTPTab
	files := call(open)
	if files.TabID == "" || files.Inspect.Root.Path == "" {
		t.Fatal("SFTP tab did not open")
	}
	open = do("openRemoteTab", files.TabID)
	open.TabKind = model.SFTPTab
	if !strings.HasSuffix(files.Inspect.Root.Path, "/ohttyqa") {
		t.Fatalf("fixture shell did not open in its home: %q", files.Inspect.Root.Path)
	}
	open.Inspect.Path = []byte("tools-fixture")
	files = call(open)
	list := call(do("remoteFileList", files.TabID))
	if list.Inspect.Directory == nil || !slices.ContainsFunc(list.Inspect.Directory.Entries, func(e ipc.DirectoryEntry) bool {
		return string(e.Name) == "sample.txt" && e.Size == 4 && e.Modified > 0 && e.Permissions != 0
	}) {
		t.Fatalf("SFTP listing missing fixture: %+v", list.Inspect)
	}
	request := do("remoteFileRead", files.TabID)
	request.Inspect.Path = []byte("sample.txt")
	if data := call(request).Inspect.File.Data; string(data) != "new\n" {
		t.Fatalf("SFTP preview: %q", data)
	}
	uploadPath := filepath.Join(local, "upload.txt")
	if err := os.WriteFile(uploadPath, []byte("fixture upload\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runTransfer := func(direction, name, target string) {
		t.Helper()
		request := do("remoteTransferStart", files.TabID)
		request.RemoteTool = ipc.RemoteTool{Direction: direction, Path: []byte(name), LocalPath: target}
		started := call(request)
		var id string
		for _, job := range started.Transfers {
			if job.LocalPath == target {
				id = job.ID
			}
		}
		if id == "" {
			t.Fatal("transfer was not registered")
		}
		for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); {
			for _, job := range call(do("remoteTransferList", files.TabID)).Transfers {
				if job.ID != id {
					continue
				}
				if job.State == "complete" && job.Bytes == job.Total {
					return
				}
				if job.State == "failed" {
					t.Fatalf("transfer failed: %s", job.Error)
				}
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatal("transfer timed out")
	}
	runTransfer("upload", "copy.txt", uploadPath)
	downloadPath := filepath.Join(local, "download.txt")
	runTransfer("download", "copy.txt", downloadPath)
	data, err := os.ReadFile(downloadPath)
	if err != nil || string(data) != "fixture upload\n" {
		t.Fatalf("SFTP transfer content %q, %v", data, err)
	}
	if !t.Run("cancel-and-retry", func(t *testing.T) {
		next := filepath.Join(local, "cancelled-download.txt")
		request := do("remoteTransferStart", files.TabID)
		request.RemoteTool = ipc.RemoteTool{Direction: "download", Path: []byte("copy.txt"), LocalPath: next}
		pause(true)
		resumed := false
		defer func() {
			if !resumed {
				pause(false)
			}
		}()
		var id string
		for _, job := range call(request).Transfers {
			if job.LocalPath == next {
				id = job.ID
			}
		}
		if id == "" {
			t.Fatal("missing queued transfer")
		}
		cancel := do("remoteTransferCancel", files.TabID)
		cancel.Name = id
		call(cancel)
		pause(false)
		resumed = true
		waitForJob := func(state string, old bool) {
			t.Helper()
			for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
				for _, job := range call(do("remoteTransferList", files.TabID)).Transfers {
					if job.LocalPath == next && (job.ID == id) == old && job.State == state {
						return
					}
				}
			}
			t.Fatalf("transfer never reached %q", state)
		}
		waitForJob("cancelled", true)
		if _, err := os.Stat(next); !os.IsNotExist(err) {
			t.Fatalf("cancelled target was published: %v", err)
		}
		request = do("remoteTransferRetry", files.TabID)
		request.Name = id
		call(request)
		waitForJob("complete", false)
		if contents, err := os.ReadFile(next); err != nil || string(contents) != "fixture upload\n" {
			t.Fatalf("retried target = %q, %v", contents, err)
		}
	}) {
		t.FailNow()
	}

	open = do("openRemoteTab", files.TabID)
	open.TabKind = model.GitTab
	gitTab := call(open)
	if status := call(do("gitStatus", gitTab.TabID)).Inspect.Status; status.Branch != "main" || len(status.Changes) != 2 {
		t.Fatalf("remote Git status: %+v", status)
	}
	if logs := call(do("gitLog", gitTab.TabID)).Inspect.Commits; len(logs) != 1 || logs[0].Subject != "fixture" {
		t.Fatalf("remote Git history: %+v", logs)
	}
	request = do("gitDiff", gitTab.TabID)
	request.Inspect = ipc.InspectionRequest{Path: []byte("sample.txt"), Diff: ipc.WorktreeDiff}
	diff := call(request).Inspect.Diff
	if string(diff.Before) != "old\n" || string(diff.After) != "new\n" {
		t.Fatalf("remote Git before/after: %+v", diff)
	}
	commit := call(do("gitLog", gitTab.TabID)).Inspect.Commits[0]
	request = do("gitCommitFiles", gitTab.TabID)
	request.Inspect.Commit = commit.ID
	if detail := call(request).Inspect; detail.Commit == nil || detail.Commit.Message != "fixture" || len(detail.Changes) != 1 || detail.Changes[0].Added != 1 {
		t.Fatalf("remote Git commit detail: %+v", detail)
	}
	t.Run("sftp-directory-uploads-and-batch-download", func(t *testing.T) {
		transfer := func(op, id string, tool ipc.RemoteTool) ipc.Result {
			request := do(op, files.TabID)
			request.Name, request.RemoteTool = id, tool
			return call(request)
		}
		wait := func(state, destination string) ipc.FileTransfer {
			t.Helper()
			for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
				for _, job := range transfer("remoteTransferList", "", ipc.RemoteTool{}).Transfers {
					if filepath.Base(job.Path) == destination && job.State == state {
						return job
					}
				}
			}
			t.Fatalf("%s did not reach %s: %+v", destination, state, transfer("remoteTransferList", "", ipc.RemoteTool{}).Transfers)
			return ipc.FileTransfer{}
		}
		localFolder := filepath.Join(local, "qa-directory")
		if err := os.MkdirAll(filepath.Join(localFolder, "sub"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(localFolder, "sub", "first.txt"), []byte("one"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(localFolder, "second.txt"), []byte("two"), 0600); err != nil {
			t.Fatal(err)
		}
		folder := ipc.RemoteTool{Direction: "upload", Path: []byte("qa-directory"), LocalPath: localFolder, Conflict: "ask"}
		transfer("remoteTransferStart", "", folder)
		wait("complete", "qa-directory")
		transfer("remoteTransferStart", "", folder)
		conflict := wait("conflict", "qa-directory")
		transfer("remoteTransferRetry", conflict.ID, ipc.RemoteTool{Conflict: "skip"})
		wait("skipped", "qa-directory")
		transfer("remoteTransferStart", "", folder)
		conflict = wait("conflict", "qa-directory")
		transfer("remoteTransferRetry", conflict.ID, ipc.RemoteTool{Conflict: "rename"})
		wait("complete", "qa-directory (2)")
		transfer("remoteTransferClear", "", ipc.RemoteTool{})
		if err := os.WriteFile(filepath.Join(localFolder, "sub", "first.txt"), []byte("ONE"), 0600); err != nil {
			t.Fatal(err)
		}
		transfer("remoteTransferStart", "", folder)
		conflict = wait("conflict", "qa-directory")
		transfer("remoteTransferRetry", conflict.ID, ipc.RemoteTool{Conflict: "overwrite"})
		wait("complete", "qa-directory")
		before := files.Inspect.Root.Path
		navigate := do("remoteFileNavigate", files.TabID)
		navigate.Inspect.Path = []byte("qa-directory")
		got := call(navigate)
		if got.TabID != files.TabID || got.Inspect.Root.Path != before+"/qa-directory" {
			t.Fatalf("navigation returned %+v", got.Inspect)
		}
		for _, name := range []string{"sub/first.txt", "second.txt"} {
			transfer("remoteTransferStart", "", ipc.RemoteTool{Direction: "download", Path: []byte(name), LocalPath: filepath.Join(local, filepath.Base(name))})
		}
		for name, want := range map[string]string{"first.txt": "ONE", "second.txt": "two"} {
			wait("complete", name)
			data, err := os.ReadFile(filepath.Join(local, name))
			if err != nil || string(data) != want {
				t.Fatalf("batch download %q = %q, %v", name, data, err)
			}
		}
		navigate.Inspect.Path = nil
		navigate.RemoteTool.Parents = 1
		if got := call(navigate); got.Inspect.Root.Path != before || got.TabID != files.TabID {
			t.Fatalf("parent navigation returned %+v", got.Inspect)
		}
	})

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	bind := l.Addr().(*net.TCPAddr).Port
	l.Close()
	request = do("sshForwardStart", created.TabID)
	request.ForwardRule = model.SSHForward{ID: "fixture-forward", Kind: "L", BindPort: bind, TargetHost: "127.0.0.1", TargetPort: 22}
	forwards := call(request).ForwardRules
	if len(forwards) != 1 || forwards[0].Error != "" {
		t.Fatalf("forward setup: %+v", forwards)
	}
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", bind), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var banner [4]byte
	_, err = io.ReadFull(conn, banner[:])
	conn.Close()
	if err != nil || string(banner[:]) != "SSH-" {
		t.Fatalf("forwarded SSH service did not respond: %v", err)
	}
	request.Op = "sshForwardPause"
	if rules := call(request).ForwardRules; len(rules) != 1 || !rules[0].Paused {
		t.Fatalf("paused forward state: %+v", rules)
	}
	if conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", bind), 300*time.Millisecond); err == nil {
		conn.Close()
		t.Fatal("paused forward still listens")
	}
	request.Op = "sshForwardStart"
	if rules := call(request).ForwardRules; len(rules) != 1 || rules[0].Paused || rules[0].Error != "" {
		t.Fatalf("enabled forward state: %+v", rules)
	}
	request.Op = "sshForwardStop"
	call(request)
	request.Op = "sshForwardStart"
	request.ForwardRule = model.SSHForward{ID: "fixture-dynamic", Kind: "D", BindPort: bind}
	if rules := call(request).ForwardRules; len(rules) != 1 || rules[0].Error != "" {
		t.Fatalf("dynamic forward setup: %+v", rules)
	}
	proxyDial, err := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", bind), nil, &net.Dialer{Timeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	conn, err = proxyDial.Dial("tcp", "127.0.0.1:22")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, err = io.ReadFull(conn, banner[:])
	conn.Close()
	if err != nil || string(banner[:]) != "SSH-" {
		t.Fatalf("dynamic forward did not reach the sshd fixture: %v", err)
	}
	request.Op = "sshForwardStop"
	call(request)

	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	targetResult := make(chan error, 1)
	go func() {
		connection, err := target.Accept()
		if err != nil {
			targetResult <- err
			return
		}
		defer connection.Close()
		_ = connection.SetDeadline(time.Now().Add(4 * time.Second))
		body, err := io.ReadAll(io.LimitReader(connection, 128))
		if err == nil && string(body) != "fixture-request\n" {
			err = fmt.Errorf("reverse forward target received %q", body)
		}
		if err == nil {
			_, err = io.WriteString(connection, "remote-forward\n")
		}
		targetResult <- err
	}()
	request.Op = "sshForwardStart"
	request.ForwardRule = model.SSHForward{ID: "fixture-remote", Kind: "R", BindPort: bind, TargetHost: "127.0.0.1", TargetPort: target.Addr().(*net.TCPAddr).Port}
	if rules := call(request).ForwardRules; len(rules) != 1 || rules[0].Error != "" {
		t.Fatalf("remote forward setup: %+v", rules)
	}
	if banner := readRemote(bind); banner != "remote-forward" {
		t.Fatalf("reverse forward received %q after request EOF", banner)
	}
	if err := <-targetResult; err != nil {
		t.Fatal(err)
	}
	request.Op = "sshForwardStop"
	call(request)
}
