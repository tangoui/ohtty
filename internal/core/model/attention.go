package model

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
)

// CodexCompletionSummary turns a structured reply, such as a generated
// title, into text suitable for a notification or sidebar subtitle.
func CodexCompletionSummary(message string) string {
	message = strings.TrimSpace(message)
	if strings.HasPrefix(message, "{") || strings.HasPrefix(message, "[") {
		var value struct{ Title string }
		if json.Unmarshal([]byte(message), &value) == nil {
			return SafeSummary(value.Title)
		}
		return ""
	}
	return SafeSummary(message)
}

type Reason string

const (
	Approval       Reason = "approval"
	Answer         Reason = "answer"
	Inferred       Reason = "inferred"
	Failure        Reason = "failure"
	Done           Reason = "done"
	TerminalNotice Reason = "terminal-notice"
)

func (r Reason) Label() string {
	return r.LabelFor(i18n.Current())
}

func (r Reason) LabelFor(language i18n.Language) string {
	switch r {
	case Approval, Answer, Inferred, Failure, Done, TerminalNotice:
		return i18n.T(language, "attention.reason."+string(r))
	}
	return ""
}

func (e AttentionEvent) SummaryFor(language i18n.Language) string {
	if e.Test {
		item, _ := agent.Lookup(agent.ID(e.Source))
		return i18n.T(language, "hooks.testSummary", "agent", item.Name)
	}
	if e.Guessed {
		return e.Reason.LabelFor(language)
	}
	if e.Source == "shell" && e.Reason == Failure && e.ExitCode != 0 {
		suffix := i18n.T(i18n.Chinese, "backend.commandExitSuffix", "code", e.ExitCode)
		if command, ok := strings.CutSuffix(e.Summary, suffix); ok {
			return command + i18n.T(language, "backend.commandExitSuffix", "code", e.ExitCode)
		}
	}
	return e.Summary
}

func (r Reason) Priority() int {
	switch r {
	case Approval:
		return 100
	case Answer:
		return 90
	case Inferred:
		return 80
	case Failure:
		return 70
	case Done:
		return 60
	case TerminalNotice:
		return 55
	}
	return 0
}

type NotificationSettings struct {
	Disabled          bool            `json:",omitempty"`
	ExternalDisabled  bool            `json:",omitempty"`
	RepeatHostAlerts  bool            `json:",omitempty"`
	Silent            bool            `json:",omitempty"`
	DisabledReasons   map[Reason]bool `json:",omitempty"`
	MutedSessions     map[string]bool `json:",omitempty"`
	MutedUntil        time.Time       `json:",omitzero"`
	CompletionSeconds int             `json:",omitempty"`
	FailureSeconds    int             `json:",omitempty"`
	IdleSeconds       int             `json:",omitempty"`
	ApprovalPatterns  []string        `json:",omitempty"`
}

func (s NotificationSettings) Allows(reason Reason, session string, now time.Time) bool {
	return !s.Disabled && !s.DisabledReasons[reason] && !s.MutedSessions[session] && !now.Before(s.MutedUntil)
}
func (s NotificationSettings) PlaySound() bool { return !s.Silent }
func (s NotificationSettings) Threshold(code int) time.Duration {
	seconds := s.CompletionSeconds
	fallback := 10
	if code != 0 {
		seconds = s.FailureSeconds
		fallback = 3
	}
	if seconds <= 0 {
		seconds = fallback
	}
	return time.Duration(seconds) * time.Second
}
func (s NotificationSettings) Idle() time.Duration {
	seconds := s.IdleSeconds
	if seconds <= 0 {
		seconds = 3
	}
	return time.Duration(seconds) * time.Second
}
func (s NotificationSettings) clone() NotificationSettings {
	s.DisabledReasons = maps.Clone(s.DisabledReasons)
	s.MutedSessions = maps.Clone(s.MutedSessions)
	s.ApprovalPatterns = slices.Clone(s.ApprovalPatterns)
	return s
}

type AttentionEvent struct {
	Key                       string       `json:",omitempty"`
	TerminalHost              TerminalHost `json:",omitzero"`
	Sequence                  uint64
	HostID, SessionID, PaneID string
	TabID                     string `json:",omitempty"`
	Reason                    Reason
	Source, Summary           string
	ToolUseID                 string `json:",omitempty"`
	Test                      bool   `json:",omitempty"`
	Guessed                   bool   `json:",omitempty"`
	At                        time.Time
	Duration                  time.Duration `json:",omitempty"`
	ExitCode                  int
	Unread                    bool
	Attempted                 bool   `json:",omitempty"`
	DeliveredID               string `json:",omitempty"`
	NotificationFallback      bool   `json:",omitempty"`
}

func HookTestKey(session string) string { return "hook-test:" + session }

func (e AttentionEvent) AttentionKey() string {
	if e.Key != "" {
		return e.Key
	}
	return e.PaneID
}

type Attention struct {
	Sequence       uint64                    `json:",omitempty"`
	Revision       uint64                    `json:",omitempty"`
	ClearedThrough uint64                    `json:",omitempty"`
	Latest         map[string]AttentionEvent `json:",omitempty"`
	Withdraw       []string                  `json:",omitempty"`
}

func (a Attention) Clone() Attention {
	a.Latest = maps.Clone(a.Latest)
	a.Withdraw = slices.Clone(a.Withdraw)
	return a
}

func (a *Attention) Publish(event AttentionEvent, read bool) AttentionEvent {
	if a.Latest == nil {
		a.Latest = make(map[string]AttentionEvent)
	}
	key := event.AttentionKey()
	a.QueueWithdrawal(a.Latest[key].DeliveredID)
	a.Sequence++
	event.Sequence = a.Sequence
	event.Unread = !read
	a.Latest[key] = event
	return event
}

func (a *Attention) QueueWithdrawal(id string) {
	if id != "" && !slices.Contains(a.Withdraw, id) {
		a.Withdraw = append(a.Withdraw, id)
	}
}

func (a *Attention) Read(pane string, seq uint64) bool {
	event, ok := a.Latest[pane]
	if !ok || !event.Unread || (seq != 0 && event.Sequence != seq) {
		return false
	}
	a.QueueWithdrawal(event.DeliveredID)
	event.Unread, event.DeliveredID = false, ""
	a.Latest[pane] = event
	return true
}

func (a *Attention) Forget(pane string) bool {
	event, ok := a.Latest[pane]
	if !ok {
		return false
	}
	a.QueueWithdrawal(event.DeliveredID)
	delete(a.Latest, pane)
	return true
}

func (a Attention) Unread() []AttentionEvent {
	events := make([]AttentionEvent, 0, len(a.Latest))
	for _, event := range a.Latest {
		if event.Unread {
			events = append(events, event)
		}
	}
	SortAttention(events)
	return events
}

// Notifications returns the latest alert for each target, including read alerts.
func (a Attention) Notifications() []AttentionEvent {
	events := make([]AttentionEvent, 0, len(a.Latest))
	for _, event := range a.Latest {
		if event.Sequence > a.ClearedThrough {
			events = append(events, event)
		}
	}
	SortAttention(events)
	return events
}

// SortAttention orders alerts newest first.
func SortAttention(events []AttentionEvent) {
	slices.SortFunc(events, func(a, b AttentionEvent) int {
		if a.At.Equal(b.At) {
			if a.Sequence > b.Sequence {
				return -1
			}
			if a.Sequence < b.Sequence {
				return 1
			}
			return 0
		}
		return b.At.Compare(a.At)
	})
}

// SafeSummary limits notifications to one line of terminal-safe text.
func SafeSummary(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if b.Len() >= 384 {
			break
		}
		if !unicode.IsControl(r) && !unicode.Is(unicode.Cf, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
