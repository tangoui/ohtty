package codex

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
)

type modelListEntry struct {
	ID, Model, DisplayName    string
	IsDefault, Hidden         bool
	DefaultReasoningEffort    string
	InputModalities           []string
	SupportedReasoningEfforts []struct{ ReasoningEffort, Description string }
	ServiceTiers              []struct{ ID, Name, Description string }
	AdditionalSpeedTiers      []string
}

type modelListPage struct {
	Data       []modelListEntry
	NextCursor string
}

type composerConfig struct {
	state         agent.ComposerState
	baseline      threadResult
	modelDefaults map[string]string
	applied       agent.ComposerSelection
	perTurnSpeed  bool
	permissions   map[string]codexPermission
}

type codexPermission struct {
	approval, sandbox json.RawMessage
}

func (r *run) setComposerBaseline(base threadResult) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.composer.baseline = base
	r.composer.state.Default = agent.ComposerSelection{Model: base.Model, Effort: base.ReasoningEffort, Speed: base.ServiceTier}
	r.composer.state.Current = r.composer.state.Default
}

func (r *run) discoverComposer(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var config struct {
		SupportsIndependentSpeedModes bool
		Requirements                  *struct {
			AllowedApprovalPolicies []string
			AllowedSandboxModes     []string
		}
	}
	if err := r.call(ctx, "configRequirements/read", map[string]any{}, &config); err == nil {
		var approvals, sandboxes []string
		if config.Requirements != nil {
			approvals, sandboxes = config.Requirements.AllowedApprovalPolicies, config.Requirements.AllowedSandboxModes
		}
		r.setComposerPermissions(approvals, sandboxes)
	}
	params := map[string]any{"limit": 100}
	if provider := r.composer.baseline.ModelProvider; provider != "" {
		params["modelProvider"] = provider
	}
	var models []modelListEntry
	seen := map[string]bool{}
	for {
		var page modelListPage
		if err := r.call(ctx, "model/list", params, &page); err != nil {
			r.mutex.Lock()
			r.composer.state.Problem = "Codex 模型列表暂不可用"
			r.mutex.Unlock()
			return
		}
		models = append(models, page.Data...)
		if page.NextCursor == "" || seen[page.NextCursor] || len(models) >= 1000 {
			break
		}
		seen[page.NextCursor] = true
		params["cursor"] = page.NextCursor
	}
	r.setComposerModels(models, config.SupportsIndependentSpeedModes)
}

func (r *run) setComposerModels(list []modelListEntry, perTurn bool) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.composer.perTurnSpeed = perTurn
	r.composer.modelDefaults = make(map[string]string)
	var models []agent.ComposerModel
	seen := make(map[string]bool)
	for _, row := range list {
		if row.Hidden || row.Model == "" || seen[row.Model] {
			continue
		}
		seen[row.Model] = true
		model := agent.ComposerModel{ID: row.Model, ModelID: row.Model, Label: row.DisplayName,
			Provider: r.composer.baseline.ModelProvider, Images: len(row.InputModalities) == 0 || slices.Contains(row.InputModalities, "image")}
		if model.Label == "" {
			model.Label = row.Model
		}
		for _, effort := range row.SupportedReasoningEfforts {
			model.Efforts = append(model.Efforts, agent.ComposerOption{ID: effort.ReasoningEffort, Label: agent.EffortLabel(effort.ReasoningEffort), Detail: effort.Description})
		}
		if perTurn {
			for _, tier := range row.ServiceTiers {
				if tier.ID != "" && tier.ID != "default" {
					model.Speeds = append(model.Speeds, agent.ComposerOption{ID: tier.ID, Label: tier.Name, Detail: tier.Description})
				}
			}
		}
		if len(model.Speeds) > 0 {
			model.Speeds = append(model.Speeds, agent.ComposerOption{ID: agent.StandardSpeed, Label: "标准"})
		}
		r.composer.modelDefaults[row.Model] = row.DefaultReasoningEffort
		models = append(models, model)
		if row.IsDefault && r.composer.state.Default.Model == "" {
			r.composer.state.Default.Model = row.Model
		}
	}
	r.composer.state.Models = models
}

func (r *run) setComposerPermissions(approvals, sandboxes []string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	base := r.composer.baseline
	if len(base.ApprovalPolicy) == 0 || len(base.Sandbox) == 0 {
		return
	}
	var initial struct{ Type string }
	_ = json.Unmarshal(base.Sandbox, &initial)
	r.composer.permissions = make(map[string]codexPermission)
	available := func(values []string, value string) bool { return values == nil || slices.Contains(values, value) }
	for _, preset := range []struct {
		id, label, approval, mode, sandboxType string
		dangerous                              bool
	}{
		{"read-only", "只读 · 按需审批", "on-request", "read-only", "readOnly", false},
		{"workspace-write", "工作区写入 · 按需审批", "on-request", "workspace-write", "workspaceWrite", false},
		{"full-access", "完全访问 · 无审批", "never", "danger-full-access", "dangerFullAccess", true},
	} {
		if !available(approvals, preset.approval) || !available(sandboxes, preset.mode) {
			continue
		}
		approval, _ := json.Marshal(preset.approval)
		sandbox, _ := json.Marshal(map[string]string{"type": preset.sandboxType})
		if initial.Type == preset.sandboxType {
			sandbox = base.Sandbox
			if string(approval) == string(base.ApprovalPolicy) {
				r.composer.state.Default.Permission = preset.id
				r.composer.state.Current.Permission = preset.id
			}
		}
		r.composer.permissions[preset.id] = codexPermission{approval, sandbox}
		r.composer.state.Permissions = append(r.composer.state.Permissions, agent.ComposerOption{ID: preset.id, Label: preset.label, Dangerous: preset.dangerous})
	}
}

func (r *run) ComposerState() agent.ComposerState {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return r.composer.state
}

func (r *run) PrepareComposer(_ context.Context, selection agent.ComposerSelection) error {
	return r.composerTurnParams(make(map[string]any), selection)
}

func (r *run) composerTurnParams(params map[string]any, selection agent.ComposerSelection) error {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	c := &r.composer
	if err := c.state.Validate(selection); err != nil {
		return err
	}
	model := selection.Model
	if model == "" && c.applied.Model != "" {
		model = c.state.Default.Model
		if model == "" {
			return errors.New("Codex 未回报默认模型")
		}
	}
	if model != "" {
		params["model"] = model
	}
	effort := selection.Effort
	if effort == "" && (c.applied.Effort != "" || c.applied.Model != selection.Model) {
		if selection.Model == "" {
			effort = c.baseline.ReasoningEffort
		}
		if effort == "" {
			target, _ := c.state.Model(selection.Model)
			effort = c.modelDefaults[target.ID]
		}
		if effort == "" && c.applied.Effort != "" {
			return errors.New("Codex 未回报可恢复的默认推理强度")
		}
	}
	if effort != "" {
		params["effort"] = effort
	}
	if selection.Speed != "" && c.perTurnSpeed {
		tier := selection.Speed
		if tier == agent.StandardSpeed {
			tier = "default"
		}
		params["serviceTierForTurn"] = tier
	}
	if selection.Permission != "" {
		policy := c.permissions[selection.Permission]
		params["approvalPolicy"], params["sandboxPolicy"] = policy.approval, policy.sandbox
	} else if c.applied.Permission != "" {
		params["approvalPolicy"], params["sandboxPolicy"] = c.baseline.ApprovalPolicy, c.baseline.Sandbox
	}
	return nil
}

func (r *run) markComposerApplied(selection agent.ComposerSelection) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.composer.applied = selection
	actual := r.composer.state.Default
	if selection.Model != "" {
		actual.Model = selection.Model
		actual.Effort = r.composer.modelDefaults[selection.Model]
	}
	if selection.Effort != "" {
		actual.Effort = selection.Effort
	}
	if selection.Speed != "" {
		actual.Speed = selection.Speed
	}
	if selection.Permission != "" {
		actual.Permission = selection.Permission
	}
	r.composer.state.Current = actual
}
