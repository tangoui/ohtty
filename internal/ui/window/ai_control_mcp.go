package window

import (
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/hookconfig"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

type aiMCPPreviewState struct {
	preview          hookconfig.MCPPreview
	open, busy       bool
	files            configPreview
	client           hookconfig.MCPClient
	remove, applying bool
	applyError       string
	view             string
	nextCheck        time.Time
	status           map[hookconfig.MCPClient]hookconfig.MCPStatus
	failures         map[hookconfig.MCPClient]string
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
					}
					if ui.Button(c, i18n.Text("aiControl.previewInstall")).Small().Disabled(w.aiMCP.busy).
						A11yLabel(i18n.Text("aiControl.previewInstallClient", "client", client.label)).Clicked() {
						w.previewAIMCP(client.id, false)
					}
					if status.Entry != "" && ui.Button(c, i18n.Text("aiControl.previewRemove")).Small().Disabled(w.aiMCP.busy).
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
		var files configPreview
		if preview.ID != "" {
			files = newConfigPreview([]hookconfig.Change{preview.Change()}, config.Home, config.BackupDir())
		}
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
				w.aiMCP.files, w.aiMCP.client, w.aiMCP.remove = files, client, remove
				w.aiMCP.applyError = ""
			}
		})
	}()
}

func (w *Window) aiMCPPreviewDialog(c *ui.Context) {
	mcp := &w.aiMCP
	if !mcp.open {
		mcp.files.close()
		mcp.preview = hookconfig.MCPPreview{}
		mcp.view = ""
		return
	}
	if mcp.view != "" {
		dialog := adaptiveModal(c, &mcp.open, i18n.Text("aiControl.viewConfig"), detailWidth).
			OkText(i18n.Text("aiControl.done")).CancelText(i18n.Text("hooks.cancel"))
		scrollModalBody(c, dialog, true, func() { ui.Text(c, mcp.view) })
		if dialog.Ok() {
			mcp.open = false
		}
		return
	}
	dialog := adaptiveModal(c, &mcp.open, i18n.Text("aiControl.previewTitle"), detailWidth).
		OkText(i18n.Text("hooks.apply")).CancelText(i18n.Text("hooks.cancel")).
		ConfirmLoading(mcp.applying).MaskClosable(!mcp.applying).Keyboard(!mcp.applying)
	key := "aiControl.previewSetupSummary"
	if mcp.remove {
		key = "aiControl.previewRemovalSummary"
		dialog.OkText(i18n.Text("hooks.remove")).Danger()
	}
	scrollModalBody(c, dialog, true, func() {
		ui.Column(c, func() {
			file := mcp.files.files[0]
			configPreviewSummary(c, agent.ID(mcp.client), i18n.Text(key, "path", file.path), file.change.Path)
			mcp.files.body(c, "aiControl.previewBackup")
			if mcp.applyError != "" {
				ui.Text(c, mcp.applyError).Color(c.Theme.Error.Text)
			}
		}, layout.Stretch(), layout.Gap(10))
	})
	if mcp.applying {
		mcp.open = true
		return
	}
	if !dialog.Ok() || dialog.Cancelled() {
		return
	}
	mcp.open = true
	config, err := w.aiMCPConfig()
	if err != nil {
		mcp.applyError = i18n.ErrorText(i18n.Current(), err)
		return
	}
	preview := mcp.preview
	mcp.busy, mcp.applying, mcp.applyError = true, true, ""
	go func() {
		err := config.Apply(preview, preview.ID)
		w.post(func() {
			mcp.busy, mcp.applying = false, false
			mcp.nextCheck = time.Time{}
			if err != nil {
				mcp.applyError = i18n.ErrorText(i18n.Current(), err)
			} else {
				mcp.open = false
				w.settingsError = i18n.Text("aiControl.configUpdated")
			}
		})
	}()
}
