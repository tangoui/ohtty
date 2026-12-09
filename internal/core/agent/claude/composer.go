package claude

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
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
	settings   composerSettings
}

type composerSettings struct {
	Effective struct{ Model string }
	Applied   struct{ Model, Effort string }
}

func (i composerInit) state() agent.ComposerState {
	state := agent.ComposerState{
		Default: agent.ComposerSelection{Permission: i.Permission},
		Permissions: []agent.ComposerOption{
			agent.LocalizedComposerOption("default", "backend.claudeConfirm", false),
			agent.LocalizedComposerOption("acceptEdits", "backend.claudeAcceptEdits", false),
			agent.LocalizedComposerOption("plan", "backend.claudePlan", false),
			agent.LocalizedComposerOption(BypassPermission, "backend.claudeBypass", true),
		},
	}
	provider := i.Account.APIProvider
	if provider == "" || provider == "firstParty" {
		provider = "Anthropic"
	}
	var fallback agent.ComposerModel
	for _, row := range i.Models {
		if row.Value == "" {
			continue
		}
		model := agent.ComposerModel{ID: row.Value, ModelID: row.ResolvedModel, Label: row.DisplayName, Provider: provider}
		if model.ModelID == "" {
			model.ModelID = model.ID
		}
		friendly := agent.ComposerModelName(model.ModelID)
		// Some CLI versions return only the family name in displayName.
		if strings.HasPrefix(strings.ToLower(friendly), strings.ToLower(model.Label)+" ") {
			model.Label = friendly
		}
		for _, effort := range row.SupportedEffortLevels {
			model.Efforts = append(model.Efforts, agent.ComposerOption{ID: effort, Label: agent.EffortLabel(effort)})
		}
		if row.SupportsFastMode && (i.FastReason == "" || i.FastReason == "sdk_opt_in_required") {
			model.Speeds = []agent.ComposerOption{
				agent.LocalizedComposerOption("fast", "backend.composerFast", false),
				agent.LocalizedComposerOption(agent.StandardSpeed, "backend.composerStandard", false),
			}
		}
		if row.Value == "default" {
			fallback = model
			continue
		}
		state.Models = append(state.Models, model)
	}
	agent.NameComposerModels(state.Models)
	actualModel := i.settings.Applied.Model
	if actualModel == "" {
		actualModel = fallback.ModelID
	}
	if actualModel != "" {
		for _, model := range state.Models {
			if model.ModelID == actualModel || model.ID == actualModel {
				fallback = model
				break
			}
		}
		if fallback.ID == "default" || fallback.ID == "" {
			fallback.ModelID = actualModel
			fallback.Label = agent.ComposerModelName(actualModel)
			fallback.Provider = provider
		}
		fallback.ID = "default"
		state.Default.Model = fallback.ID
		state.Models = append([]agent.ComposerModel{fallback}, state.Models...)
	}
	state.Default.Effort = i.settings.Applied.Effort
	if i.FastState == "on" {
		state.Default.Speed = "fast"
	}
	if i.FastReason != "" && i.FastReason != "sdk_opt_in_required" {
		state.SetSpeedProblem(i18n.NewError("backend.claudeFastUnavailable", "reason", i.FastReason))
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
		return i18n.NewError("backend.claudeExited")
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
	if err == nil {
		// initialize lists the model behind the default alias. get_settings
		// also reports the active model and effort from the user's CLI settings.
		settingsCtx, cancel := context.WithTimeout(ctx, time.Second)
		_ = r.callComposer(settingsCtx, "get_settings", map[string]any{}, &info.settings)
		cancel()
	}
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if err != nil {
		r.composer.SetProblem(i18n.NewError("backend.claudeSettingsUnavailable"))
		return
	}
	r.composer = info.state()
	r.composerDefaultModel = info.settings.Effective.Model
	if actual := info.settings.Applied.Model; r.composerDefaultModel == "" && actual != "" {
		for _, row := range info.Models {
			if row.Value == "default" && row.ResolvedModel != actual {
				r.composerDefaultModel = actual
				break
			}
		}
	}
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
		} else if r.composerDefaultModel != "" {
			// Null restores Claude's built-in model, so explicitly restore a
			// model supplied by CLI settings or the launch environment.
			model = r.composerDefaultModel
		}
		if err := r.callComposer(ctx, "set_model", map[string]any{"model": model}, nil); err != nil {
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
		return i18n.NewError("backend.claudeCurrentPermission", "mode", confirmed.Mode)
	}
	r.permissionUncertain = false
	r.appliedComposer.Permission = selection.Permission
	r.mutex.Lock()
	r.composer.Current.Permission = mode
	r.mutex.Unlock()
	return nil
}
