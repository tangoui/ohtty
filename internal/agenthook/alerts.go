package agenthook

// Alerts lists which moments an agent's installed hooks report. Moments an
// agent cannot report fall back to screen detection and terminal bells.
type Alerts struct {
	Done, Approval, Answer, Failure bool
}

// hookAlerts covers every agent whose hooks ohtty installs, per the agent's
// current release. Keep it in step with hookconfig.
var hookAlerts = map[string]Alerts{
	"claude":       {Done: true, Approval: true, Answer: true},
	"codex":        {Done: true, Approval: true},
	"copilot":      {Done: true, Approval: true, Answer: true, Failure: true},
	"gemini":       {Done: true, Approval: true, Answer: true},
	"cursor":       {Done: true, Failure: true},
	"qwen-code":    {Done: true, Approval: true, Failure: true},
	"kimi":         {Done: true, Answer: true, Failure: true},
	"goose":        {Done: true},
	"opencode":     {Done: true, Approval: true, Failure: true},
	"opencode2":    {Done: true, Approval: true, Failure: true},
	"openclaude":   {Done: true, Approval: true, Answer: true, Failure: true},
	"codebuddy":    {Done: true, Approval: true, Answer: true, Failure: true},
	"qoder":        {Done: true, Approval: true, Answer: true, Failure: true},
	"qoder-cn":     {Done: true, Approval: true, Answer: true, Failure: true},
	"command-code": {Done: true},
	"aug":          {Done: true, Failure: true},
	"devin":        {Done: true, Approval: true},
	"droid":        {Done: true, Approval: true, Answer: true},
	"grok":         {Done: true, Approval: true, Answer: true, Failure: true},
	"kiro":         {Done: true, Approval: true},
	"antigravity":  {Done: true},
	"autohand":     {Done: true, Approval: true, Failure: true},
	"hermes":       {Done: true, Approval: true, Answer: true, Failure: true},
	"aider":        {Done: true},
	"mistral-vibe": {Done: true, Approval: true, Answer: true, Failure: true},
	"jcode":        {Done: true, Failure: true},
	"cline":        {Done: true, Failure: true},
	"pi":           {Done: true, Answer: true, Failure: true},
	"omp":          {Done: true, Approval: true, Answer: true, Failure: true},
	"mimo-code":    {Done: true, Approval: true, Answer: true, Failure: true},
	"kilo":         {Done: true, Approval: true, Answer: true, Failure: true},
	"zcode":        {Done: true, Approval: true},
	"crush":        {Done: true, Approval: true, Failure: true},
	"amp":          {Done: true, Failure: true},
}

// HookAlerts reports what an agent's ohtty hooks cover, and whether ohtty
// installs hooks for it at all.
func HookAlerts(agent string) (Alerts, bool) {
	alerts, ok := hookAlerts[agent]
	return alerts, ok
}

// statusReporters send OSC 7501 status sequences: turn ends, failures,
// approvals and questions reach ohtty with no configuration.
var statusReporters = map[string]bool{"muse": true, "ante": true, "dsh": true}

// ReportsStatus reports whether an agent tells the terminal its status.
func ReportsStatus(agent string) bool { return statusReporters[agent] }
