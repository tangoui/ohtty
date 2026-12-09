package window

import (
	"context"
	"crypto/rand"
	"image/color"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/paint"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

type composerView struct {
	modelsOpen, confirmOpen bool
	permissionsOpen         bool
	search, permission      string
	searchIndex             int
	modelTrigger            ui.ID
	permissionTrigger       ui.ID
	focusSearch             bool
}

func (w *Window) composerState(view *chatView) *agent.ComposerState {
	if w.client != nil && w.client.Welcome.Capabilities&ipc.ChatComposerV1 != 0 && view.host != nil {
		return view.host.Composer
	}
	return nil
}

func composerModelLabel(state *agent.ComposerState, id string) string {
	if name := composerModelName(state, id); name != "" {
		return name
	}
	return i18n.Text("chat.cliDefault")
}

func composerModelName(state *agent.ComposerState, id string) string {
	if state != nil {
		if id == "" {
			id = state.Default.Model
			if id == "" {
				id = state.Current.Model
			}
		}
		if model, ok := state.Model(id); ok && model.Label != "" {
			return model.Label
		}
	}
	if id == "" || id == "default" {
		return ""
	}
	return agent.ComposerModelName(id)
}

func composerDefaultEffort(state *agent.ComposerState, id string) string {
	if state == nil {
		return ""
	}
	if id == "" || id == state.Default.Model {
		if state.Default.Effort != "" {
			return state.Default.Effort
		}
	}
	model, _ := state.Model(id)
	return model.DefaultEffort
}

func (w *Window) chatComposerActions(c *ui.Context, conversation model.Conversation, view *chatView, provider agent.Descriptor, narrow bool) {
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
		w.composerModels(c, view, state, selection, narrow)
		w.composerSend(c, conversation, view, state)
	}, layout.H(34), layout.Shrink(0), layout.Middle(), layout.Gap(5), layout.PadVH(0, 3)).
		Semantics(a11y.RoleGroup, i18n.Text("chat.messageTools"))
}

func (w *Window) composerAttachments(c *ui.Context, conversation model.Conversation, view *chatView, provider agent.Descriptor, state *agent.ComposerState, selection agent.ComposerSelection) {
	items := []ui.MenuItem{{Key: "file", Label: i18n.Text("chat.quoteFile"), Icon: lucide.FileText}, {Key: "terminal", Label: i18n.Text("chat.quoteTerminal"), Icon: lucide.Terminal}}
	images := provider.ID == "codex"
	if state != nil {
		if model, ok := state.Model(selection.Model); ok {
			images = model.Images
		}
	}
	if images {
		items = append(items, ui.MenuItem{Key: "image", Label: i18n.Text("chat.addImage"), Icon: lucide.Image})
	}
	switch dismissibleDropdown(c, ui.Dropdown(c, items).Trigger(ui.TriggerClick).Placement(ui.TopStart), func() {
		ui.IconButton(c, lucide.Plus, i18n.Text("chat.attachments")).Size(30, 16)
	}).Clicked() {
	case "file":
		w.pickChatReference(conversation, view)
	case "terminal":
		w.attachChatTerminal(conversation, view)
	case "image":
		w.pickChatImage(view)
	}
}

func (w *Window) composerModels(c *ui.Context, view *chatView, state *agent.ComposerState, selection agent.ComposerSelection, narrow bool) {
	label := composerModelLabel(state, selection.Model)
	effort := selection.Effort
	if effort == "" {
		effort = composerDefaultEffort(state, selection.Model)
	}
	if effort != "" {
		label += " " + agent.EffortLabel(effort)
	}
	if state == nil {
		ui.Text(c, label).Secondary().Size(12).NoWrap().Ellipsis().Layout(layout.MinW(0))
		return
	}
	name := i18n.Text("chat.modelAndEffort")
	var button *ui.ButtonW
	if narrow {
		button = ui.Button(c, "").Small().Text().Icon(lucide.SlidersHorizontal).A11yLabel(name)
	} else {
		button = ui.Button(c, label).Small().Text().IconRight(lucide.ChevronDown).A11yLabel(name)
		button.Layout(layout.MinW(0), layout.MaxW(195))
	}
	view.composer.modelTrigger = button.ID()
	if view.composer.modelsOpen {
		c.Semantics(button.ID(), a11y.RoleButton, name, a11y.Expanded)
	}
	if button.Clicked() {
		view.composer.modelsOpen = !view.composer.modelsOpen
		view.composer.permissionsOpen = false
		view.composer.search, view.composer.searchIndex = "", -1
		view.composer.focusSearch = view.composer.modelsOpen
		c.Invalidate()
	}
}

func (w *Window) composerModelPicker(c *ui.Context, conversation model.Conversation, view *chatView) {
	state := w.composerState(view)
	if !view.composer.modelsOpen || state == nil {
		return
	}
	label := i18n.Text("chat.modelAndEffort")
	anchor, _ := c.RectOf(view.composer.modelTrigger)
	popupBackdrop(c, anchor)
	panel := ui.Overlay(c, ui.OverlayOptions{Anchor: view.composer.modelTrigger, Place: ui.TopEnd, Offset: 6}, func() {
		ui.Scroll(c, func() {
			w.composerModelPanel(c, conversation, view, state, conversation.Composer)
		}, layout.W(modelWidth.fit(c.Size().W)), layout.MaxH(panelBodyHeight(c.Size().H, 0)))
	})
	panel.Bg(c.Theme.BgElevated).Radius(10).Border(1, c.Theme.BorderSecondary).
		Shadow([]paint.Shadow{{Y: 9, Blur: 24, Color: color.NRGBA{A: 40}}}).
		Semantics(a11y.RoleDialog, label)
	escape := c.EscapeAt(panel.ID())
	if escape || c.PressedOutside(panel.ID(), view.composer.modelTrigger) {
		view.composer.modelsOpen = false
		if escape {
			c.SetFocus(view.composer.modelTrigger)
		}
		c.Invalidate()
	}
}

const composerModelRowHeight = 43

func (w *Window) composerModelPanel(c *ui.Context, conversation model.Conversation, view *chatView, state *agent.ComposerState, selection agent.ComposerSelection) {
	var search *ui.InputW
	ui.Row(c, func() {
		ui.Icon(c, lucide.Search).Size(14).Color(c.Theme.TextSecondary)
		search = ui.Input(c, &view.composer.search).Borderless().Placeholder(i18n.Text("chat.searchModelsPlaceholder")).A11yLabel(i18n.Text("chat.searchModels")).Size(ui.Small)
		search.Layout(layout.Grow(1), layout.MinW(0), layout.H(32))
	}, layout.H(38), layout.Middle(), layout.PadVH(0, 12))
	if view.composer.focusSearch {
		c.SetFocus(search.ID())
		view.composer.focusSearch = false
	}
	if search.Changed() {
		view.composer.searchIndex = 0
	}
	pickerDivider(c)

	type row struct{ id, label, detail string }
	rows := []row{{"", i18n.Text("chat.cliDefault"), composerModelName(state, "")}}
	if rows[0].detail == "" {
		rows[0].detail = i18n.Text("chat.useCLISettings")
	}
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
	rows = slices.DeleteFunc(rows, func(e row) bool {
		return !strings.Contains(strings.ToLower(e.label+" "+e.detail+" "+e.id), filter)
	})
	if len(rows) == 0 {
		ui.Text(c, i18n.Text("chat.noMatchingModels")).Size(12).Secondary().Layout(layout.PadVH(10, 12))
	} else {
		if search.Focused() {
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
					index := view.composer.searchIndex
					if index >= 0 && index < len(rows) {
						w.chooseComposerModel(conversation, view, state, selection, rows[index].id)
					}
				}
			}
		}
		listHeight := min(float32(len(rows))*composerModelRowHeight, panelBodyHeight(c.Size().H, 160))
		ui.Column(c, func() {
			list := ui.Scroll(c, func() {
				ui.Column(c, func() {
					for index, item := range rows {
						ui.Key(c, "model-"+item.id, func() {
							selected := selection.Model == item.id
							highlighted := search.Focused() && view.composer.searchIndex == index
							if composerModelRow(c, item.label, item.detail, selected, highlighted) {
								w.chooseComposerModel(conversation, view, state, selection, item.id)
							}
						})
					}
				}, layout.Fill())
			}, layout.H(listHeight), layout.MinW(0))
			if search.Focused() && view.composer.searchIndex >= 0 {
				list.Reveal(float64(view.composer.searchIndex*composerModelRowHeight), composerModelRowHeight)
			}
		}, layout.PadVH(4, 4))
	}
	if state.Problem != "" {
		ui.Text(c, state.Problem).Size(11).Secondary().Layout(layout.PadVH(4, 12))
	}
	active, hasModel := state.Model(selection.Model)
	if selection.Model != "" && !hasModel {
		ui.Text(c, i18n.Text("chat.savedModelUnavailable")).Size(11).Secondary().Layout(layout.PadVH(4, 12))
	}
	if len(active.Efforts) != 0 || len(active.Speeds) != 0 || state.SpeedProblem != "" {
		pickerDivider(c)
		ui.Column(c, func() {
			if len(active.Efforts) != 0 {
				w.composerEffort(c, conversation, view, selection, state, active.Efforts)
			}
			if len(active.Speeds) != 0 {
				w.composerSpeed(c, conversation, view, selection, state, active.Speeds)
			} else if state.SpeedProblem != "" {
				ui.Text(c, state.SpeedProblem).Size(11).Secondary()
			}
		}, layout.PadVH(6, 12), layout.Gap(4))
	}
}

func composerModelRow(c *ui.Context, label, detail string, selected, highlighted bool) bool {
	row := ui.Row(c, func() {
		ui.Column(c, func() {
			ui.Text(c, label).Size(13).NoWrap().Ellipsis()
			ui.Text(c, detail).Secondary().Size(11).NoWrap().Ellipsis()
		}, layout.Grow(1), layout.MinW(0))
		if selected {
			ui.Icon(c, lucide.Check).Size(14).Color(c.Theme.TextSecondary)
		}
	}, layout.Fill(), layout.H(composerModelRowHeight), layout.Middle(), layout.PadVH(0, 8), layout.Gap(6)).
		Radius(7).Semantics(a11y.RoleButton, label)
	interaction := row.Focusable(input.CursorPointer)
	switch {
	case selected:
		row.A11yState(a11y.Selected)
		row.Bg(theme.Mix(c.Theme.BgElevated, c.Theme.Text, 0.12))
	case interaction.Hovered || interaction.FocusVisible || highlighted:
		row.Bg(theme.Mix(c.Theme.BgElevated, c.Theme.Text, 0.05))
	}
	if interaction.FocusVisible {
		row.Border(1, c.Theme.TextSecondary)
	}
	return interaction.Clicked
}

func (w *Window) composerEffort(c *ui.Context, conversation model.Conversation, view *chatView, selection agent.ComposerSelection, state *agent.ComposerState, efforts []agent.ComposerOption) {
	fallback := composerDefaultEffort(state, selection.Model)
	if _, ok := agent.ComposerOptionByID(efforts, fallback); !ok {
		efforts = append([]agent.ComposerOption{{Label: i18n.Text("chat.effortAuto")}}, efforts...)
		fallback = ""
	}
	current := selection.Effort
	if current == "" {
		current = fallback
	}
	ui.Row(c, func() {
		ui.Text(c, i18n.Text("chat.reasoningEffort")).Size(12).Secondary().Layout(layout.Grow(1))
		ui.Row(c, func() {
			for _, option := range efforts {
				ui.Key(c, "effort-"+option.ID, func() {
					label := option.Label
					if label == "" {
						label = agent.EffortLabel(option.ID)
					}
					if composerOptionButton(c, label, nil, option.ID == current, false, view.sending) {
						selection.Effort = option.ID
						if option.ID == fallback {
							selection.Effort = ""
						}
						w.saveComposer(conversation, view, selection, false)
					}
				})
			}
		}, layout.WrapItems(), layout.End(), layout.Gap(2), layout.MinW(0))
	}, layout.Middle(), layout.Gap(6))
}

func composerOptionButton(c *ui.Context, label string, glyph *icon.Icon, selected, outline, disabled bool) bool {
	ink := c.Theme.TextSecondary
	if selected {
		ink = c.Theme.Text
	}
	button := ui.Row(c, func() {
		if glyph != nil {
			ui.Icon(c, glyph).Size(13).Color(ink)
		}
		ui.Text(c, label).Size(12).Color(ink).NoWrap()
	}, layout.H(24), layout.PadVH(0, 7), layout.Middle(), layout.Gap(5)).Radius(6)
	button.Semantics(a11y.RoleButton, label)
	if outline {
		button.Border(1, c.Theme.BorderSecondary)
	}
	if selected {
		button.A11yState(a11y.Selected)
		button.Bg(theme.Mix(c.Theme.BgElevated, c.Theme.Text, 0.12))
	}
	if disabled {
		button.A11yState(a11y.Disabled)
		return false
	}
	action := button.Focusable(input.CursorPointer)
	if !selected && action.Hovered {
		button.Bg(theme.Mix(c.Theme.BgElevated, c.Theme.Text, 0.05))
	}
	if action.FocusVisible {
		button.Border(1, c.Theme.TextSecondary)
	}
	return action.Clicked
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
	current := selection.Speed
	if current == "" {
		current = state.Default.Speed
	}
	ui.Row(c, func() {
		ui.Text(c, i18n.Text("chat.speed")).Size(12).Secondary().Layout(layout.Grow(1))
		standard, hasStandard := agent.ComposerOptionByID(speeds, agent.StandardSpeed)
		if len(speeds) == 2 && hasStandard {
			fast := speeds[0]
			if fast.ID == standard.ID {
				fast = speeds[1]
			}
			if composerOptionButton(c, i18n.Text("chat.fast"), lucide.Zap, current == fast.ID, true, view.sending) {
				selection.Speed = fast.ID
				if current == fast.ID {
					selection.Speed = standard.ID
				}
				if selection.Speed == state.Default.Speed || selection.Speed == standard.ID && state.Default.Speed == "" {
					selection.Speed = ""
				}
				w.saveComposer(conversation, view, selection, false)
			}
			return
		}
		for _, option := range speeds {
			ui.Key(c, "speed-"+option.ID, func() {
				if composerOptionButton(c, option.Label, nil, option.ID == current, true, view.sending) {
					selection.Speed = option.ID
					if option.ID == state.Default.Speed {
						selection.Speed = ""
					}
					w.saveComposer(conversation, view, selection, false)
				}
			})
		}
	}, layout.Middle(), layout.Gap(6), layout.WrapItems())
}

func (w *Window) composerPermissions(c *ui.Context, conversation model.Conversation, view *chatView, state *agent.ComposerState) {
	selection := conversation.Composer
	effective := selection.Permission
	if effective == "" {
		effective = state.Current.Permission
	}
	glyph := lucide.Shield
	if option, ok := agent.ComposerOptionByID(state.Permissions, effective); ok && option.Dangerous {
		glyph = lucide.ShieldAlert
	}
	name := i18n.Text("chat.permissionMode")
	trigger := ui.Div(c, layout.Shrink(0))
	trigger.Body(func() {
		button := ui.IconButton(c, glyph, name).Size(30, 16)
		if glyph == lucide.ShieldAlert {
			button.Color(c.Theme.Error.Base)
		}
		if button.Clicked() {
			view.composer.permissionsOpen = !view.composer.permissionsOpen
			view.composer.modelsOpen = false
			c.Invalidate()
		}
	})
	view.composer.permissionTrigger = trigger.ID()
	if view.composer.confirmOpen {
		option, _ := agent.ComposerOptionByID(state.Permissions, view.composer.permission)
		dialog := adaptiveModal(c, &view.composer.confirmOpen, i18n.Text("chat.confirmPermission"), confirmWidth).OkText(i18n.Text("chat.confirmSwitch")).CancelText(i18n.Text("chat.cancel")).Danger()
		scrollModalBody(c, dialog, true, func() {
			ui.Text(c, i18n.Text("chat.nextTurnPermission", "mode", option.Label))
		})
		if dialog.Ok() && option.ID != "" {
			selection.Permission = option.ID
			w.saveComposer(conversation, view, selection, true)
		}
	}
}

// composerPermissionPicker draws the permission choices as a panel of
// two-line rows, matching the model picker.
func (w *Window) composerPermissionPicker(c *ui.Context, conversation model.Conversation, view *chatView) {
	state := w.composerState(view)
	if !view.composer.permissionsOpen || state == nil || len(state.Permissions) == 0 {
		view.composer.permissionsOpen = false
		return
	}
	label := i18n.Text("chat.permissionMode")
	trigger := view.composer.permissionTrigger
	anchor, _ := c.RectOf(trigger)
	popupBackdrop(c, anchor)
	selection := conversation.Composer
	choose := func(id string) {
		view.composer.permissionsOpen = false
		option, ok := agent.ComposerOptionByID(state.Permissions, id)
		switch {
		case id != "" && !ok:
		case ok && option.Dangerous:
			view.composer.permission = option.ID
			view.composer.confirmOpen = true
		default:
			selection.Permission = id
			w.saveComposer(conversation, view, selection, false)
		}
		c.Invalidate()
	}
	panel := ui.Overlay(c, ui.OverlayOptions{Anchor: trigger, Place: ui.TopStart, Offset: 6}, func() {
		ui.Scroll(c, func() {
			ui.Column(c, func() {
				ui.Row(c, func() {
					ui.Text(c, label).Size(12).Weight(text.Medium).Secondary().NoWrap()
				}, layout.H(26), layout.Middle(), layout.PadVH(0, 8))
				ui.Disabled(c, view.sending, func() {
					detail := i18n.Text("chat.useCLISettings")
					if current, ok := agent.ComposerOptionByID(state.Permissions, state.Current.Permission); ok {
						title, _ := permissionText(current)
						detail = i18n.Text("chat.permissionFollowsCLI", "mode", title)
					}
					ui.Key(c, "permission-default", func() {
						if composerPermissionRow(c, lucide.SquareTerminal, i18n.Text("chat.cliDefault"), detail, selection.Permission == "", false) {
							choose("")
						}
					})
					for _, option := range state.Permissions {
						ui.Key(c, "permission-"+option.ID, func() {
							title, detail := permissionText(option)
							if composerPermissionRow(c, permissionGlyph(option), title, detail, selection.Permission == option.ID, option.Dangerous) {
								choose(option.ID)
							}
						})
					}
				})
			}, layout.Fill(), layout.PadVH(6, 6), layout.Gap(2))
		}, layout.W(permissionWidth.fit(c.Size().W)), layout.MaxH(panelBodyHeight(c.Size().H, 0)))
	})
	panel.Bg(c.Theme.BgElevated).Radius(10).Border(1, c.Theme.BorderSecondary).
		Shadow([]paint.Shadow{{Y: 9, Blur: 24, Color: color.NRGBA{A: 40}}}).
		Semantics(a11y.RoleDialog, label)
	escape := c.EscapeAt(panel.ID())
	if escape || c.PressedOutside(panel.ID(), trigger) {
		view.composer.permissionsOpen = false
		if escape {
			c.SetFocus(trigger)
		}
		c.Invalidate()
	}
}

// permissionText splits a permission into a short title and a one-line
// explanation. Built-in Codex and Claude modes get a plain description;
// other agents keep the detail they report.
func permissionText(option agent.ComposerOption) (title, detail string) {
	title, suffix, _ := strings.Cut(option.Label, " · ")
	switch {
	case option.Detail != "":
		return title, option.Detail
	case option.ID == "read-only":
		return title, i18n.Text("chat.permissionReadOnlyDetail")
	case option.ID == "workspace-write":
		return title, i18n.Text("chat.permissionWorkspaceDetail")
	case option.ID == "full-access":
		return title, i18n.Text("chat.permissionFullAccessDetail")
	case option.ID == "default":
		return title, i18n.Text("chat.permissionConfirmDetail")
	case option.ID == "acceptEdits":
		return title, i18n.Text("chat.permissionAcceptEditsDetail")
	case option.ID == "plan":
		return title, i18n.Text("chat.permissionPlanDetail")
	case option.ID == "bypassPermissions":
		return title, i18n.Text("chat.permissionBypassDetail")
	}
	return title, suffix
}

func permissionGlyph(option agent.ComposerOption) *icon.Icon {
	switch {
	case option.Dangerous:
		return lucide.ShieldAlert
	case option.ID == "read-only" || option.ID == "plan":
		return lucide.Eye
	case option.ID == "workspace-write" || option.ID == "acceptEdits":
		return lucide.PencilLine
	case option.ID == "default":
		return lucide.ShieldCheck
	}
	return lucide.Shield
}

const composerPermissionRowHeight = 46

func composerPermissionRow(c *ui.Context, glyph *icon.Icon, title, detail string, selected, danger bool) bool {
	iconColor, tile := c.Theme.TextSecondary, theme.Mix(c.Theme.BgElevated, c.Theme.Text, 0.06)
	if danger {
		iconColor, tile = c.Theme.Error.Base, theme.Mix(c.Theme.BgElevated, c.Theme.Error.Base, 0.12)
	}
	row := ui.Row(c, func() {
		ui.Row(c, func() {
			ui.Icon(c, glyph).Size(15).Color(iconColor)
		}, layout.W(28), layout.H(28), layout.Shrink(0), layout.Middle(), layout.Center()).Bg(tile).Radius(7)
		ui.Column(c, func() {
			ui.Text(c, title).Size(13).NoWrap().Ellipsis()
			if detail != "" {
				ui.Text(c, detail).Secondary().Size(11).NoWrap().Ellipsis()
			}
		}, layout.Grow(1), layout.MinW(0), layout.Gap(1))
		if selected {
			ui.Icon(c, lucide.Check).Size(14).Color(c.Theme.TextSecondary)
		}
	}, layout.Fill(), layout.H(composerPermissionRowHeight), layout.Middle(), layout.PadVH(0, 8), layout.Gap(10)).
		Radius(7).Semantics(a11y.RoleButton, title)
	interaction := row.Focusable(input.CursorPointer)
	switch {
	case selected:
		row.A11yState(a11y.Selected)
		row.Bg(theme.Mix(c.Theme.BgElevated, c.Theme.Text, 0.08))
	case interaction.Hovered || interaction.FocusVisible:
		row.Bg(theme.Mix(c.Theme.BgElevated, c.Theme.Text, 0.05))
	}
	return interaction.Clicked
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
		if composerSendButton(c, true, view.sending) {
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
	clicked := composerSendButton(c, false, blocked)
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

func composerSendButton(c *ui.Context, stopping, disabled bool) bool {
	label := i18n.Text("chat.send")
	bg, ink := c.Theme.Text, c.Theme.BgElevated
	if stopping || disabled {
		bg = theme.Mix(c.Theme.BgElevated, c.Theme.Text, 0.07)
		ink = c.Theme.Text
	}
	if stopping {
		label = i18n.Text("chat.stop")
	}
	if disabled {
		ink = c.Theme.TextDisabled
	}
	button := ui.Row(c, func() {
		if stopping {
			ui.Row(c, func() {}, layout.W(10), layout.H(10)).Bg(ink).Radius(2)
		} else {
			ui.Icon(c, lucide.ArrowUp).Size(16).Color(ink)
		}
	}, layout.W(30), layout.H(30), layout.Center(), layout.Middle()).Bg(bg).Radius(15).
		Semantics(a11y.RoleButton, label)
	if disabled {
		button.A11yState(a11y.Disabled)
		return false
	}
	action := button.Focusable(input.CursorPointer)
	if action.Hovered {
		button.Bg(theme.Mix(bg, ink, 0.1))
	}
	if action.FocusVisible {
		button.Border(1, c.Theme.TextSecondary)
	}
	return action.Clicked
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
	return ""
})

func (w *Window) composerStatus(c *ui.Context, conversation model.Conversation) {
	host := conversation.Key.HostID
	if host == "local" || host == "" {
		host = localComposerComputerName()
		if host == "" {
			host = i18n.Text("picker.local")
		}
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
