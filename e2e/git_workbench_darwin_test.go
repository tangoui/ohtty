package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestE2EGitWorkbench(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	cache, err := exec.Command("go", "env", "GOMODCACHE", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	modCache, buildCache, _ := strings.Cut(strings.TrimSpace(string(cache)), "\n")
	t.Setenv("GOMODCACHE", modCache)
	t.Setenv("GOCACHE", buildCache)
	t.Setenv("TANGO_LAUNCH_BACKGROUND", "0")
	isolateGitWorkbenchTools(t)
	for _, appearance := range []string{"light", "dark"} {
		for _, width := range []int{1440, 1100} {
			t.Run(fmt.Sprintf("%s-%d", appearance, width), func(t *testing.T) {
				testGitWorkbench(t, appearance, width)
			})
		}
	}
}

func isolateGitWorkbenchTools(t *testing.T) {
	t.Helper()
	tools := t.TempDir()
	for _, name := range []string{"git", "go"} {
		executable, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(executable, filepath.Join(tools, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", tools+":/usr/bin:/bin:/usr/sbin:/sbin")
	t.Setenv("SHELL", "/bin/zsh")
}

func launchGitFixtureWindow(t *testing.T, root, appearance, session, tab string) *automation.Window {
	t.Helper()
	app := automation.LaunchOptions(t, repositoryRoot, automation.Options{
		Timeout: 18 * time.Second,
		Args:    []string{"--data-dir", root, "--appearance", appearance, "--session", session, "--tab", tab},
	})
	return ohttyWindow(app)
}

func testGitWorkbench(t *testing.T, appearance string, width int) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("SSH_AUTH_SOCK", "")
	t.Setenv("OHTTY_E2E_WINDOW_WIDTH", fmt.Sprint(width))
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	t.Setenv("OPENAI_API_KEY", "")
	provider := filepath.Join(home, "fixture-claude")
	root, d, direct := workspaceFixtureWithState(t, func(string) model.State {
		state := model.NewState()
		if err := json.Unmarshal([]byte(`{"gitCommitAI":{"provider":"claude"}}`), &state.Settings); err != nil {
			t.Fatal(err)
		}
		state.Settings.AgentPaths = map[agent.ID]string{"claude": provider}
		return state
	})
	repo := filepath.Join(home, "review")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", repo}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const sample = "review.go"
	const base = "package review\n\nvar Subject = \"base\"\n"
	const staged = "package review\n\nvar Subject = \"staged\"\n"
	const local = "package review\n\nvar Subject = \"working\"\nvar Extra = true\n"
	git("init", "-b", "feature/deliberately-long-branch-name-for-workbench")
	git("config", "user.name", "Fixture")
	git("config", "user.email", "workbench@example.invalid")
	git("config", "commit.gpgSign", "false")
	for i := range 31 {
		write("history.txt", fmt.Sprintf("History revision %02d\n", i))
		git("add", "history.txt")
		git("commit", "-m", fmt.Sprintf("Earlier fixture commit %02d", i))
	}
	write(sample, base)
	write("rename-before.go", "package review\n\nvar Rename = 1\n")
	git("add", ".")
	git("commit", "-m", "Seed the workbench")
	git("mv", "rename-before.go", "rename-after-with-a-long-filename.go")
	write(sample, staged)
	git("add", sample)
	write(sample, local)
	write("untracked.txt", "fixture new file\n")
	write("large.txt", strings.Repeat("large fixture contents\n", 160_000))
	var imageData bytes.Buffer
	tile := image.NewRGBA(image.Rect(0, 0, 96, 64))
	for y := range 64 {
		for x := range 96 {
			tile.SetRGBA(x, y, color.RGBA{R: uint8(45 + x), G: uint8(70 + y), B: 200, A: 255})
		}
	}
	if err := png.Encode(&imageData, tile); err != nil {
		t.Fatal(err)
	}
	write("image.png", imageData.String())
	const conflictPath = "fixture-conflict.go"
	write(conflictPath, "<<<<<<< ours\nvar Branch = 1\n=======\nvar Branch = 2\n>>>>>>> theirs\n")
	blob := strings.TrimSpace(git("hash-object", "-w", sample))
	addConflict := exec.CommandContext(t.Context(), "git", "-C", repo, "update-index", "--index-info")
	addConflict.Stdin = strings.NewReader(fmt.Sprintf("100644 %s 1\t%s\n100644 %s 2\t%s\n100644 %s 3\t%s\n", blob, conflictPath, blob, conflictPath, blob, conflictPath))
	if out, err := addConflict.CombinedOutput(); err != nil {
		t.Fatalf("prepare conflict: %v, %s", err, out)
	}
	hookDir := filepath.Join(repo, ".git", "hooks")
	hook := filepath.Join(hookDir, "commit-msg")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'fixture hook rejected this message' >&2\nexit 3\n"), 0700); err != nil {
		t.Fatal(err)
	}
	providerScript := `#!/bin/sh
if [ "$1" = auth ]; then
  printf '%s\n' '{"loggedIn":true}'
  exit
fi
cat > /dev/null
if [ -f "$HOME/fixture-auth-failure" ]; then
  printf '%s\n' 'unexpected status 401' >&2
  exit 1
fi
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Review staged changes"}}}'
sleep 12
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":" and improve the workbench"}}}'
`
	if err := os.WriteFile(provider, []byte(providerScript), 0700); err != nil {
		t.Fatal(err)
	}
	if got := d.State().Settings.AgentPaths["claude"]; got != provider {
		t.Fatalf("unexpected provider executable %q", got)
	}
	var result ipc.Result
	if err := direct.Call(t.Context(), ipc.Control{Op: "create", Dir: repo, Name: "工作台验收", Command: model.Command{Kind: model.Shell}}, &result); err != nil {
		t.Fatal(err)
	}
	var gitTab ipc.Result
	if err := direct.Call(t.Context(), ipc.Control{Op: "openInspectionTab", SessionID: result.SessionID,
		TabKind: model.GitTab, Inspect: ipc.InspectionRequest{UseSessionDir: true}}, &gitTab); err != nil {
		t.Fatal(err)
	}
	win := launchGitFixtureWindow(t, root, appearance, result.SessionID, gitTab.TabID)
	win.FindContains(a11y.RoleTab, "Git").Click()

	tabs := []string{"改动", "历史", "分支", "储藏"}
	var right float32
	for _, label := range tabs {
		rect := win.Find(a11y.RoleRadio, label).Bounds()
		if rect.W < 18 || rect.H < 18 || rect.X+1 < right {
			t.Errorf("workbench view %q overlaps or is clipped: %+v", label, rect)
		}
		right = rect.X + rect.W
	}
	win.Find(a11y.RoleSeparator, "Git 文件与差异").Wait()
	composer := win.Find(a11y.RoleTextbox, "提交说明")
	stage := win.Find(a11y.RoleCheckbox, "暂存 "+sample)
	selection := win.Find(a11y.RoleButton, "worktree M "+sample)
	selection.Click()
	capture := func(scene string) {
		t.Helper()
		data := win.Screenshot()
		info, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || (info.Width != width && info.Width != 2*width) {
			t.Fatalf("scene %s requested %d px: screenshot %dx%d, %v", scene, width, info.Width, info.Height, err)
		}
		t.Logf("%s screenshot %dx%d; four view controls end at %.1f", scene, info.Width, info.Height, right)
		if dir := os.Getenv("OHTTY_T64_EVIDENCE"); dir != "" {
			name := fmt.Sprintf("%s-%s-%d.png", scene, appearance, width)
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	diff := win.Find(a11y.RoleGroup, "Git 差异")
	diff.Wait()
	if box := composer.Bounds(); box.W < 150 || box.H < 42 {
		t.Errorf("composer clipped: %+v", box)
	}
	win.Find(a11y.RoleButton, "worktree U "+conflictPath).Wait()
	capture("changes")
	git("update-index", "--force-remove", "--", conflictPath)
	if err := os.Remove(filepath.Join(repo, conflictPath)); err != nil {
		t.Fatal(err)
	}
	history := win.Find(a11y.RoleRadio, "历史")
	history.ClickPointer()
	history.WaitState(a11y.Checked)
	win.Find(a11y.RoleButton, "加载更多提交").Wait()
	seed := win.Find(a11y.RoleButton, "Seed the workbench")
	seed.Click()
	seed.WaitState(a11y.Selected)
	win.Find(a11y.RoleText, "2 个文件").Wait()
	capture("history")
	changes := win.Find(a11y.RoleRadio, "改动")
	changes.ClickPointer()
	changes.WaitState(a11y.Checked)
	selection.Click()
	win.Find(a11y.RoleButton, "选择行").Click()
	win.Find(a11y.RoleCheckbox, "+var Extra = true").Click()
	win.Find(a11y.RoleButton, "应用所选行").Click()
	waitT34(t, "selected line staged", func() bool {
		return git("show", ":"+sample) == staged+"var Extra = true\n"
	})
	stage.Click()
	waitT34(t, "worktree file staged", func() bool { return git("show", ":"+sample) == local })
	write(sample, local+"\n// external worktree change\n")
	win.Find(a11y.RoleButton, "刷新 Git").Click()
	selection.Click()
	win.Find(a11y.RoleButton, "编辑").Click()
	worktreeEditor := win.Find(a11y.RoleTextbox, "工作区文件编辑器")
	worktreeEditor.Click()
	win.Press("CmdOrCtrl+End")
	win.Type("// editor fixture")
	write(sample, local+"\n// external worktree change\n// replacement\n")
	win.Press("CmdOrCtrl+S")
	reload := win.Find(a11y.RoleButton, "重新载入")
	waitT34(t, "external edit conflict", func() bool {
		if reload.Exists() {
			return true
		}
		save := win.Locate(automation.Query{Role: "button", Name: "保存", States: []string{"!disabled"}})
		if save.Exists() {
			save.ClickPointer()
		}
		return false
	})
	reload.Click()
	win.WaitGone(reload)
	worktreeEditor.Wait()
	win.Find(a11y.RoleButton, "取消").Click()
	win.WaitGone(worktreeEditor)
	discard := win.Locate(automation.Query{Role: "button", Name: "撤销改动", States: []string{"!disabled"}})
	discard.ClickPointer()
	win.Find(a11y.RoleButton, "确认").Click()
	restore := win.Find(a11y.RoleButton, "恢复")
	restore.Wait()
	win.Find(a11y.RoleButton, "⋯").Click()
	win.Find(a11y.RoleMenuItem, "最近撤销").Click()
	win.Find(a11y.RoleDialog, "最近撤销").Wait()
	capture("recent-undo")
	win.Press("Escape")
	restore.Click()
	waitT34(t, "restored worktree change", func() bool {
		data, _ := os.ReadFile(filepath.Join(repo, sample))
		return bytes.Contains(data, []byte("external worktree change"))
	})

	generate := win.Locate(automation.Query{Role: "button", Name: "AI 生成", States: []string{"!disabled"}})
	waitT34(t, "AI generation started", func() bool {
		if generate.Exists() && !win.Find(a11y.RoleButton, "停止生成").Exists() {
			generate.ClickPointer()
		}
		return win.Find(a11y.RoleButton, "停止生成").Exists() || composer.Value() != ""
	})
	composer.WaitValue("Review staged changes")
	win.Find(a11y.RoleButton, "停止生成").Click()
	if appearance == "light" && width == 1100 {
		marker := filepath.Join(home, "fixture-auth-failure")
		if err := os.WriteFile(marker, nil, 0600); err != nil {
			t.Fatal(err)
		}
		generate.ClickPointer()
		notice := win.Find(a11y.RoleText, "请在终端运行 claude auth login 登录，再试一次。").Bounds()
		amend := win.Find(a11y.RoleCheckbox, "修改上次").Bounds()
		if notice.Y < amend.Y+amend.H {
			t.Fatalf("AI notice is not below the amend row: notice=%+v amend=%+v", notice, amend)
		}
		if dir := os.Getenv("OHTTY_T64_AI_EVIDENCE"); dir != "" {
			win.Move(4, 4)
			win.SaveScreenshot(filepath.Join(dir, "ai-message-login-light-1100.png"))
		}
		if err := os.Remove(marker); err != nil {
			t.Fatal(err)
		}
	}
	composer.Click()
	win.Press("CmdOrCtrl+A")
	win.Type("Fixture commit for hook")
	win.Press("CmdOrCtrl+Enter")
	win.Find(a11y.RoleText, "提交被 Git hook 拒绝").Wait()
	capture("commit-hook")
	win.Find(a11y.RoleButton, "重试").Click()
	win.Find(a11y.RoleButton, "确认").Click()
	win.Find(a11y.RoleText, "fixture hook rejected this message").Wait()
	skipHooks := win.Locate(automation.Query{Role: "button", Name: "跳过 hooks 提交", States: []string{"!disabled"}})
	skipHooks.Click()
	win.Find(a11y.RoleButton, "确认").Click()
	waitT34(t, "committed with an explicit hook bypass", func() bool {
		return strings.TrimSpace(git("log", "-1", "--format=%s")) == "Fixture commit for hook"
	})
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	amend := win.Locate(automation.Query{Role: "checkbox", Name: "修改上次", States: []string{"!disabled"}})
	amend.Click()
	composer.WaitValue("Fixture commit for hook\n")
	composer.Click()
	win.Press("CmdOrCtrl+A")
	win.Type("Amended fixture commit")
	win.Find(a11y.RoleButton, "修改上次提交").Click()
	waitT34(t, "amended commit", func() bool {
		return strings.TrimSpace(git("log", "-1", "--format=%s")) == "Amended fixture commit"
	})
	win.Find(a11y.RoleButton, "没有暂存的改动").Wait()
	win.Find(a11y.RoleButton, "⋯").Click()
	win.Find(a11y.RoleMenuItem, "撤回上次提交").Click()
	win.Find(a11y.RoleButton, "确认").Click()
	waitT34(t, "soft undo preserved staged content", func() bool {
		return strings.TrimSpace(git("log", "-1", "--format=%s")) == "Seed the workbench" && git("show", ":"+sample) == local
	})
	disabled := d.State().Settings
	if err := json.Unmarshal([]byte(`{"gitCommitAI":{"disabled":true}}`), &disabled); err != nil {
		t.Fatal(err)
	}
	if err := d.SetSettings(disabled); err != nil {
		t.Fatal(err)
	}
	win.WaitGone(win.Find(a11y.RoleButton, "AI 生成"))
	testGitWorkbenchSSH(t, appearance, width, repo)
}

func testGitWorkbenchSSH(t *testing.T, appearance string, width int, repo string) {
	t.Helper()
	modern := new(atomic.Bool)
	address, key := serveGitWorkbenchSSH(t, repo, modern)
	dataDir, err := os.MkdirTemp("", "ohtty-git-ssh-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dataDir) })
	line := knownhosts.Line([]string{knownhosts.Normalize(address.String())}, key)
	if err := os.WriteFile(filepath.Join(dataDir, "ssh-known-hosts"), []byte(line+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	profile, err := ipc.NewProfile(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	app := automation.Launch(t, repositoryRoot, "--data-dir", dataDir, "--appearance", appearance)
	win := ohttyWindow(app)
	var conn *client.Client
	waitT34(t, "remote desktop daemon", func() bool {
		conn, err = client.Dial(t.Context(), profile)
		return err == nil
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_ = conn.Call(ctx, ipc.Control{Op: "shutdownAll"}, nil)
		conn.Close()
	})
	call := func(request ipc.Control) ipc.Result {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		var result ipc.Result
		if err := conn.Call(ctx, request, &result); err != nil {
			t.Fatalf("fixture %s: %v", request.Op, err)
		}
		return result
	}
	state := call(ipc.Control{Op: "list"}).State
	settings := state.Settings
	settings.Language = "zh-CN"
	call(ipc.Control{Op: "settings", Settings: settings})
	host := model.SSHHost{ID: "workbench-ssh", Name: "Workbench SSH", Host: "127.0.0.1", Port: address.Port,
		User: "fixture", Auth: "password", DefaultDir: repo, DisableReconnect: true}
	call(ipc.Control{Op: "saveSSHHost", SSHHost: host})
	terminal := call(ipc.Control{Op: "createSSHTab", Name: host.ID})
	waitT34(t, "SSH fixture authentication", func() bool {
		status := call(ipc.Control{Op: "sshStatus", SessionID: terminal.SessionID, PaneID: terminal.PaneID}).SSH
		switch status.Stage {
		case "trust":
			call(ipc.Control{Op: "sshAnswer", SessionID: terminal.SessionID, PaneID: terminal.PaneID, Sequence: status.PromptID, SSHAnswers: []string{"yes"}})
		case "auth":
			if status.PromptID != 0 {
				call(ipc.Control{Op: "sshAnswer", SessionID: terminal.SessionID, PaneID: terminal.PaneID, Sequence: status.PromptID, SSHAnswers: []string{"fixture-password"}})
			}
		case "ready":
			return true
		case "failed":
			t.Fatalf("SSH fixture failed: %s", status.Message)
		}
		return false
	})
	call(ipc.Control{Op: "openRemoteTab", SessionID: terminal.SessionID, TabID: terminal.TabID, PaneID: terminal.PaneID, TabKind: model.GitTab})
	win.FindContains(a11y.RoleTab, "Git · ").Click()
	legacy := win.FindContains(a11y.RoleText, "远端 Git 工作台为只读")
	legacy.Wait()
	if dir := os.Getenv("OHTTY_T64_EVIDENCE"); dir != "" {
		win.SaveScreenshot(filepath.Join(dir, fmt.Sprintf("ssh-read-only-%s-%d.png", appearance, width)))
	}
	checkbox := win.Find(a11y.RoleCheckbox, "暂存 untracked.txt")
	checkbox.Click()
	dialog := win.Find(a11y.RoleDialog, "在终端中运行")
	dialog.Wait()
	win.FindContains(a11y.RoleText, "git --literal-pathspecs add -A -- 'untracked.txt'").Wait()
	win.Press("Escape")
	modern.Store(true)
	win.Find(a11y.RoleButton, "刷新 Git").Click()
	win.WaitGone(legacy)
	checkbox.Click()
	win.Find(a11y.RoleCheckbox, "取消暂存 untracked.txt").Wait()
	cmd := exec.CommandContext(t.Context(), "git", "-C", repo, "show", ":untracked.txt")
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "fixture new file\n" {
		t.Fatalf("remote index: %q, %v", out, err)
	}
}

func serveGitWorkbenchSSH(t *testing.T, repo string, modern *atomic.Bool) (*net.TCPAddr, ssh.PublicKey) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if conn.User() == "fixture" && string(password) == "fixture-password" {
				return nil, nil
			}
			return nil, errors.New("invalid fixture credentials")
		},
	}
	config.AddHostKey(key)
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				server, channels, requests, err := ssh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				defer server.Close()
				go ssh.DiscardRequests(requests)
				for pending := range channels {
					if pending.ChannelType() != "session" {
						_ = pending.Reject(ssh.UnknownChannelType, "session only")
						continue
					}
					channel, requests, err := pending.Accept()
					if err == nil {
						go serveGitWorkbenchSSHChannel(t.Context(), repo, modern, channel, requests)
					}
				}
			}()
		}
	}()
	return listener.Addr().(*net.TCPAddr), key.PublicKey()
}

func serveGitWorkbenchSSHChannel(ctx context.Context, repo string, modern *atomic.Bool, channel ssh.Channel, requests <-chan *ssh.Request) {
	defer channel.Close()
	sendExit := func(code uint32) {
		_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{code}))
	}
	terminal := false
	for request := range requests {
		switch request.Type {
		case "env", "pty-req", "window-change":
			terminal = terminal || request.Type == "pty-req"
			_ = request.Reply(true, nil)
		case "subsystem":
			var subsystem struct{ Name string }
			valid := ssh.Unmarshal(request.Payload, &subsystem) == nil && subsystem.Name == "sftp"
			_ = request.Reply(valid, nil)
			if valid {
				if server, err := sftp.NewServer(channel, sftp.WithServerWorkingDirectory(repo), sftp.ReadOnly()); err == nil {
					_ = server.Serve()
					_ = server.Close()
				}
			}
			return
		case "shell", "exec":
			var args struct{ Command string }
			if request.Type == "exec" && ssh.Unmarshal(request.Payload, &args) != nil {
				_ = request.Reply(false, nil)
				return
			}
			_ = request.Reply(true, nil)
			switch {
			case terminal:
				_, _ = fmt.Fprintf(channel, "\x1b]7;file://fixture%s\x07fixture$ ", repo)
				_, _ = io.Copy(io.Discard, channel)
			case args.Command == "ohtty git-write-helper":
				if modern.Load() {
					_ = daemon.RunGitWriteHelper(ctx, channel, channel)
				}
			case strings.HasPrefix(args.Command, "env -i PATH=\"$PATH\" LC_ALL=C ") &&
				strings.Contains(args.Command, "'-C' '"+repo+"'"):
				cmd := exec.CommandContext(ctx, "/bin/sh", "-c", args.Command)
				cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = repo, channel, channel, channel.Stderr()
				if err := cmd.Run(); err != nil {
					var exit *exec.ExitError
					if errors.As(err, &exit) {
						sendExit(uint32(exit.ExitCode()))
					} else {
						sendExit(1)
					}
					return
				}
			default:
				sendExit(127)
				return
			}
			sendExit(0)
			return
		default:
			_ = request.Reply(false, nil)
		}
	}
}
