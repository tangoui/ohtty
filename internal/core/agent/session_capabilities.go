package agent

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type SessionSupport string

const (
	Supported   SessionSupport = "supported"
	Unsupported SessionSupport = "unsupported"
	Unverified  SessionSupport = "unverified"
)

type SessionCapabilities struct {
	Resume, Fork, Attention SessionSupport
	Chat                    bool
}

func SessionSupportFor(id ID) SessionCapabilities {
	switch id {
	case "claude", "claude-agent-teams", "codex", "qwen-code", "opencode":
		return SessionCapabilities{Resume: Supported, Fork: Supported, Attention: Supported, Chat: true}
	case "copilot", "kimi":
		return SessionCapabilities{Resume: Supported, Fork: Unverified, Attention: Supported, Chat: true}
	case "goose":
		return SessionCapabilities{Resume: Supported, Fork: Unverified, Attention: Unverified, Chat: true}
	case "aider":
		return SessionCapabilities{Resume: Unsupported, Fork: Unsupported, Attention: Unsupported}
	default:
		return SessionCapabilities{Resume: Unverified, Fork: Unverified, Attention: Unverified}
	}
}

// TerminalChatTakeover reports whether ohtty can recognize the idle prompt
// and request a graceful exit while the terminal CLI is still running.
func TerminalChatTakeover(id ID) bool {
	switch SessionProvider(id) {
	case "claude", "codex", "opencode", "qwen-code", "kimi", "copilot", "goose":
		return true
	default:
		return false
	}
}

func SessionProvider(id ID) ID {
	if id == "claude-agent-teams" {
		return "claude"
	}
	return id
}

var openCodeSession = regexp.MustCompile(`^ses_[0-9A-Za-z]{10,64}$`)
var gooseSession = regexp.MustCompile(`^[0-9]{8}_[0-9]{1,12}$`)

var uuidSession = regexp.MustCompile(`^[[:xdigit:]]{8}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{4}-[[:xdigit:]]{12}$`)

func ValidSessionID(provider ID, id string) bool {
	if provider == "opencode" {
		return openCodeSession.MatchString(id)
	}
	if provider == "goose" {
		return gooseSession.MatchString(id)
	}
	return SessionSupportFor(provider).Resume == Supported && uuidSession.MatchString(id)
}

func SessionResumeArgs(provider ID, id string) []string {
	if !ValidSessionID(provider, id) {
		return nil
	}
	switch SessionProvider(provider) {
	case "claude", "qwen-code":
		return []string{"--resume", id}
	case "codex":
		return []string{"resume", id}
	case "opencode":
		return []string{"--session", id}
	case "copilot":
		return []string{"--resume=" + id}
	case "kimi":
		return []string{"--session", id}
	case "goose":
		return []string{"--resume", "--session-id", id, "--history"}
	default:
		return nil
	}
}

func TerminalSessionID(provider ID, command string) string {
	fields := strings.Fields(command)
	for index, field := range fields {
		flag, value, inline := strings.Cut(field, "=")
		switch SessionProvider(provider) {
		case "codex":
			if flag != "resume" {
				continue
			}
		case "opencode":
			if flag != "--session" && flag != "-s" {
				continue
			}
		case "goose":
			if flag != "--session-id" {
				continue
			}
		case "claude", "qwen-code", "copilot", "kimi":
			if flag != "--resume" && flag != "-r" && flag != "--session-id" &&
				!(provider == "kimi" && (flag == "--session" || flag == "-S")) {
				continue
			}
		default:
			return ""
		}
		if !inline && index+1 < len(fields) {
			value = fields[index+1]
		}
		if id := strings.Trim(value, "\"'"); ValidSessionID(provider, id) {
			return id
		}
	}
	return ""
}

func SessionRoot(provider ID) (string, error) {
	var variable, fallback string
	switch SessionProvider(provider) {
	case "claude":
		variable, fallback = "CLAUDE_CONFIG_DIR", ".claude"
	case "codex":
		variable, fallback = "CODEX_HOME", ".codex"
	case "opencode", "goose":
		variable, fallback = "XDG_DATA_HOME", ".local/share"
	case "qwen-code":
		variable, fallback = "QWEN_HOME", ".qwen"
	case "kimi":
		variable, fallback = "KIMI_CODE_HOME", ".kimi-code"
		if os.Getenv(variable) == "" && os.Getenv("KIMI_SHARE_DIR") != "" {
			variable = "KIMI_SHARE_DIR"
		}
	case "copilot":
		variable, fallback = "COPILOT_HOME", ".copilot"
	default:
		return "", errors.New("unknown agent session storage")
	}
	root := os.Getenv(variable)
	if provider == "goose" && filepath.IsAbs(os.Getenv("GOOSE_PATH_ROOT")) {
		root = filepath.Join(os.Getenv("GOOSE_PATH_ROOT"), "data")
	}
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(home, fallback)
	}
	if provider == "opencode" {
		root = filepath.Join(root, "opencode")
	} else if provider == "goose" && !filepath.IsAbs(os.Getenv("GOOSE_PATH_ROOT")) {
		root = filepath.Join(root, "goose")
	}
	path, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	// Resolve existing ancestors even before the CLI creates a session store.
	for head := path; ; head = filepath.Dir(head) {
		if resolved, err := filepath.EvalSymlinks(head); err == nil {
			suffix, err := filepath.Rel(head, path)
			if err != nil {
				return "", err
			}
			return filepath.Join(resolved, suffix), nil
		}
		if filepath.Dir(head) == head {
			return path, nil
		}
	}
}

func ChatNeedsTrust(provider ID) bool {
	return SessionSupportFor(provider).Chat && provider != "codex"
}

func SessionForkArgs(provider ID, parent string) []string {
	if SessionSupportFor(provider).Fork != Supported || !ValidSessionID(provider, parent) {
		return nil
	}
	switch SessionProvider(provider) {
	case "claude", "qwen-code":
		return []string{"--resume", parent, "--fork-session"}
	case "codex":
		return []string{"fork", parent}
	default:
		return nil
	}
}
