package e2e

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func TestE2EHostDrawerStatus(t *testing.T) {
	isolateT54Home(t)
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { listener.Close() })
			host := model.SSHHost{ID: "fixture", Name: "SSH 测试主机", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, User: "tester", Auth: "agent"}
			root, _, _ := workspaceFixtureWithDaemon(t, func(string) model.State {
				state := model.NewState()
				state.SSHHosts = []model.SSHHost{host}
				return state
			}, daemon.OpenHosted)
			_, key, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			signer, err := ssh.NewSignerFromKey(key)
			if err != nil {
				t.Fatal(err)
			}
			config := &ssh.ServerConfig{NoClientAuth: true}
			config.AddHostKey(signer)
			accepted := make(chan net.Conn)
			go func() {
				for {
					conn, err := listener.Accept()
					if err != nil {
						return
					}
					select {
					case accepted <- conn:
					case <-t.Context().Done():
						conn.Close()
						return
					}
				}
			}()
			probe := func() net.Conn {
				t.Helper()
				select {
				case conn := <-accepted:
					t.Cleanup(func() { conn.Close() })
					return conn
				case <-time.After(5 * time.Second):
					t.Fatal("the SSH probe did not reach the loopback fixture")
					return nil
				}
			}
			serve := func(conn net.Conn) {
				go func() {
					defer conn.Close()
					if server, _, _, err := ssh.NewServerConn(conn, config); err == nil {
						server.Close()
					}
				}()
			}

			app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", appearance, "--settings")
			win := ohttyWindow(app)
			button := func(name string) *automation.Locator { return win.Find(a11y.RoleButton, name) }
			button("设置 主机").Click()
			button("编辑 " + host.Name).Click()
			for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				save := button("保存").Bounds()
				if save.X+save.W <= float32(win.Info().Width-12) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the drawer did not finish opening")
				}
			}
			button("测试连接").Click()
			conn := probe()
			win.Find(a11y.RoleStatus, "正在测试…").WaitState(a11y.Busy)
			t54Screenshot(win, appearance, "host-testing")
			serve(conn)
			failure := win.FindContains(a11y.RoleAlert, "主机指纹尚未信任")
			failure.Wait()
			t54Screenshot(win, appearance, "host-failure")
			button("查看详情").Click()
			win.FindContains(a11y.RoleText, "SHA256:").Wait()
			button("收起详情").Click()

			trusted := knownhosts.Line([]string{knownhosts.Normalize(listener.Addr().String())}, signer.PublicKey())
			if err := os.WriteFile(filepath.Join(root, "ssh-known-hosts"), []byte(trusted+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			button("测试连接").Click()
			serve(probe())
			success := win.FindContains(a11y.RoleStatus, "连接和认证成功 · ")
			success.Wait()
			t54Screenshot(win, appearance, "host-success")
			directory := win.Find(a11y.RoleTextbox, "默认目录")
			directory.SetValue("/draft")
			directory.WaitValue("/draft")
			success.WaitGone()

			button("测试连接").Click()
			conn = probe()
			directory.SetValue("/updated-during-test")
			directory.WaitValue("/updated-during-test")
			serve(conn)
			for deadline := time.Now().Add(5 * time.Second); button("测试连接").Node().States.Has(a11y.Disabled); time.Sleep(25 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the SSH probe did not finish")
				}
			}
			if count := success.Count(); count != 0 {
				t.Fatal("the probe published a result after the draft changed")
			}
		})
	}
}

func t54Screenshot(win *automation.Window, appearance, name string) {
	if dir := os.Getenv("OHTTY_T54_EVIDENCE"); dir != "" {
		win.SaveScreenshot(filepath.Join(dir, name+"-"+appearance+".png"))
	}
}

func isolateT54Home(t *testing.T) {
	t.Helper()
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	cache, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOMODCACHE", strings.TrimSpace(string(cache)))
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "claude"))
	t.Setenv("CODEX_HOME", filepath.Join(dir, "codex"))
	t.Setenv("SSH_AUTH_SOCK", "")
}
