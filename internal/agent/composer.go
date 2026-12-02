package agent

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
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
	DefaultEffort                string `json:",omitempty"`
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

var composerVersion = regexp.MustCompile(`[0-9]+(?:-[0-9]+)+`)

func ComposerModelName(id string) string {
	id = strings.TrimPrefix(strings.TrimSpace(id), "claude-")
	id = composerVersion.ReplaceAllStringFunc(id, func(version string) string {
		return strings.ReplaceAll(version, "-", ".")
	})
	words := strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' || unicode.IsSpace(r) })
	for i, word := range words {
		switch strings.ToLower(word) {
		case "gpt":
			words[i] = "GPT"
		default:
			first, size := utf8.DecodeRuneInString(word)
			words[i] = string(unicode.ToUpper(first)) + word[size:]
		}
	}
	name := strings.Join(words, " ")
	if name == "" {
		return id
	}
	return name
}

// NameComposerModels keeps per-model names and uses the model ID when an
// adapter omits or repeats the display name.
func NameComposerModels(models []ComposerModel) {
	counts := make(map[string]int, len(models))
	for i := range models {
		models[i].Label = strings.TrimSpace(models[i].Label)
		counts[strings.ToLower(models[i].Label)]++
	}
	names := make(map[string]int, len(models))
	for i := range models {
		model := &models[i]
		if model.Label == "" || counts[strings.ToLower(model.Label)] > 1 {
			model.Label = ComposerModelName(model.ModelID)
		}
		names[strings.ToLower(model.Label)]++
	}
	for i := range models {
		model := &models[i]
		if names[strings.ToLower(model.Label)] > 1 {
			model.Label += " (" + model.ID + ")"
		}
	}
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
	case "ultracode":
		return "Ultracode"
	default:
		return id
	}
}
