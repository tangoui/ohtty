package e2e

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func legacyProfileHome(t *testing.T) string {
	t.Helper()
	home, err := os.MkdirTemp("/private/tmp", "t57-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	return home
}

func TestE2ELegacyProfileAndNotify(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" {
		t.Skip("set TANGO_E2E=1")
	}
	bin := filepath.Join(t.TempDir(), "ohtty")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-tags", "tango_dev", "-o", bin, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build ohtty: %v\n%s", err, out)
	}
	t.Run("legacy notify", func(t *testing.T) {
		for _, prefix := range []string{"OHSSH_", "OHTTY_"} {
			t.Run(prefix, func(t *testing.T) {
				home := legacyProfileHome(t)
				old := filepath.Join(home, ".ohssh")
				cmd := exec.CommandContext(t.Context(), bin, "notify", "codex", `{"hook_event_name":"PostToolUse"}`)
				cmd.Env = append(slices.DeleteFunc(os.Environ(), func(entry string) bool {
					return strings.HasPrefix(entry, "OHSSH_") || strings.HasPrefix(entry, "OHTTY_")
				}), prefix+"IPC_ENDPOINT="+old, prefix+"PANE_ID=pane", prefix+"SESSION_ID=session", prefix+"PANE_INSTANCE=instance")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("notify: %v\n%s", err, out)
				}
				if _, err := os.Lstat(old); !os.IsNotExist(err) {
					t.Fatalf("legacy path created: %v", err)
				}
				files, err := filepath.Glob(filepath.Join(home, ".ohtty", "pending-hooks", ".hook-*.json"))
				if err != nil || len(files) != 1 {
					t.Fatalf("canonical queue: %v, %v", files, err)
				}
				data, err := os.ReadFile(files[0])
				var request ipc.Control
				if err != nil || json.Unmarshal(data, &request) != nil || request.Op != "notifyEvent" || request.Hook.Event != "PostToolUse" {
					t.Fatalf("queued event = %s, %v", data, err)
				}
			})
		}
	})
	for _, kind := range []string{"alias", "absent", "pending hooks", "unknown content", "unusable path"} {
		t.Run(kind, func(t *testing.T) {
			home := legacyProfileHome(t)
			root, old := filepath.Join(home, ".ohtty"), filepath.Join(home, ".ohssh")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "alias":
				err = os.Symlink(".ohtty", old)
			case "pending hooks":
				queue := filepath.Join(old, "pending-hooks")
				if err = os.MkdirAll(queue, 0700); err == nil {
					err = os.WriteFile(filepath.Join(queue, ".hook-expired.json"), []byte(`{"Op":"notifyEvent"}`), 0600)
					stamp := time.Now().Add(-time.Hour)
					if err == nil {
						err = os.Chtimes(filepath.Join(queue, ".hook-expired.json"), stamp, stamp)
					}
				}
			case "unknown content":
				if err = os.Mkdir(old, 0700); err == nil {
					err = os.WriteFile(filepath.Join(old, "unknown"), []byte("keep me"), 0600)
				}
			case "unusable path":
				err = os.Symlink("missing-profile", old)
				if err == nil {
					err = os.Remove(root)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), bin, "daemon", "--data-dir", root)
			cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			exited := make(chan error, 1)
			go func() { exited <- cmd.Wait() }()
			t.Cleanup(func() { _ = cmd.Process.Kill(); <-exited })
			profile, err := ipc.NewProfile(root)
			if err != nil {
				t.Fatal(err)
			}
			remote := waitLegacyProfileDaemon(t, profile, exited)
			defer remote.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			if err := remote.Call(ctx, ipc.Control{Op: "list"}, nil); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "pending hooks":
				if link, err := os.Readlink(old); err != nil || link != ".ohtty" {
					t.Fatalf("legacy alias = %q, %v", link, err)
				}
				if entries, err := os.ReadDir(filepath.Join(root, "pending-hooks")); err != nil || len(entries) != 0 {
					t.Fatalf("canonical queue after replay = %v, %v", entries, err)
				}
				archived, err := filepath.Glob(filepath.Join(old+".stale-*", "pending-hooks", ".hook-expired.json"))
				if err != nil || len(archived) != 1 {
					t.Fatalf("archived hook = %v, %v", archived, err)
				}
			case "unknown content":
				if data, err := os.ReadFile(filepath.Join(old, "unknown")); err != nil || string(data) != "keep me" {
					t.Fatalf("unknown content = %q, %v", data, err)
				}
			}
		})
	}
}

func waitLegacyProfileDaemon(t *testing.T, profile ipc.Profile, exited chan error) *client.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		attempt, stop := context.WithTimeout(ctx, 500*time.Millisecond)
		remote, err := client.Dial(attempt, profile)
		stop()
		if err == nil {
			return remote
		}
		select {
		case processErr := <-exited:
			exited <- processErr
			t.Fatalf("daemon exited before accepting IPC: %v", processErr)
		case <-ctx.Done():
			t.Fatalf("daemon did not accept IPC: %v", err)
		case <-ticker.C:
		}
	}
}

func TestE2EWindowShowsDaemonStartupErrorAndRetries(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" {
		t.Skip("set TANGO_E2E=1")
	}
	bin := filepath.Join(t.TempDir(), "ohtty")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-tags", "tango_dev", "-o", bin, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build ohtty: %v\n%s", err, out)
	}
	home := legacyProfileHome(t)
	root := filepath.Join(home, "profile")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "state.json")
	if err := os.WriteFile(state, []byte("!"), 0600); err != nil {
		t.Fatal(err)
	}
	app := automation.Launch(t, bin, "--data-dir", root)
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if remote, err := client.Dial(ctx, profile); err == nil {
			defer remote.Close()
			_ = remote.Call(ctx, ipc.Control{Op: "shutdown"}, nil)
		}
	})
	win := app.Window("ohtty")
	win.Find(a11y.RoleText, "后台服务 启动失败").First().Wait()
	win.FindContains(a11y.RoleText, "read state:").Wait()
	if err := os.Remove(state); err != nil {
		t.Fatal(err)
	}
	win.Find(a11y.RoleButton, "重试连接").Click()
	win.Find(a11y.RoleText, "还没有会话").Wait()
}
