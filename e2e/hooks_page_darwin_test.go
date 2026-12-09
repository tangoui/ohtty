package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

type hookPageNotice struct {
	subtitle string
	event    model.AttentionEvent
}

type hookPageNotifier chan hookPageNotice

func (n hookPageNotifier) Send(_, subtitle string, event model.AttentionEvent, _ bool) (string, error) {
	n <- hookPageNotice{subtitle, event}
	return "hook-page-test", nil
}

func (n hookPageNotifier) Remove(string) error { return nil }

func TestE2EHooksPage(t *testing.T) {
	isolateT54Home(t)
	bin := t.TempDir()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(goBin, filepath.Join(bin, "go")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "codex", "qwen", "opencode", "kimi", "copilot", "goose", "aider"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nprintf '1.50.0\\n'\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	shell := filepath.Join(bin, "fixture-shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nif [ \"$1\" = -l ]; then shift; fi\nexec /bin/sh \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	t.Setenv("PATH", bin+":/usr/bin:/bin:/usr/sbin:/sbin")
	for _, appearance := range []string{"light", "dark"} {
		for _, language := range []i18n.Language{i18n.Chinese, i18n.English} {
			t.Run(string(language)+"/"+appearance, func(t *testing.T) {
				label := func(key string, replacements ...any) string {
					return i18n.T(language, key, replacements...)
				}
				notices := make(hookPageNotifier, 16)
				root, _, remote := workspaceFixtureWithDaemon(t, func(root string) model.State {
					state := model.NewState()
					state.Settings.Language = language
					return state
				}, func(db *store.Store, _ ipc.Profile) (*daemon.Daemon, error) {
					d, err := daemon.Open(db, nil)
					if err == nil {
						go d.RunNotifications(notices)
					}
					return d, err
				})
				var session ipc.Result
				if err := remote.Call(t.Context(), ipc.Control{Op: "create", Dir: root, Name: "T71",
					Command: model.Command{Kind: model.Shell}}, &session); err != nil {
					t.Fatal(err)
				}
				app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--session", session.SessionID, "--appearance", appearance)
				win := ohttyWindow(app)
				button := func(name string) *automation.Locator { return win.Find(a11y.RoleButton, name) }
				menu := func(id, key string) {
					t.Helper()
					button(label("hooks.agentActions", "agent", id)).Click()
					win.Find(a11y.RoleMenuItem, label(key)).Click()
				}
				open := func() {
					win.Press("CmdOrCtrl+,")
					button(label("settings.navigationItem", "section", label("settings.section.hooks"))).Click()
				}
				open()
				button(label("hooks.agentActions", "agent", "Goose")).Wait()
				if win.Find(a11y.RoleText, "OpenCode 2").Count() != 0 {
					t.Fatal("missing agents appeared before expanding Other Agents")
				}
				button(label("hooks.other")).Click()
				win.Find(a11y.RoleText, "OpenCode 2").Wait()
				button(label("hooks.other")).Click()
				button(label("hooks.advanced")).Click()
				win.Find(a11y.RoleTextbox, label("settings.hooks.approvalPatternsLabel")).Wait()
				button(label("hooks.advanced")).Click()

				preview := win.Find(a11y.RoleDialog, label("hooks.preview"))
				savePreview := func(name string) {
					if dir := os.Getenv("OHTTY_T73_EVIDENCE"); dir != "" {
						win.Move(18, 48)
						time.Sleep(450 * time.Millisecond)
						win.Move(20, 48)
						win.SaveScreenshot(filepath.Join(dir, name+"-"+string(language)+"-"+appearance+".png"))
					}
				}
				kimi := filepath.Join(root, "hook-home", ".kimi", "config.toml")
				if err := os.MkdirAll(filepath.Dir(kimi), 0700); err != nil {
					t.Fatal(err)
				}
				const originalKimi = "# Keep this setting\n"
				if err := os.WriteFile(kimi, []byte(originalKimi), 0600); err != nil {
					t.Fatal(err)
				}
				menu("Kimi", "settings.hooks.previewInstall")
				preview.Wait()
				win.Find(a11y.RoleText, label("hooks.previewKimiInstall", "path", "~/.kimi/config.toml")).Wait()
				savePreview("install")
				win.Press("Escape")
				preview.WaitGone()
				if data, err := os.ReadFile(kimi); err != nil || string(data) != originalKimi {
					t.Fatalf("dismissed Kimi preview changed the config: %q, %v", data, err)
				}
				menu("Kimi", "settings.hooks.previewInstall")
				preview.Wait()
				button(label("hooks.apply")).Click()
				preview.WaitGone()
				win.Find(a11y.RoleText, label("hooks.updated")).Wait()
				win.Find(a11y.RoleText, label("hooks.status.installed")).Wait()
				backups, err := filepath.Glob(filepath.Join(root, "hook-backups", "*", "config.toml"))
				if err != nil || len(backups) != 1 {
					t.Fatalf("Kimi backups = %v, %v", backups, err)
				}
				if data, err := os.ReadFile(backups[0]); err != nil || string(data) != originalKimi {
					t.Fatalf("Kimi backup = %q, %v", data, err)
				}
				menu("Kimi", "settings.hooks.previewRemove")
				preview.Wait()
				win.Find(a11y.RoleText, label("hooks.previewKimiRemove", "path", "~/.kimi/config.toml")).Wait()
				savePreview("remove")
				button(label("hooks.remove")).Click()
				preview.WaitGone()
				win.Find(a11y.RoleText, label("hooks.status.installed")).WaitGone()
				if data, err := os.ReadFile(kimi); err != nil || string(data) != originalKimi {
					t.Fatalf("removed Kimi hook left config = %q, %v", data, err)
				}
				menu("Goose", "settings.hooks.previewInstall")
				preview.Wait()
				win.Find(a11y.RoleText, label("hooks.previewCreatesFile")).Wait()
				manifest := button(label("hooks.previewCollapseFile", "file", "plugin.json"))
				manifest.Wait()
				savePreview("multi-file")
				manifest.Click()
				button(label("hooks.previewExpandFile", "file", "plugin.json")).Wait()
				win.Click(20, 55)
				preview.WaitGone()
				if _, err := os.Stat(filepath.Join(root, "hook-home", ".agents", "plugins", "ohtty-attention")); !os.IsNotExist(err) {
					t.Fatalf("dismissed multi-file preview wrote the plugin: %v", err)
				}

				target := filepath.Join(root, "hook-home", ".qwen", "settings.json")
				menu("Qwen Code", "settings.hooks.previewInstall")
				win.Find(a11y.RoleDialog, label("hooks.preview")).Wait()
				if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatalf("preview wrote the config: %v", err)
				}
				button(label("hooks.apply")).Click()
				preview.WaitGone()
				win.Find(a11y.RoleText, label("hooks.status.installed")).Wait()
				if data, err := os.ReadFile(target); err != nil || !strings.Contains(string(data), "notify qwen-code") {
					t.Fatalf("installed config = %s, %v", data, err)
				}
				if dir := os.Getenv("OHTTY_T71_EVIDENCE"); dir != "" {
					win.Find(a11y.RoleDialog, label("hooks.preview")).WaitGone()
					win.Move(18, 48)
					time.Sleep(450 * time.Millisecond)
					win.Move(20, 48)
					win.SaveScreenshot(filepath.Join(dir, "hooks-"+string(language)+"-"+appearance+".png"))
				}
				menu("Qwen Code", "settings.hooks.previewRemove")
				win.Find(a11y.RoleDialog, label("hooks.preview")).Wait()
				button(label("hooks.remove")).Click()
				preview.WaitGone()
				win.Find(a11y.RoleText, label("hooks.status.installed")).WaitGone()
				if data, err := os.ReadFile(target); err != nil || strings.Contains(string(data), "notify qwen-code") {
					t.Fatalf("removed config = %s, %v", data, err)
				}

				for _, provider := range []struct{ id, name string }{
					{"claude", "Claude Code"}, {"codex", "Codex"}, {"opencode", "OpenCode"},
					{"qwen-code", "Qwen Code"}, {"kimi", "Kimi"}, {"copilot", "GitHub Copilot CLI"}, {"goose", "Goose"},
				} {
					menu(provider.name, "hooks.sendTest")
					select {
					case notice := <-notices:
						if !notice.event.Test || notice.event.Source != provider.id || notice.subtitle != label("hooks.testBadge") ||
							notice.event.Summary != label("hooks.testSummary", "agent", provider.name) {
							t.Fatalf("unexpected notification: %+v", notice)
						}
					case <-time.After(8 * time.Second):
						t.Fatalf("test notification for %s did not reach the system notifier", provider.id)
					}
					win.Find(a11y.RoleText, label("hooks.testSent")).Wait()
				}
				button(label("settings.back")).Click()
				button(strings.Replace(label("sidebar.attentionCount", "count", 1), "  ", " · ", 1)).Wait()
				if row := button("T71").Wait(); !strings.Contains(row.Description, label("hooks.testSummary", "agent", "Goose")) {
					t.Fatalf("sidebar row description = %q", row.Description)
				}
				button("T71").Click()
				attention := button(strings.Replace(label("sidebar.attentionCount", "count", 1), "  ", " · ", 1))
				attention.WaitGone()

				if appearance == "light" && language == i18n.Chinese {
					if err := remote.Call(t.Context(), ipc.Control{Op: "closeSession", SessionID: session.SessionID}, nil); err != nil {
						t.Fatal(err)
					}
					button("T71").WaitGone()
					open()
					menu("Goose", "hooks.sendTest")
					select {
					case notice := <-notices:
						if !notice.event.Test || notice.event.SessionID != "" || notice.event.Source != "goose" {
							t.Fatalf("unexpected standalone notice: %+v", notice)
						}
					case <-time.After(8 * time.Second):
						t.Fatal("standalone test notification did not reach the system notifier")
					}
					button(label("settings.back")).Click()
					attention.Wait()
					button(label("hooks.testSummary", "agent", "Goose")).Click()
					attention.WaitGone()
				}
				if appearance == "light" && language == i18n.English {
					win.Press("CmdOrCtrl+,")
					button(label("settings.navigationItem", "section", label("settings.section.aiControl"))).Click()
					config := filepath.Join(os.Getenv("CODEX_HOME"), "config.toml")
					mcpPreview := win.Find(a11y.RoleDialog, label("aiControl.previewTitle"))
					button(label("aiControl.previewInstallClient", "client", "Codex")).Click()
					mcpPreview.Wait()
					win.Find(a11y.RoleText, label("hooks.previewCreatesFile")).Wait()
					if _, err := os.Stat(config); !os.IsNotExist(err) {
						t.Fatalf("MCP preview wrote the config: %v", err)
					}
					button(label("hooks.apply")).Click()
					mcpPreview.WaitGone()
					if data, err := os.ReadFile(config); err != nil || !strings.Contains(string(data), "[mcp_servers.ohtty]") {
						t.Fatalf("installed MCP config = %q, %v", data, err)
					}
					button(label("aiControl.previewRemoveClient", "client", "Codex")).Click()
					mcpPreview.Wait()
					button(label("hooks.remove")).Click()
					mcpPreview.WaitGone()
					if data, err := os.ReadFile(config); err != nil || strings.Contains(string(data), "[mcp_servers.ohtty]") {
						t.Fatalf("removed MCP config = %q, %v", data, err)
					}
				}
				app.Quit()
			})
		}
	}
}
