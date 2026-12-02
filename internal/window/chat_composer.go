package window

import (
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
)

type composerView struct {
	modelsOpen, confirmOpen bool
	search, permission      string
	searchIndex             int
	focusSearch             bool
}

func (w *Window) composerState(view *chatView) *agent.ComposerState {
	if w.client != nil && w.client.Welcome.Capabilities&ipc.ChatComposerV1 != 0 && view.host != nil {
		return view.host.Composer
	}
	return nil
}

func composerModelLabel(state *agent.ComposerState, id string) string {
	if state != nil && id != "" {
		if model, ok := state.Model(id); ok {
			return model.Label
		}
	}
	return chatModelLabel(id)
}

func (w *Window) chatComposerActions(c *ui.Context, conversation model.Conversation, view *chatView, provider agent.Descriptor) {
	state := w.composerState(view)
	selection := conversation.Composer
	if state == nil {
		selection = agent.ComposerSelection{}
	}
	ui.Row(c, func() {
		w.composerAttachments(c, conversation, view, provider, state, selection)
		if state != nil && len(state.Permissions) != 0 {
			w.composerPermissions(c, conversation, view, state)
		}
		ui.Row(c, func() {}, layout.Grow(1), layout.MinW(0))
		w.composerModels(c, conversation, view, state, selection)
		w.composerSend(c, conversation, view, state)
	}, layout.Middle(), layout.Gap(5), layout.PadVH(0, 3))
}

func (w *Window) composerAttachments(c *ui.Context, conversation model.Conversation, view *chatView, provider agent.Descriptor, state *agent.ComposerState, selection agent.ComposerSelection) {
	items := []ui.MenuItem{{Key: "file", Label: "@ 引用文件", Icon: lucide.FileText}, {Key: "terminal", Label: "引用终端输出", Icon: lucide.Terminal}}
	images := provider.ID == "codex"
	if state != nil {
		if model, ok := state.Model(selection.Model); ok {
			images = model.Images
		}
	}
	if images {
		items = append(items, ui.MenuItem{Key: "image", Label: "添加图片", Icon: lucide.Image})
	}
	switch ui.Dropdown(c, items).Trigger(ui.TriggerClick).Placement(ui.TopStart).Body(func() {
		ui.IconButton(c, lucide.Plus, "附件").Size(30, 16)
	}).Clicked() {
	case "file":
		w.pickChatReference(conversation, view)
	case "terminal":
		w.attachChatTerminal(conversation, view)
	case "image":
		w.pickChatImage(view)
	}
}

func (w *Window) composerModels(c *ui.Context, conversation model.Conversation, view *chatView, state *agent.ComposerState, selection agent.ComposerSelection) {
	label := composerModelLabel(state, selection.Model)
	if selection.Effort != "" {
		label += " · " + agent.EffortLabel(selection.Effort)
	}
	if state == nil {
		ui.Text(c, label).Secondary().Size(12)
		return
	}
	var trigger ui.ID
	popover := ui.Popover(c).Trigger("click").Placement("top-end").Width(max(180, min(360, c.Size().W-32))).
		NoArrow().NoPadding().Open(&view.composer.modelsOpen).Content(func() {
		w.composerModelPanel(c, conversation, view, state, selection)
	})
	popover.Body(func() {
		button := ui.Button(c, label).Small().Text().IconRight(lucide.ChevronDown).A11yLabel("模型和推理强度")
		button.Layout(layout.MinW(0), layout.MaxW(195))
		trigger = button.ID()
	})
	if popover.OpenChanged() {
		view.composer.search, view.composer.searchIndex = "", 0
		view.composer.focusSearch = view.composer.modelsOpen
		if !view.composer.modelsOpen {
			c.SetFocus(trigger)
		}
	}
}

func (w *Window) composerModelPanel(c *ui.Context, conversation model.Conversation, view *chatView, state *agent.ComposerState, selection agent.ComposerSelection) {
	ui.Column(c, func() {
		search := ui.Input(c, &view.composer.search).Prefix(lucide.Search).Placeholder("搜索模型…").A11yLabel("搜索模型").Size(ui.Small)
		search.Layout(layout.MinW(0), layout.H(30))
		if view.composer.focusSearch {
			c.SetFocus(search.ID())
			view.composer.focusSearch = false
		}
		if search.Changed() {
			view.composer.searchIndex = 0
		}
		pickerDivider(c)
		type row struct {
			id, label, detail string
		}
		rows := []row{{"", "CLI 默认", "沿用当前 CLI 的默认模型"}}
		for _, model := range state.Models {
			if model.ID == "default" && model.ID == state.Default.Model {
				continue
			}
			detail := model.ModelID
			if model.Provider != "" {
				detail = model.Provider + " · " + detail
			}
			rows = append(rows, row{model.ID, model.Label, detail})
		}
		filter := strings.ToLower(strings.TrimSpace(view.composer.search))
		rows = slices.DeleteFunc(rows, func(e row) bool { return !strings.Contains(strings.ToLower(e.label+" "+e.detail), filter) })
		if len(rows) == 0 {
			ui.Text(c, "没有匹配的模型").Size(12).Secondary().Layout(layout.PadVH(7, 8))
		}
		if search.Focused() && len(rows) > 0 {
			for _, key := range c.KeysFor(search.ID()) {
				if !key.Down {
					continue
				}
				switch key.Key {
				case input.KeyUp:
					view.composer.searchIndex = max(0, view.composer.searchIndex-1)
				case input.KeyDown:
					view.composer.searchIndex = min(len(rows)-1, view.composer.searchIndex+1)
				case input.KeyEnter:
					w.chooseComposerModel(conversation, view, state, selection, rows[min(view.composer.searchIndex, len(rows)-1)].id)
				}
			}
		}
		if len(rows) > 0 {
			list := ui.Scroll(c, func() {
				ui.Column(c, func() {
					for index, item := range rows {
						ui.Key(c, "model-"+item.id, func() {
							if composerModelRow(c, item.label, item.detail, selection.Model == item.id, search.Focused() && view.composer.searchIndex == index) {
								w.chooseComposerModel(conversation, view, state, selection, item.id)
							}
						})
					}
				}, layout.Fill(), layout.Gap(2))
			}, layout.H(min(float32(len(rows))*41, max(40, min(206, c.Size().H-200)))), layout.MinW(0))
			if search.Focused() {
				list.Reveal(float64(view.composer.searchIndex*41), 41)
			}
		}
		if state.Problem != "" {
			ui.Text(c, state.Problem).Size(11).Secondary().Layout(layout.PadVH(0, 5))
		}
		active, hasModel := state.Model(selection.Model)
		if selection.Model != "" && !hasModel {
			ui.Text(c, "已保存的模型不可用，请重新选择").Size(11).Secondary()
		}
		if len(active.Efforts) != 0 {
			pickerDivider(c)
			ui.Text(c, "推理强度").Size(11).Secondary().Layout(layout.PadVH(0, 4))
			effort := selection.Effort
			options := []ui.Option{{Value: "", Label: "默认"}}
			for _, option := range active.Efforts {
				options = append(options, ui.Option{Value: option.ID, Label: option.Label})
			}
			if ui.Segmented(c, &effort, options).Size(ui.Small).Block().A11yLabel("推理强度").Disabled(view.sending).Changed() {
				selection.Effort = effort
				w.saveComposer(conversation, view, selection, false)
			}
		}
		if len(active.Speeds) != 0 {
			w.composerSpeed(c, conversation, view, selection, state, active.Speeds)
		} else if state.SpeedProblem != "" {
			ui.Text(c, state.SpeedProblem).Size(11).Secondary()
		}
	}, layout.Fill(), layout.MinW(0), layout.PadVH(8, 9), layout.Gap(5))
}

func composerModelRow(c *ui.Context, label, detail string, selected, highlighted bool) bool {
	row := ui.Row(c, func() {
		if selected {
			ui.Icon(c, lucide.Check).Size(14)
		} else {
			ui.Row(c, func() {}, layout.W(14))
		}
		ui.Column(c, func() {
			ui.Text(c, label).Weight(text.Medium).Size(12).NoWrap().Ellipsis()
			ui.Text(c, detail).Secondary().Size(11).NoWrap().Ellipsis()
		}, layout.Grow(1), layout.MinW(0))
	}, layout.Fill(), layout.H(39), layout.Middle(), layout.PadVH(0, 7), layout.Gap(6)).
		Radius(5).Semantics(a11y.RoleButton, label)
	interaction := row.Focusable(input.CursorPointer)
	if selected || interaction.Hovered || interaction.FocusVisible || highlighted {
		row.Bg(c.Theme.ItemHoverBg)
	}
	if interaction.FocusVisible {
		row.Border(1, c.Theme.Primary.Base)
	}
	return interaction.Clicked
}

func (w *Window) chooseComposerModel(conversation model.Conversation, view *chatView, state *agent.ComposerState, selection agent.ComposerSelection, id string) {
	if view.sending || id == selection.Model {
		return
	}
	selection.Model = id
	model, _ := state.Model(id)
	if _, ok := agent.ComposerOptionByID(model.Efforts, selection.Effort); !ok {
		selection.Effort = ""
	}
	if _, ok := agent.ComposerOptionByID(model.Speeds, selection.Speed); !ok {
		selection.Speed = ""
	}
	w.saveComposer(conversation, view, selection, false)
}

func (w *Window) composerSpeed(c *ui.Context, conversation model.Conversation, view *chatView, selection agent.ComposerSelection, state *agent.ComposerState, speeds []agent.ComposerOption) {
	ui.Row(c, func() {
		ui.Text(c, "速度").Size(11).Secondary().Layout(layout.Grow(1))
		fastID := ""
		for _, option := range speeds {
			if option.ID != agent.StandardSpeed {
				fastID = option.ID
				break
			}
		}
		if len(speeds) == 2 && fastID != "" {
			fast := selection.Speed == fastID || selection.Speed == "" && state.Default.Speed == fastID
			ui.Text(c, "快速").Size(12)
			if ui.Switch(c, &fast).Size(ui.Small).A11yLabel("快速").Disabled(view.sending).Changed() {
				selection.Speed = agent.StandardSpeed
				if fast {
					selection.Speed = fastID
				}
				w.saveComposer(conversation, view, selection, false)
			}
		} else {
			for _, option := range speeds {
				if ui.Button(c, option.Label).Small().Text().Disabled(view.sending || selection.Speed == option.ID).Clicked() {
					selection.Speed = option.ID
					w.saveComposer(conversation, view, selection, false)
				}
			}
		}
		if selection.Speed != "" && ui.Button(c, "默认").Small().Text().Disabled(view.sending).Clicked() {
			selection.Speed = ""
			w.saveComposer(conversation, view, selection, false)
		}
	}, layout.Middle(), layout.Gap(6), layout.PadVH(0, 4))
}

func (w *Window) composerPermissions(c *ui.Context, conversation model.Conversation, view *chatView, state *agent.ComposerState) {
	selection := conversation.Composer
	check := func(id string) *icon.Icon {
		if selection.Permission == id {
			return lucide.Check
		}
		return nil
	}
	items := []ui.MenuItem{{Key: "default", Label: "CLI 默认", Icon: check(""), Disabled: view.sending}}
	for _, option := range state.Permissions {
		items = append(items, ui.MenuItem{Key: "mode-" + option.ID, Label: option.Label, Danger: option.Dangerous,
			Icon: check(option.ID), Disabled: view.sending})
	}
	if option, ok := agent.ComposerOptionByID(state.Permissions, state.Current.Permission); ok {
		items = []ui.MenuItem{{Label: "当前 · " + option.Label, Group: true, Children: items}}
	}
	choice := ui.Dropdown(c, items).Trigger(ui.TriggerClick).Placement(ui.TopStart).Body(func() {
		ui.IconButton(c, lucide.Shield, "权限模式").Size(30, 16)
	}).Clicked()
	if choice == "default" {
		selection.Permission = ""
		w.saveComposer(conversation, view, selection, false)
	} else if option, ok := agent.ComposerOptionByID(state.Permissions, strings.TrimPrefix(choice, "mode-")); choice != "" && ok {
		if option.Dangerous {
			view.composer.permission = option.ID
			view.composer.confirmOpen = true
		} else {
			selection.Permission = option.ID
			w.saveComposer(conversation, view, selection, false)
		}
	}
	if view.composer.confirmOpen {
		option, _ := agent.ComposerOptionByID(state.Permissions, view.composer.permission)
		dialog := ui.Modal(c, &view.composer.confirmOpen, "确认更改对话权限").Width(350).OkText("确认切换").CancelText("取消").Danger()
		dialog.Body(func() {
			ui.Text(c, "此对话的下一轮将使用「"+option.Label+"」。")
		})
		if dialog.Ok() && option.ID != "" {
			selection.Permission = option.ID
			w.saveComposer(conversation, view, selection, true)
		}
	}
}

func (w *Window) saveComposer(conversation model.Conversation, view *chatView, selection agent.ComposerSelection, confirmed bool) {
	if !confirmed && selection == conversation.Composer {
		return
	}
	w.operateChat(view, conversation, "chatComposerSave", ipc.ChatRequest{
		Composer: &selection, ComposerRevision: conversation.ComposerRevision, ComposerConfirmed: confirmed,
	}, nil)
}

func (w *Window) composerSend(c *ui.Context, conversation model.Conversation, view *chatView, state *agent.ComposerState) {
	if view.host != nil && view.host.Working {
		view.submit = false
		if ui.Button(c, "").Icon(lucide.Square).A11yLabel("停止").Small().Circle().Disabled(view.sending).Clicked() {
			w.operateChat(view, conversation, "chatInterrupt", ipc.ChatRequest{}, nil)
		}
		return
	}
	blocked := view.sending || view.host == nil || conversation.PendingHandoff.ID != "" || view.composer.confirmOpen ||
		strings.TrimSpace(view.draft) == "" && view.context == "" && len(view.images) == 0
	if state != nil {
		if option, ok := agent.ComposerOptionByID(state.Permissions, conversation.Composer.Permission); ok && option.Dangerous &&
			conversation.ComposerConfirmation != conversation.Owner.Generation {
			blocked = true
		}
	}
	clicked := ui.Button(c, "").Icon(lucide.ArrowUp).A11yLabel("发送").Small().Circle().Primary().Disabled(blocked).Clicked()
	if (clicked || view.submit) && !blocked {
		draft, quoted := view.draft, view.context
		request := ipc.ChatRequest{ClientID: rand.Text(), Text: draft, Context: quoted, Images: view.images}
		if state != nil {
			request.Composer, request.ComposerRevision = &conversation.Composer, conversation.ComposerRevision
		}
		w.operateChat(view, conversation, "chatSend", request, func(ipc.Result) {
			if view.draft == draft {
				view.draft = ""
			}
			if view.context == quoted {
				view.context, view.contextOpen = "", false
			}
			view.images = nil
			w.scheduleChatDraft(conversation, view)
		})
	}
	view.submit = false
}

var localComposerComputerName = sync.OnceValue(func() string {
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		if output, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--get", "ComputerName").Output(); err == nil {
			if name := strings.TrimSpace(string(output)); name != "" {
				return name
			}
		}
	}
	hostname, _ := os.Hostname()
	if name := strings.TrimSuffix(hostname, ".local"); name != "" {
		return name
	}
	return "本机"
})

func (w *Window) composerStatus(c *ui.Context, conversation model.Conversation) {
	host := conversation.Key.HostID
	if host == "local" || host == "" {
		host = localComposerComputerName()
	} else if known := w.state.SSHHost(host); known != nil && known.Name != "" {
		host = known.Name
	}
	ui.Row(c, func() {
		composerChip(c, lucide.Server, host, host)
		composerChip(c, lucide.Folder, compactDirectoryLabel(homePath(w.home, conversation.CWD)), conversation.CWD)
	}, layout.MinW(0), layout.Middle(), layout.Gap(5), layout.PadVH(0, 3), layout.Margin(geom.Insets{Bottom: 10}))
}

func composerChip(c *ui.Context, glyph *icon.Icon, label, detail string) {
	ui.Tooltip(c, detail, func() {
		ui.Row(c, func() {
			ui.Icon(c, glyph).Size(11).Color(c.Theme.TextSecondary)
			ui.Text(c, label).Size(11).Secondary().NoWrap().Ellipsis()
		}, layout.MinW(0), layout.MaxW(175), layout.Middle(), layout.PadVH(3, 5), layout.Gap(4)).
			Radius(5).Border(1, c.Theme.BorderSecondary).Semantics(a11y.RoleGroup, detail)
	})
}
