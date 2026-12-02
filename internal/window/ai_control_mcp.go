package window

import (
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/hookconfig"
	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

type aiMCPPreviewState struct {
	preview    hookconfig.MCPPreview
	open, busy bool
	dismiss    draftDismiss
	view       string
	nextCheck  time.Time
	status     map[hookconfig.MCPClient]hookconfig.MCPStatus
	failures   map[hookconfig.MCPClient]string
}

func (w *Window) aiMCPConfig() (hookconfig.MCPConfig, error) {
	executable, err := os.Executable()
	if err != nil {
		return hookconfig.MCPConfig{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return hookconfig.MCPConfig{}, err
	}
	profile := w.manager.profile
	config := hookconfig.MCPConfig{
		Config:    hookconfig.Config{Home: home, Root: profile.Root, Executable: executable},
		ClaudeDir: os.Getenv("CLAUDE_CONFIG_DIR"),
		CodexDir:  os.Getenv("CODEX_HOME"),
	}
	if profile.Scope != "" {
		config.DataDir = profile.Root
	}
	return config, nil
}

func (w *Window) aiMCPSettings(c *ui.Context) {
	w.refreshAIMCP()
	var rows []func()
	for _, client := range []struct {
		id    hookconfig.MCPClient
		label string
	}{{hookconfig.MCPClaude, "Claude Code"}, {hookconfig.MCPCodex, "Codex"}} {
		rows = append(rows, func() {
			status := w.aiMCP.status[client.id]
			description := i18n.Text("aiControl.noSetup")
			if status.Entry != "" {
				description = i18n.Text("aiControl.hasSetup")
			}
			if failure := w.aiMCP.failures[client.id]; failure != "" {
				description = failure
			}
			settingsRow(c, client.label, description, func() {
				ui.Row(c, func() {
					if status.Entry != "" && ui.Button(c, i18n.Text("aiControl.viewConfig")).Small().Disabled(w.aiMCP.busy).Clicked() {
						w.aiMCP.preview = hookconfig.MCPPreview{}
						w.aiMCP.view, w.aiMCP.open = status.Path+"\n\n"+status.Entry, true
						w.aiMCP.dismiss = draftDismiss{}
					}
					if ui.Button(c, i18n.Text("aiControl.previewInstall")).Small().Disabled(w.aiMCP.busy).
						A11yLabel(i18n.Text("aiControl.previewInstallClient", "client", client.label)).Clicked() {
						w.previewAIMCP(client.id, false)
					}
					if ui.Button(c, i18n.Text("aiControl.previewRemove")).Small().Disabled(w.aiMCP.busy).
						A11yLabel(i18n.Text("aiControl.previewRemoveClient", "client", client.label)).Clicked() {
						w.previewAIMCP(client.id, true)
					}
				}, layout.Gap(6))
			})
		})
	}
	if config, err := w.aiMCPConfig(); err == nil {
		rows = append(rows, func() {
			command := aiMCPCommand(config)
			settingsRow(c, i18n.Text("aiControl.otherClients"), command, func() {
				if ui.Button(c, i18n.Text("aiControl.copyCommand")).Small().Clicked() {
					w.sidebarCopy(command)
				}
			})
		})
	}
	settingsGroup(c, i18n.Text("aiControl.integrations"), rows...)
}

func aiMCPCommand(config hookconfig.MCPConfig) string {
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
	if runtime.GOOS == "windows" {
		quote = func(value string) string { return "\"" + value + "\"" }
	}
	command := quote(config.Executable) + " mcp"
	if config.DataDir != "" {
		command += " --data-dir " + quote(config.DataDir)
	}
	return command
}

func (w *Window) refreshAIMCP() {
	if w.aiMCP.busy || time.Now().Before(w.aiMCP.nextCheck) || w.manager == nil {
		return
	}
	config, err := w.aiMCPConfig()
	if err != nil {
		return
	}
	w.aiMCP.nextCheck = time.Now().Add(2 * time.Second)
	go func() {
		status := make(map[hookconfig.MCPClient]hookconfig.MCPStatus, 2)
		failures := make(map[hookconfig.MCPClient]string)
		for _, client := range []hookconfig.MCPClient{hookconfig.MCPClaude, hookconfig.MCPCodex} {
			result, err := config.Status(client)
			status[client] = result
			if err != nil {
				failures[client] = i18n.ErrorText(i18n.Current(), err)
			}
		}
		w.post(func() {
			w.aiMCP.status, w.aiMCP.failures = status, failures
		})
	}()
}

func (w *Window) previewAIMCP(client hookconfig.MCPClient, remove bool) {
	config, err := w.aiMCPConfig()
	if err != nil {
		w.settingsError = i18n.ErrorText(i18n.Current(), err)
		return
	}
	w.aiMCP.busy = true
	go func() {
		preview, err := config.Preview(client, remove)
		w.post(func() {
			w.aiMCP.busy = false
			switch {
			case err != nil:
				w.settingsError = i18n.ErrorText(i18n.Current(), err)
			case preview.ID == "":
				w.settingsError = i18n.Text("aiControl.noConfigChanges")
			default:
				w.settingsError = ""
				w.aiMCP.preview, w.aiMCP.open = preview, true
				w.aiMCP.view = ""
				w.aiMCP.dismiss = draftDismiss{}
			}
		})
	}()
}

func (w *Window) aiMCPPreviewDialog(c *ui.Context) {
	mcp := &w.aiMCP
	if !mcp.open {
		return
	}
	title, ok, body := "aiControl.previewTitle", "aiControl.writeConfig", mcp.preview.Diff
	if mcp.view != "" {
		title, ok, body = "aiControl.viewConfig", "aiControl.done", mcp.view
	}
	dialog := adaptiveModal(c, &mcp.open, i18n.Text(title), detailWidth).
		OkText(i18n.Text(ok)).CancelText(i18n.Text("sidebar.cancel"))
	scrollModalBody(c, dialog, true, func() { ui.Text(c, body) })
	mcp.dismiss.finish(c, &mcp.open, dialog.Cancelled(), true)
	if dialog.Ok() && !dialog.Cancelled() {
		if mcp.view != "" {
			mcp.open, mcp.view = false, ""
			return
		}
		preview := mcp.preview
		mcp.open, mcp.busy, mcp.preview = false, true, hookconfig.MCPPreview{}
		config, err := w.aiMCPConfig()
		if err != nil {
			mcp.busy = false
			w.settingsError = i18n.ErrorText(i18n.Current(), err)
			return
		}
		go func() {
			err := config.Apply(preview, preview.ID)
			w.post(func() {
				mcp.busy = false
				mcp.nextCheck = time.Time{}
				if err != nil {
					w.settingsError = i18n.ErrorText(i18n.Current(), err)
				} else {
					w.settingsError = i18n.Text("aiControl.configUpdated")
				}
			})
		}()
	}
	if !mcp.open {
		mcp.preview = hookconfig.MCPPreview{}
		mcp.view = ""
	}
}
