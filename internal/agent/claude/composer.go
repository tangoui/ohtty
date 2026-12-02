package claude

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
)

const BypassPermission = "bypassPermissions"

type composerInit struct {
	Models []struct {
		Value, ResolvedModel, DisplayName string
		SupportedEffortLevels             []string
		SupportsFastMode                  bool
	}
	Account    struct{ APIProvider string }
	Permission string `json:"current_permission_mode"`
	FastState  string `json:"fast_mode_state"`
	FastReason string `json:"fast_mode_disabled_reason"`
}

func (i composerInit) state() agent.ComposerState {
	state := agent.ComposerState{
		Default: agent.ComposerSelection{Permission: i.Permission},
		Permissions: []agent.ComposerOption{
			{ID: "default", Label: "每次按规则确认"},
			{ID: "acceptEdits", Label: "自动接受文件编辑"},
			{ID: "plan", Label: "计划模式"},
			{ID: BypassPermission, Label: "跳过权限审批", Dangerous: true},
		},
	}
	provider := i.Account.APIProvider
	if provider == "" || provider == "firstParty" {
		provider = "Anthropic"
	}
	for _, row := range i.Models {
		if row.Value == "" {
			continue
		}
		model := agent.ComposerModel{ID: row.Value, ModelID: row.ResolvedModel, Label: row.DisplayName, Provider: provider}
		if model.ModelID == "" {
			model.ModelID = model.ID
		}
		if model.Label == "" {
			model.Label = model.ID
		}
		for _, effort := range row.SupportedEffortLevels {
			model.Efforts = append(model.Efforts, agent.ComposerOption{ID: effort, Label: agent.EffortLabel(effort)})
		}
		if row.SupportsFastMode && (i.FastReason == "" || i.FastReason == "sdk_opt_in_required") {
			model.Speeds = []agent.ComposerOption{{ID: "fast", Label: "快速"}, {ID: agent.StandardSpeed, Label: "标准"}}
		}
		if row.Value == "default" {
			state.Default.Model = row.Value
		}
		state.Models = append(state.Models, model)
	}
	if i.FastState == "on" {
		state.Default.Speed = "fast"
	}
	if i.FastReason != "" && i.FastReason != "sdk_opt_in_required" {
		state.SpeedProblem = "Claude 快速模式不可用 · " + i.FastReason
	}
	state.Current = state.Default
	return state
}

type composerReply struct {
	Subtype   string
	RequestID string `json:"request_id"`
	Response  json.RawMessage
	Error     string
}

func (r *run) receiveComposer(raw json.RawMessage) bool {
	var frame struct {
		Type, Subtype, Model string
		Response             composerReply
		PermissionMode       string
		FastState            string `json:"fast_mode_state"`
	}
	if json.Unmarshal(raw, &frame) != nil {
		return false
	}
	r.mutex.Lock()
	defer r.mutex.Unlock()
	switch frame.Type {
	case "control_response":
		if receiver := r.composerReplies[frame.Response.RequestID]; receiver != nil {
			select {
			case receiver <- frame.Response:
			default:
			}
		}
		return true
	case "system", "result":
		if frame.FastState == "on" {
			r.composer.Current.Speed = "fast"
		} else if frame.FastState == "off" {
			r.composer.Current.Speed = agent.StandardSpeed
		}
		if frame.PermissionMode != "" {
			r.composer.Current.Permission = frame.PermissionMode
		}
	}
	return false
}

func (r *run) callComposer(ctx context.Context, subtype string, fields map[string]any, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := rand.Text()
	channel := make(chan composerReply, 1)
	r.mutex.Lock()
	r.composerReplies[id] = channel
	r.mutex.Unlock()
	defer func() {
		r.mutex.Lock()
		delete(r.composerReplies, id)
		r.mutex.Unlock()
	}()
	fields["subtype"] = subtype
	if err := r.process.Write(map[string]any{"type": "control_request", "request_id": id, "request": fields}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.process.Done():
		return errors.New("Claude 已退出")
	case reply := <-channel:
		if reply.Subtype != "success" {
			return fmt.Errorf("Claude %s: %s", subtype, reply.Error)
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(reply.Response, result)
	}
}

func (r *run) discoverComposer(ctx context.Context) {
	defer close(r.composerReady)
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var info composerInit
	err := r.callComposer(ctx, "initialize", map[string]any{}, &info)
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if err != nil {
		r.composer.Problem = "Claude 会话设置暂不可用"
		return
	}
	r.composer = info.state()
}

func (r *run) ComposerState() agent.ComposerState {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.composer
}

func (r *run) BypassReady() bool { return r.bypassReady }

func (r *run) PrepareComposer(ctx context.Context, selection agent.ComposerSelection) error {
	if selection != (agent.ComposerSelection{}) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-r.composerReady:
		}
	}
	state := r.ComposerState()
	if err := state.Validate(selection); err != nil {
		return err
	}
	previous := r.appliedComposer
	if previous.Model != selection.Model {
		var model any
		if selection.Model != "" {
			model = selection.Model
		}
		var ack struct{ Model string }
		if err := r.callComposer(ctx, "set_model", map[string]any{"model": model}, &ack); err != nil {
			return err
		}
		r.appliedComposer.Model = selection.Model
		r.mutex.Lock()
		r.composer.Current.Model = selection.Model
		if selection.Model == "" {
			r.composer.Current.Model = state.Default.Model
		}
		r.mutex.Unlock()
	}
	if previous.Effort != selection.Effort || previous.Speed != selection.Speed ||
		previous.Model != selection.Model && selection.Speed != "" {
		settings := make(map[string]any)
		if previous.Effort != selection.Effort {
			settings["effortLevel"] = nil
			if selection.Effort != "" {
				settings["effortLevel"] = selection.Effort
			}
		}
		if previous.Speed != selection.Speed || selection.Speed != "" {
			settings["fastMode"] = nil
			if selection.Speed != "" {
				settings["fastMode"] = selection.Speed == "fast"
			}
		}
		if err := r.callComposer(ctx, "apply_flag_settings", map[string]any{"settings": settings}, nil); err != nil {
			return err
		}
		r.appliedComposer.Effort, r.appliedComposer.Speed = selection.Effort, selection.Speed
		r.mutex.Lock()
		r.composer.Current.Effort = selection.Effort
		r.mutex.Unlock()
	}
	if previous.Permission == selection.Permission && !r.permissionUncertain {
		return nil
	}
	mode := selection.Permission
	if mode == "" {
		mode = state.Default.Permission
		if mode == "" {
			mode = "default"
		}
	}
	var confirmed struct{ Mode string }
	r.permissionUncertain = true
	if err := r.callComposer(ctx, "set_permission_mode", map[string]any{"mode": mode}, &confirmed); err != nil {
		return err
	}
	if confirmed.Mode != "" && confirmed.Mode != mode {
		return fmt.Errorf("Claude 当前权限为 %s", confirmed.Mode)
	}
	r.permissionUncertain = false
	r.appliedComposer.Permission = selection.Permission
	r.mutex.Lock()
	r.composer.Current.Permission = mode
	r.mutex.Unlock()
	return nil
}
