package agent

import "slices"

type ID string
type Descriptor struct {
	ID                  ID
	Name, Program, Docs string
	Alias               string
	HasHooks            bool
}

var catalog = []Descriptor{
	{ID: "claude", Name: "Claude Code", Program: "claude", Docs: "https://code.claude.com/docs", HasHooks: true},
	{ID: "claude-agent-teams", Name: "Claude Agent Teams", Program: "claude", Docs: "https://code.claude.com/docs/en/agent-teams", HasHooks: true},
	{ID: "codex", Name: "Codex", Program: "codex", Docs: "https://github.com/openai/codex", HasHooks: true},
	{ID: "opencode", Name: "OpenCode", Program: "opencode", Docs: "https://opencode.ai/docs/cli/", HasHooks: true},
	{ID: "opencode2", Name: "OpenCode 2", Program: "opencode2", Docs: "https://opencode.ai/v2/docs/", HasHooks: true},
	{ID: "pi", Name: "Pi", Program: "pi", Docs: "https://pi.dev", HasHooks: true},
	{ID: "omp", Name: "OMP", Program: "omp", Docs: "https://omp.sh", HasHooks: true},
	{ID: "grok", Name: "Grok", Program: "grok", Docs: "https://x.ai/cli", HasHooks: true},
	{ID: "copilot", Name: "GitHub Copilot CLI", Program: "copilot", Docs: "https://docs.github.com/en/copilot/how-tos/set-up/install-copilot-cli", HasHooks: true},
	{ID: "kimi", Name: "Kimi", Program: "kimi", Docs: "https://www.kimi.com/code/docs/en/kimi-code-cli/getting-started.html", Alias: "kimi-code", HasHooks: true},
	{ID: "cursor", Name: "Cursor Agent", Program: "cursor-agent", Docs: "https://cursor.com/cli", HasHooks: true},
	{ID: "hermes", Name: "Hermes Agent", Program: "hermes", Docs: "https://hermes-agent.nousresearch.com/docs/", HasHooks: true},
	{ID: "kiro", Name: "Kiro", Program: "kiro-cli", Docs: "https://kiro.dev/docs/cli/", HasHooks: true},
	{ID: "goose", Name: "Goose", Program: "goose", Docs: "https://goose-docs.ai/docs/quickstart/", HasHooks: true},
	{ID: "aug", Name: "Auggie", Program: "auggie", Docs: "https://docs.augmentcode.com/cli/overview", HasHooks: true},
	{ID: "kilo", Name: "Kilo CLI", Program: "kilo", Docs: "https://kilo.ai/docs/cli", HasHooks: true},
	{ID: "mimo-code", Name: "MiMo Code", Program: "mimo", Docs: "https://mimo.xiaomi.com/coder", HasHooks: true},
	{ID: "droid", Name: "Factory Droid", Program: "droid", Docs: "https://docs.factory.ai/cli/getting-started/quickstart", HasHooks: true},
	{ID: "qwen-code", Name: "Qwen Code", Program: "qwen", Docs: "https://github.com/QwenLM/qwen-code", HasHooks: true},
	{ID: "cline", Name: "Cline", Program: "cline", Docs: "https://docs.cline.bot/cline-cli/overview", HasHooks: true},
	{ID: "devin", Name: "Devin", Program: "devin", Docs: "https://devin.ai/cli", HasHooks: true},
	{ID: "codebuddy", Name: "CodeBuddy", Program: "codebuddy", Docs: "https://www.codebuddy.ai/cli", Alias: "cbc", HasHooks: true},
	{ID: "antigravity", Name: "Antigravity", Program: "agy", Docs: "https://antigravity.google/docs/getting-started?tab=cli", HasHooks: true},
	{ID: "qoder", Name: "Qoder CLI", Program: "qodercli", Docs: "https://docs.qoder.com/cli/overview", Alias: "qoder", HasHooks: true},
	{ID: "qoder-cn", Name: "Qoder CLI China", Program: "qoderclicn", Docs: "https://docs.qoder.cn/cli/overview", Alias: "qodercn", HasHooks: true},
	{ID: "openclaude", Name: "OpenClaude", Program: "openclaude", Docs: "https://openclaude.gitlawb.com/", HasHooks: true},
	{ID: "ante", Name: "Ante", Program: "ante", Docs: "https://github.com/AntigmaLabs/ante-preview", HasHooks: true},
	{ID: "trae", Name: "TRAE CLI", Program: "traecli", Docs: "https://docs.trae.cn/cli_get-started-with-trae-cli"},
	{ID: "muse", Name: "Muse", Program: "muse", Docs: "https://dev.meta.ai/docs/muse-code", HasHooks: true},
	{ID: "dsh", Name: "DeepSeek Harness", Program: "dsh-tui", Docs: "https://github.com/ccch1mneyyy/dsh-TUI#quick-start", Alias: "dst", HasHooks: true},
	{ID: "zcode", Name: "ZCode", Program: "zcode", Docs: "https://zcode.z.ai/en/docs", HasHooks: true},
	{ID: "autohand", Name: "Autohand Code", Program: "autohand", Docs: "https://github.com/autohandai/code-cli", HasHooks: true},
	{ID: "prime-agent", Name: "Prime Agent", Program: "prime-agent", Docs: "https://github.com/PrimeIntellect-ai/prime-agent", HasHooks: true},
	{ID: "aider", Name: "Aider", Program: "aider", Docs: "https://aider.chat/docs/", HasHooks: true},
	{ID: "amp", Name: "Amp", Program: "amp", Docs: "https://ampcode.com/manual#install", HasHooks: true},
	{ID: "crush", Name: "Crush", Program: "crush", Docs: "https://github.com/charmbracelet/crush", HasHooks: true},
	{ID: "freebuff", Name: "Freebuff", Program: "freebuff", Docs: "https://freebuff.com/cli"},
	{ID: "codebuff", Name: "Codebuff", Program: "codebuff", Docs: "https://www.codebuff.com/docs/help/quick-start"},
	{ID: "command-code", Name: "Command Code", Program: "command-code", Docs: "https://commandcode.ai/docs/quickstart", HasHooks: true},
	{ID: "continue", Name: "Continue", Program: "cn", Docs: "https://docs.continue.dev/cli/quickstart", HasHooks: true},
	{ID: "mistral-vibe", Name: "Mistral Vibe", Program: "vibe", Docs: "https://github.com/mistralai/mistral-vibe", Alias: "mistral-vibe", HasHooks: true},
	{ID: "rovo", Name: "Rovo Dev", Program: "acli", Docs: "https://support.atlassian.com/rovo/docs/install-and-run-rovo-dev-cli-on-your-device/"},
	{ID: "openclaw", Name: "OpenClaw", Program: "openclaw", Docs: "https://github.com/openclaw/openclaw"},
	{ID: "jcode", Name: "Jcode", Program: "jcode", Docs: "https://github.com/1jehuang/jcode", HasHooks: true},
	{ID: "gemini", Name: "Gemini CLI", Program: "gemini", Docs: "https://geminicli.com/docs/get-started/installation/", HasHooks: true},
}

func Catalog() []Descriptor { return slices.Clone(catalog) }
func Lookup(id ID) (Descriptor, bool) {
	for _, d := range catalog {
		if d.ID == id {
			return d, true
		}
	}
	return Descriptor{}, false
}
func DetectProgram(program string) ID {
	for _, d := range catalog {
		if program != "" && (d.Program == program || d.Alias == program) {
			return d.ID
		}
	}
	return ""
}
