package agent

import (
	"context"
	"fmt"
	"strings"
	"unicode"
)

type ComposerSelection struct {
	Model      string `json:",omitempty"`
	Effort     string `json:",omitempty"`
	Speed      string `json:",omitempty"`
	Permission string `json:",omitempty"`
}

const StandardSpeed = "standard"

type ComposerOption struct {
	ID, Label, Detail string
	Dangerous         bool `json:",omitempty"`
}

type ComposerModel struct {
	ID, Label, Provider, ModelID string
	Efforts, Speeds              []ComposerOption
	Images                       bool
}

type ComposerState struct {
	Models       []ComposerModel
	Permissions  []ComposerOption
	Current      ComposerSelection
	Default      ComposerSelection
	Problem      string `json:",omitempty"`
	SpeedProblem string `json:",omitempty"`
}

type ComposerRun interface {
	ComposerState() ComposerState
	PrepareComposer(context.Context, ComposerSelection) error
}

func (s ComposerState) Model(id string) (ComposerModel, bool) {
	if id == "" {
		id = s.Default.Model
	}
	for _, model := range s.Models {
		if model.ID == id {
			return model, true
		}
	}
	return ComposerModel{}, false
}

func ComposerOptionByID(options []ComposerOption, id string) (ComposerOption, bool) {
	for _, option := range options {
		if option.ID == id {
			return option, true
		}
	}
	return ComposerOption{}, false
}

func (s ComposerSelection) Valid() bool {
	for _, value := range []string{s.Model, s.Effort, s.Speed, s.Permission} {
		if len(value) > 512 || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return false
		}
	}
	return true
}

func (s ComposerState) Validate(selection ComposerSelection) error {
	model, exists := s.Model(selection.Model)
	if selection.Model != "" && !exists {
		return fmt.Errorf("模型 %q 已不可用，请选择可用模型", selection.Model)
	}
	if _, exists := ComposerOptionByID(model.Efforts, selection.Effort); selection.Effort != "" && !exists {
		return fmt.Errorf("推理强度 %q 对当前模型不可用", selection.Effort)
	}
	if _, exists := ComposerOptionByID(model.Speeds, selection.Speed); selection.Speed != "" && !exists {
		return fmt.Errorf("速度 %q 对当前模型不可用", selection.Speed)
	}
	if _, exists := ComposerOptionByID(s.Permissions, selection.Permission); selection.Permission != "" && !exists {
		return fmt.Errorf("权限模式 %q 已不可用", selection.Permission)
	}
	return nil
}

func EffortLabel(id string) string {
	switch id {
	case "low":
		return "Low"
	case "medium":
		return "Med"
	case "high":
		return "High"
	case "xhigh":
		return "XHigh"
	case "max":
		return "Max"
	default:
		return id
	}
}
