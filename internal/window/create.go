package window

import (
	"path/filepath"
	"strings"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/sys/dialog"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

func (w *Window) openCreate() {
	if w.client == nil || w.busy {
		return
	}
	w.openCreateAt(w.defaultDirectory())
}

func (w *Window) openCreateAt(dir string) {
	if w.client == nil || w.busy {
		return
	}
	w.dir = dir
	w.newSession = true
	w.kind = string(model.Shell)
	w.custom, w.createError, w.createName = "", "", ""
}

func (w *Window) defaultDirectory() string {
	if s := w.state.Session(w.view.session); s != nil {
		if p := s.Pane(w.view.pane); p != nil && filepath.IsAbs(p.CurrentDir) {
			return p.CurrentDir
		}
		return s.Dir
	}
	if dir := w.state.Settings.DefaultDir; filepath.IsAbs(dir) {
		return dir
	}
	return w.home
}

func (w *Window) createModal(c *ui.Context) {
	modal := ui.Modal(c, &w.newSession, "新建会话").Width(570).OkText("创建").CancelText("取消")
	submitted := false
	modal.Body(func() {
		ui.Column(c, func() {
			ui.Text(c, "工作目录").Strong()
			ui.Row(c, func() {
				directory := ui.Input(c, &w.dir).A11yLabel("工作目录").Layout(layout.Fill(), layout.MinW(0))
				submitted = directory.Submitted() || submitted
				if len(w.state.Settings.Recents) > 0 {
					items := make([]ui.MenuItem, 0, len(w.state.Settings.Recents))
					for _, path := range w.state.Settings.Recents {
						items = append(items, ui.MenuItem{Key: path, Label: homePath(w.home, path)})
					}
					pick := ui.Dropdown(c, items).Trigger(ui.TriggerClick).Body(func() { ui.Button(c, "最近目录").Small() }).Clicked()
					if pick != "" {
						w.dir = pick
					}
				}
				if ui.Button(c, "选择目录").Clicked() {
					w.manager.app.Post(func() {
						paths, err := dialog.Open(w.manager.app, dialog.FileOptions{Parent: w.surface, Title: "选择工作目录", PickFolders: true, Directory: w.dir})
						if err == nil && len(paths) > 0 {
							w.dir = paths[0]
							w.invalidate()
						}
					})
				}
			}, layout.Gap(8), layout.Middle())
			ui.Text(c, "会话名称").Strong()
			defaultName := model.DefaultSessionName(w.dir, model.Command{Kind: model.CommandKind(w.kind), Text: w.custom}, w.state.Sessions)
			name := ui.Input(c, &w.createName).A11yLabel("会话名称").Placeholder(defaultName).Layout(layout.Fill())
			submitted = name.Submitted() || submitted
			ui.Text(c, "初始命令").Strong()
			ui.Select(c, &w.kind, []ui.Option{
				{Label: "登录 Shell", Value: string(model.Shell)}, {Label: "Claude Code", Value: string(model.Claude)},
				{Label: "Codex", Value: string(model.Codex)}, {Label: "自定义", Value: string(model.Custom)},
			}).A11yLabel("初始命令").Changed()
			if model.CommandKind(w.kind) == model.Custom {
				command := ui.Input(c, &w.custom).Placeholder("输入 shell 命令").A11yLabel("自定义命令").Layout(layout.Fill())
				submitted = command.Submitted() || submitted
			}
			if w.createError != "" {
				ui.Text(c, w.createError).Secondary()
			}
		}, layout.Gap(9))
	})
	if modal.Ok() || submitted {
		command := model.Command{Kind: model.CommandKind(w.kind)}
		if command.Kind == model.Custom {
			command.Text = w.custom
		}
		if strings.TrimSpace(w.dir) == "" || !command.Valid() {
			w.newSession = true
			w.createError = "请选择工作目录并填写有效命令"
			return
		}
		w.call(ipc.Control{Op: "create", Dir: w.dir, Name: w.createName, Command: command}, func(result ipc.Result) {
			w.newSession = false
			w.showSession(result.SessionID)
			w.setPane(result.PaneID)
		})
	}
}
