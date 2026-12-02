package window

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/sys/dialog"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
)

func (w *Window) openCreate() { w.openCreateAt(w.defaultDirectory()) }

func (w *Window) openCreateAt(dir string) {
	w.openAgentPicker(pickerScope{Directory: dir, Host: "local", NewSession: true})
}

func (w *Window) createSession(dir string, command model.Command) {
	w.call(ipc.Control{Op: "create", Dir: dir, Command: command}, func(result ipc.Result) {
		w.customOpen, w.customCommand = false, ""
		w.showSession(result.SessionID)
		w.setPane(result.PaneID)
	})
}

func (w *Window) defaultDirectory() string {
	if s := w.state.Session(w.view.session); s != nil {
		if p := s.Pane(w.view.pane); p != nil && !p.CurrentDirRemote && filepath.IsAbs(p.CurrentDir) {
			return p.CurrentDir
		}
		return s.Dir
	}
	if dir := w.state.Settings.DefaultDir; filepath.IsAbs(dir) {
		return dir
	}
	return w.home
}

func (w *Window) createMenuItems() []ui.MenuItem {
	items := []ui.MenuItem{
		{Key: "shell", Label: "新建 Shell"},
		{Key: "directory", Label: "选择目录新建…"},
		{Key: "custom", Label: "自定义命令…"},
		{Key: "group", Label: "新建分组…"},
	}
	if w.supportsSSH() {
		items = append(items, ui.MenuItem{Key: "remote", Label: "在主机上新建", Children: w.sshMenuItems("ssh-session:")})
	}
	disabled := w.client == nil || w.busy
	for i := range items {
		items[i].Disabled = disabled
	}
	if len(w.state.Settings.Recents) != 0 {
		recent := ui.MenuItem{Label: "最近目录", Group: true}
		for i, dir := range w.state.Settings.Recents {
			recent.Children = append(recent.Children, ui.MenuItem{
				Key: "recent:" + strconv.Itoa(i), Label: homePath(w.home, dir), Disabled: disabled,
			})
		}
		items = append(items, recent)
	}
	return items
}

func (w *Window) handleCreateMenu(choice string) {
	if w.runSSHEntry(choice) {
		return
	}
	switch choice {
	case "shell":
		w.createSession(w.defaultDirectory(), model.Command{Kind: model.Shell})
	case "directory":
		w.pickCreateDirectory()
	case "custom":
		w.customOpen, w.customFocus = true, true
		w.customTab = false
	case "group":
		w.groupCreateOpen, w.groupCreateFor = true, ""
	default:
		if value, ok := strings.CutPrefix(choice, "recent:"); ok {
			if i, err := strconv.Atoi(value); err == nil && i >= 0 && i < len(w.state.Settings.Recents) {
				w.openCreateAt(w.state.Settings.Recents[i])
			}
		}
	}
}

func (w *Window) pickCreateDirectory() {
	if w.manager == nil {
		return
	}
	w.manager.app.Post(func() {
		paths, err := dialog.Open(w.manager.app, dialog.FileOptions{
			Parent: w.surface, Title: "选择工作目录", PickFolders: true, Directory: w.defaultDirectory(),
		})
		if err == nil && len(paths) > 0 {
			w.openCreateAt(paths[0])
		}
	})
}

func (w *Window) customCreate(c *ui.Context) {
	if !w.customOpen {
		return
	}
	ui.Row(c, func() {
		field := ui.Input(c, &w.customCommand).A11yLabel("自定义命令").Placeholder("输入命令").Layout(layout.Fill(), layout.MinW(0))
		if w.customFocus {
			field.Focus()
			w.customFocus = false
		}
		command := model.Command{Kind: model.Custom, Text: strings.TrimSpace(w.customCommand)}
		submitted := field.Submitted()
		if ui.Button(c, "创建").Small().Disabled(!command.Valid() || w.busy).Clicked() || submitted && command.Valid() {
			if w.customTab {
				w.createTab(command)
			} else {
				w.createSession(w.defaultDirectory(), command)
			}
		}
		if ui.IconButton(c, icon.Close, "取消自定义命令").Size(22, 12).Clicked() {
			w.customOpen = false
		}
		for _, key := range c.KeysFor(field.ID()) {
			if key.Down && key.Key == input.KeyEscape {
				w.customOpen = false
			}
		}
	}, layout.PadVH(4, 10), layout.Gap(5), layout.Middle())
}
