package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
)

type configValue struct {
	Value, Name, Description string
	Options                  []configValue
}

type configOption struct {
	ID, Category, Type string
	CurrentValue       json.RawMessage
	Options            []configValue
}

type composerConfig struct {
	ConfigOptions []configOption
	Models        struct {
		CurrentModelID  string
		AvailableModels []struct{ ModelID, Name, Description string }
	}
	Modes struct {
		CurrentModeID  string
		AvailableModes []struct{ ID, Name, Description string }
	}
}

func (o configOption) current() string {
	if o.Type == "boolean" && o.Category == "speed" {
		if string(o.CurrentValue) == "true" {
			return "fast"
		}
		return agent.StandardSpeed
	}
	var value string
	_ = json.Unmarshal(o.CurrentValue, &value)
	return value
}

func (o configOption) choices() []agent.ComposerOption {
	if o.Type == "boolean" && o.Category == "speed" {
		return []agent.ComposerOption{
			agent.LocalizedComposerOption("fast", "backend.composerFast", false),
			agent.LocalizedComposerOption(agent.StandardSpeed, "backend.composerStandard", false),
		}
	}
	var result []agent.ComposerOption
	for _, group := range o.Options {
		values := group.Options
		if group.Value != "" {
			values = []configValue{group}
		}
		for _, item := range values {
			if item.Value != "" {
				result = append(result, agent.ComposerOption{ID: item.Value, Label: item.Name, Detail: item.Description,
					Dangerous: o.Category == "mode" && acpDangerous(item.Value, item.Name, item.Description)})
			}
		}
	}
	return result
}

func acpDangerous(id, name, description string) bool {
	label := strings.ToLower(id + " " + name + " " + description)
	for _, indicator := range []string{"bypass", "yolo", "skip permission", "full access", "auto-approve", "without approval"} {
		if strings.Contains(label, indicator) {
			return true
		}
	}
	return false
}

func (c composerConfig) option(category string) configOption {
	for _, option := range c.ConfigOptions {
		if option.Category == category {
			return option
		}
	}
	return configOption{}
}

func (c composerConfig) state(provider string) agent.ComposerState {
	var state agent.ComposerState
	model, effort, speed, mode := c.option("model"), c.option("thought_level"), c.option("speed"), c.option("mode")
	state.Current = agent.ComposerSelection{Model: model.current(), Effort: effort.current(), Speed: speed.current(), Permission: mode.current()}
	models := model.choices()
	if model.ID == "" {
		state.Current.Model = c.Models.CurrentModelID
		for _, item := range c.Models.AvailableModels {
			models = append(models, agent.ComposerOption{ID: item.ModelID, Label: item.Name})
		}
	}
	for _, item := range models {
		choice := agent.ComposerModel{ID: item.ID, ModelID: item.ID, Label: item.Label, Provider: provider}
		if item.ID == state.Current.Model {
			choice.Efforts, choice.Speeds = effort.choices(), speed.choices()
		}
		state.Models = append(state.Models, choice)
	}
	agent.NameComposerModels(state.Models)
	state.Permissions = mode.choices()
	if mode.ID == "" {
		state.Current.Permission = c.Modes.CurrentModeID
		for _, item := range c.Modes.AvailableModes {
			state.Permissions = append(state.Permissions, agent.ComposerOption{ID: item.ID, Label: item.Name, Detail: item.Description, Dangerous: acpDangerous(item.ID, item.Name, item.Description)})
		}
	}
	return state
}

func (s *session) ComposerState() agent.ComposerState {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	state := s.composer.state(s.provider)
	state.Default = s.composerDefault
	return state
}

func (s *session) receiveComposer(raw json.RawMessage) {
	var message struct {
		SessionID string
		Update    struct {
			composerConfig
			SessionUpdate, CurrentModeID string
		}
	}
	if json.Unmarshal(raw, &message) != nil {
		return
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.id != "" && message.SessionID != s.id {
		return
	}
	switch message.Update.SessionUpdate {
	case "config_option_update":
		s.composer.ConfigOptions = message.Update.ConfigOptions
	case "current_mode_update":
		s.composer.Modes.CurrentModeID = message.Update.CurrentModeID
	}
}

func (s *session) PrepareComposer(ctx context.Context, requested agent.ComposerSelection) error {
	state := s.ComposerState()
	if err := state.Validate(agent.ComposerSelection{Model: requested.Model}); err != nil {
		return err
	}
	model := requested.Model
	if model == "" {
		model = state.Default.Model
	}
	if err := s.setComposerValue(ctx, "model", model, state.Current.Model); err != nil {
		return err
	}
	state = s.ComposerState()
	if err := state.Validate(requested); err != nil {
		return err
	}
	for _, change := range []struct{ category, selected, current, fallback string }{
		{"thought_level", requested.Effort, state.Current.Effort, state.Default.Effort},
		{"speed", requested.Speed, state.Current.Speed, state.Default.Speed},
		{"mode", requested.Permission, state.Current.Permission, state.Default.Permission},
	} {
		selected := change.selected
		if selected == "" {
			if model != state.Default.Model && change.category != "mode" {
				continue
			}
			selected = change.fallback
		}
		if err := s.setComposerValue(ctx, change.category, selected, change.current); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) setComposerValue(ctx context.Context, category, selected, current string) error {
	if selected == "" || selected == current {
		return nil
	}
	s.mutex.Lock()
	option := s.composer.option(category)
	s.mutex.Unlock()
	if option.ID != "" {
		if _, ok := agent.ComposerOptionByID(option.choices(), selected); !ok {
			return i18n.NewError("backend.acpValueUnavailable", "setting", fmt.Sprintf("%q", option.ID), "value", fmt.Sprintf("%q", selected))
		}
		params := map[string]any{"sessionId": s.id, "configId": option.ID, "value": selected}
		if option.Type == "boolean" {
			params["type"], params["value"] = "boolean", selected == "fast"
		}
		var updated composerConfig
		if err := s.call(ctx, "session/set_config_option", params, &updated); err != nil {
			return err
		}
		s.mutex.Lock()
		s.composer.ConfigOptions = updated.ConfigOptions
		s.mutex.Unlock()
		if updated.option(category).current() != selected {
			return i18n.NewError("backend.acpSettingUnconfirmed", "category", category)
		}
		return nil
	}
	if category == "mode" {
		if err := s.call(ctx, "session/set_mode", map[string]string{"sessionId": s.id, "modeId": selected}, nil); err != nil {
			return err
		}
		s.mutex.Lock()
		s.composer.Modes.CurrentModeID = selected
		s.mutex.Unlock()
	} else if category == "model" {
		if err := s.call(ctx, "session/set_model", map[string]string{"sessionId": s.id, "modelId": selected}, nil); err != nil {
			return err
		}
		s.mutex.Lock()
		s.composer.Models.CurrentModelID = selected
		s.mutex.Unlock()
	}
	return nil
}
