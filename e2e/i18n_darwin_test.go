package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/platform/permissions"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EInterfaceLanguage(t *testing.T) {
	isolateT54Home(t)
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			root, daemon, _ := workspaceFixture(t)
			app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", appearance)
			win := ohttyWindow(app)
			screenshot := func(language, page string) {
				t.Helper()
				if dir := os.Getenv("OHTTY_T67_EVIDENCE"); dir != "" {
					time.Sleep(240 * time.Millisecond)
					win.SaveScreenshot(filepath.Join(dir, language+"-"+appearance+"-"+page+".png"))
				}
			}
			waitLanguage := func(want i18n.Language) {
				t.Helper()
				for deadline := time.Now().Add(5 * time.Second); daemon.State().Settings.Language != want; time.Sleep(20 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatalf("language = %q, want %q", daemon.State().Settings.Language, want)
					}
				}
			}
			verifyWorkspace := func(language, newSession, search string) {
				t.Helper()
				newButton := win.Find(a11y.RoleButton, newSession)
				newButton.Wait()
				screenshot(language, "workspace")
				newButton.Click()
				win.Find(a11y.RoleTextbox, search).WaitState(a11y.Focused)
				screenshot(language, "picker")
				win.Press("Escape")
			}
			verifyWorkspace("zh-CN", "＋ 新建会话", "搜索 AI 工具")
			win.Press("CmdOrCtrl+Shift+N")
			second := app.WindowMatching("second workspace", func(info automation.WindowInfo) bool {
				return strings.HasPrefix(info.Title, "ohtty") && info.ID != win.ID()
			})
			second.Find(a11y.RoleButton, "＋ 新建会话").Wait()
			win.Press("Cmd+,")
			win.Find(a11y.RoleButton, "设置 通用").WaitState(a11y.Selected)
			screenshot("zh-CN", "general")
			win.Find(a11y.RoleButton, "语言").Click()
			win.Find(a11y.RoleMenuItem, "English").Click()
			win.Find(a11y.RoleButton, "Settings General").WaitState(a11y.Selected)
			second.Find(a11y.RoleButton, "＋ New Session").Wait()
			waitLanguage(i18n.English)
			screenshot("en", "general")
			win.Find(a11y.RoleButton, "Back to App").Click()
			verifyWorkspace("en", "＋ New Session", "Search AI tools")
			win.Press("Cmd+,")
			win.Find(a11y.RoleButton, "Language").Click()
			win.Find(a11y.RoleMenuItem, "简体中文").Click()
			win.Find(a11y.RoleButton, "设置 通用").WaitState(a11y.Selected)
			second.Find(a11y.RoleButton, "＋ 新建会话").Wait()
			waitLanguage(i18n.Chinese)
			win.Find(a11y.RoleButton, "语言").Click()
			win.Find(a11y.RoleMenuItem, "跟随系统").Click()
			waitLanguage(i18n.System)
		})
	}
}

func TestE2ELocalizedPages(t *testing.T) {
	isolateT54Home(t)
	type labels struct {
		settings, general, language, selectLanguage, back, chat, sidebarItem, closeSession, editHost, hostDrawer string
		sections                                                                                                 []string
	}
	translations := map[i18n.Language]labels{
		i18n.Chinese: {
			"设置 ", "通用", "语言", "简体中文", "返回应用", "和 Codex 开始对话", "示例项目", "关闭会话", "编辑 示例主机", "编辑主机 · 示例主机",
			[]string{"通用", "外观", "提醒", "钩子", "快捷键", "关于", "AI 工具", "权限", "主机", "已知主机"},
		},
		i18n.English: {
			"Settings ", "General", "Language", "English", "Back to App", "Start a chat with Codex", "示例项目", "Close Session", "Edit 示例主机", "Edit Host · 示例主机",
			[]string{"General", "Appearance", "Notifications", "Hooks", "Shortcuts", "About", "AI Tools", "Permissions", "Hosts", "Known Hosts"},
		},
	}
	pages := []string{"general", "appearance", "notifications", "hooks", "shortcuts", "about", "ai-tools", "permissions", "hosts", "known-hosts"}
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			root, _, _ := workspaceFixtureWithDaemon(t, func(root string) model.State {
				state := model.NewState()
				state.SSHHosts = []model.SSHHost{{ID: "fixture-host", Name: "示例主机", Host: "127.0.0.1", Port: 1, User: "fixture", Auth: "agent"}}
				state.Sessions = []model.Session{{
					ID: "fixture-session", Name: "示例项目", NameMode: "manual", HostID: "local", Dir: root,
					ActiveTab: "chat", Tabs: []model.Tab{{ID: "chat", Kind: model.ChatTab, ConversationID: "conversation"}},
				}}
				state.Conversations = map[string]model.Conversation{
					"conversation": {
						ID: "conversation", Key: model.ConversationKey{AgentID: "codex", HostID: "local", ProfileID: "fixture"},
						CWD: root, Owner: model.ConversationOwner{Surface: "chat", Instance: "chat", Generation: 1},
					},
				}
				return state
			}, func(db *store.Store, profile ipc.Profile) (*daemon.Daemon, error) {
				d, err := daemon.OpenHosted(db, profile)
				if err != nil {
					return nil, err
				}
				d.SetPermissionHandlers(daemon.PermissionHandlers{
					Status: func(context.Context) permissions.Snapshot {
						return permissions.Snapshot{Notification: permissions.Allowed, FullDisk: permissions.Denied, LoginItem: permissions.Allowed}
					},
				})
				return d, nil
			})
			app := automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", appearance)
			win := ohttyWindow(app)
			button := func(title string) *automation.Locator { return win.Find(a11y.RoleButton, title) }
			evidence := os.Getenv("OHTTY_T67_EVIDENCE")
			capture := func(language i18n.Language, page string) {
				if evidence != "" {
					// Automation can see accessibility nodes before animations have finished painting.
					time.Sleep(240 * time.Millisecond)
					win.SaveScreenshot(filepath.Join(evidence, string(language)+"-"+appearance+"-"+page+".png"))
				}
			}
			for _, language := range []i18n.Language{i18n.Chinese, i18n.English} {
				l := translations[language]
				win.Find(a11y.RoleText, l.chat).Wait()
				capture(language, "chat")
				bounds := button(l.sidebarItem).Bounds()
				win.RightClick(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
				win.Find(a11y.RoleMenuItem, l.closeSession).Wait()
				capture(language, "sidebar-menu")
				win.Press("Escape")
				win.Press("Cmd+,")
				for i, section := range l.sections {
					nav := button(l.settings + section)
					nav.Click()
					nav.WaitState(a11y.Selected)
					capture(language, pages[i])
					if pages[i] == "hosts" {
						button(l.editHost).Click()
						win.Find(a11y.RoleText, l.hostDrawer).Wait()
						save := button(i18n.T(language, "remote.save"))
						for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
							bounds := save.Bounds()
							if bounds.X+bounds.W <= float32(win.Info().Width-12) {
								break
							}
							if time.Now().After(deadline) {
								t.Fatal("host drawer did not finish opening")
							}
						}
						capture(language, "host-drawer")
						win.Press("Escape")
					}
				}
				if language == i18n.Chinese {
					button(l.settings + l.general).Click()
					button(l.language).Click()
					win.Find(a11y.RoleMenuItem, translations[i18n.English].selectLanguage).Click()
					button(translations[i18n.English].back).Click()
				}
			}
		})
	}
}
