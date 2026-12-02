package agent

import "context"

type Capabilities struct {
	Attachments, Models, Effort, Questions, Approval, Fork bool
}

type StartRequest struct {
	Instance          Instance
	Directory         string
	ResumeExact       string
	ForkExact         string
	Env               []string
	Trusted           bool
	ClaudeAllowBypass bool
}

type Prompt struct {
	ClientID string
	Text     string
	Model    string
	Effort   string
	Images   []string
	Composer *ComposerSelection
}

type Decision struct {
	Request string
	Choice  string
	Answers map[string][]string
}

type Adapter interface {
	Capabilities() Capabilities
	Open(context.Context, StartRequest) (Run, error)
}

type Run interface {
	Events() <-chan ChatEvent
	Send(context.Context, Prompt) error
	Interrupt(context.Context) error
	Resolve(context.Context, Decision) error
	Release(context.Context) error
	Fork(context.Context) (string, error)
	PID() int
}
