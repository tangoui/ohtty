package agent

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/core/i18n"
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
	labelKey          string
}

func LocalizedComposerOption(id, key string, dangerous bool) ComposerOption {
	return ComposerOption{ID: id, Label: i18n.T(i18n.Chinese, key), Dangerous: dangerous, labelKey: key}
}

type ComposerModel struct {
	ID, Label, Provider, ModelID string
	DefaultEffort                string `json:",omitempty"`
	Efforts, Speeds              []ComposerOption
	Images                       bool
}

type ComposerState struct {
	Models                []ComposerModel
	Permissions           []ComposerOption
	Current               ComposerSelection
	Default               ComposerSelection
	Problem               string `json:",omitempty"`
	SpeedProblem          string `json:",omitempty"`
	problem, speedProblem error
}

func (s *ComposerState) SetProblem(problem error) {
	s.problem, s.Problem = problem, i18n.ErrorText(i18n.Chinese, problem)
}

func (s *ComposerState) SetSpeedProblem(problem error) {
	s.speedProblem, s.SpeedProblem = problem, i18n.ErrorText(i18n.Chinese, problem)
}

func (s ComposerState) ForLanguage(language i18n.Language) ComposerState {
	localizeOptions := func(source []ComposerOption) []ComposerOption {
		options := slices.Clone(source)
		for i := range options {
			if key := options[i].labelKey; key != "" {
				options[i].Label = i18n.T(language, key)
			}
		}
		return options
	}
	s.Permissions = localizeOptions(s.Permissions)
	s.Models = slices.Clone(s.Models)
	for i := range s.Models {
		s.Models[i].Speeds = localizeOptions(s.Models[i].Speeds)
	}
	if s.problem != nil {
		s.Problem = i18n.ErrorText(language, s.problem)
	}
	if s.speedProblem != nil {
		s.SpeedProblem = i18n.ErrorText(language, s.speedProblem)
	}
	return s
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
		return i18n.NewError("backend.agentModelUnavailable", "model", fmt.Sprintf("%q", selection.Model))
	}
	if _, exists := ComposerOptionByID(model.Efforts, selection.Effort); selection.Effort != "" && !exists {
		return i18n.NewError("backend.agentEffortUnavailable", "effort", fmt.Sprintf("%q", selection.Effort))
	}
	if _, exists := ComposerOptionByID(model.Speeds, selection.Speed); selection.Speed != "" && !exists {
		return i18n.NewError("backend.agentSpeedUnavailable", "speed", fmt.Sprintf("%q", selection.Speed))
	}
	if _, exists := ComposerOptionByID(s.Permissions, selection.Permission); selection.Permission != "" && !exists {
		return i18n.NewError("backend.agentPermissionUnavailable", "mode", fmt.Sprintf("%q", selection.Permission))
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
