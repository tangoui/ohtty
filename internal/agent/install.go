package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

type ToolRequest struct {
	AgentID ID
	Action  string
	Path    string
}
type ToolPlan struct {
	HostID                                 string         `json:",omitempty"`
	Data                                   []ToolDataPath `json:",omitempty"`
	ID                                     string
	Request                                ToolRequest
	Title, Source, Executable, Fingerprint string
	Args                                   []string
	SearchPath                             string `json:"-"`
}

var npmPackages = map[ID]string{
	"codex": "@openai/codex", "codebuddy": "@tencent-ai/codebuddy-code", "openclaude": "@twigpine/openclaude",
	"opencode": "opencode-ai", "opencode2": "@opencode/cli", "pi": "@earendil-works/pi-coding-agent",
	"omp": "@oh-my-pi/pi-coding-agent", "mimo-code": "@mimo-ai/cli", "autohand": "autohand-cli",
	"amp": "@sourcegraph/amp", "aug": "@augmentcode/auggie", "cline": "cline", "freebuff": "freebuff",
	"codebuff": "codebuff", "command-code": "command-code", "continue": "@continuedev/cli", "droid": "droid",
	"kimi": "@moonshot-ai/kimi-code", "qwen-code": "@qwen-code/qwen-code", "copilot": "@github/copilot",
	"grok": "@xai-official/grok", "kilo": "@kilocode/cli", "crush": "@charmland/crush", "gemini": "@google/gemini-cli",
	"openclaw": "openclaw",
}
var brewFormula = map[ID]string{"claude": "claude-code", "codex": "codex", "goose": "block-goose-cli", "opencode": "opencode", "opencode2": "anomalyco/tap/opencode-v2", "qwen-code": "qwen-code", "gemini": "gemini-cli", "droid": "droid", "crush": "charmbracelet/tap/crush"}
var scripts = map[ID]string{
	"claude": "https://claude.ai/install.sh", "ante": "https://ante.run/install.sh",
	"cursor": "https://cursor.com/install", "devin": "https://cli.devin.ai/install.sh",
	"kiro": "https://cli.kiro.dev/install", "hermes": "https://hermes-agent.nousresearch.com/install.sh",
	"jcode": "https://jcode.sh/install", "muse": "https://dev.meta.ai/install.sh",
}

func PlanToolOperation(request ToolRequest, current Instance, resolve func(string) string) (ToolPlan, error) {
	item, known := Lookup(request.AgentID)
	if !known || request.AgentID == "claude-agent-teams" {
		return ToolPlan{}, errors.New("请选择可独立管理的 AI CLI")
	}
	labels := map[string]string{"install": "安装", "update": "更新", "uninstall": "卸载"}
	label, valid := labels[request.Action]
	if !valid {
		return ToolPlan{}, errors.New("未知工具操作")
	}
	if request.Action == "install" && current.Path != "" {
		return ToolPlan{}, errors.New("已检测到此工具，请选择更新或卸载")
	}
	if request.Action != "install" && current.Path == "" {
		return ToolPlan{}, errors.New("未找到此工具")
	}
	result := ToolPlan{Request: request, Title: label + " " + item.Name, Fingerprint: current.Fingerprint}
	pkg, formula := npmPackages[request.AgentID], brewFormula[request.AgentID]
	source := current.Source
	if request.Action == "install" {
		switch {
		case pkg != "":
			source = "npm"
		case formula != "" && resolve != nil && resolve("brew") != "":
			source = "brew"
			if request.AgentID == "claude" || request.AgentID == "droid" {
				source = "brew-cask"
			}
		case scripts[request.AgentID] != "":
			source = "official-script"
		}
	}
	var program string
	switch source {
	case "npm":
		if pkg == "" || (current.Path != "" && !belongsTo(current.RealPath, "node_modules", pkg)) {
			break
		}
		program = "npm"
		action := request.Action
		if action == "update" {
			action = "install"
			pkg += "@latest"
		}
		result.Args = []string{action, "--global", pkg}
	case "brew", "brew-cask":
		if formula == "" {
			break
		}
		root := "Cellar"
		if source == "brew-cask" {
			root = "Caskroom"
		}
		_, short := filepath.Split(formula)
		if current.Path != "" && !belongsTo(current.RealPath, root, short) {
			break
		}
		program = "brew"
		action := request.Action
		if action == "update" {
			action = "upgrade"
		}
		result.Args = []string{action}
		if source == "brew-cask" {
			result.Args = append(result.Args, "--cask")
		}
		result.Args = append(result.Args, formula)
	case "official-script":
		download := scripts[request.AgentID]
		if download == "" || request.Action != "install" || resolve == nil || resolve("curl") == "" {
			break
		}
		program = "bash"
		curl := resolve("curl")
		// Download completes before execution. Both executable paths and the URL are controlled by the planner.
		result.Args = []string{"-c", "set -e\ninstaller=$(mktemp)\ntrap 'rm -f \"$installer\"' EXIT\n\"$1\" -fsSL \"$2\" -o \"$installer\"\nbash \"$installer\"", "ohtty-install", curl, download}
		result.Source = download
	}
	if program == "" {
		return ToolPlan{}, errors.New("安装渠道无法确认，请查看官方文档")
	}
	if resolve == nil {
		return ToolPlan{}, errors.New("找不到对应的包管理器")
	}
	result.Executable = resolve(program)
	if !filepath.IsAbs(result.Executable) && !path.IsAbs(result.Executable) {
		return ToolPlan{}, errors.New("找不到对应的包管理器")
	}
	if result.Source == "" {
		result.Source = source
	}
	return result, nil
}

func belongsTo(path, container, pkg string) bool {
	normalized := "/" + strings.Trim(filepath.ToSlash(path), "/") + "/"
	return strings.Contains(normalized, "/"+container+"/"+pkg+"/")
}

func (p ToolPlan) Preview() string {
	parts := append([]string{p.Executable}, p.Args...)
	for index, arg := range parts {
		parts[index] = strconv.Quote(arg)
	}
	return strings.Join(parts, " ")
}

// CommandLabel is a short preview for the UI. Execution uses Executable and Args.
func (p ToolPlan) CommandLabel() string {
	if strings.HasPrefix(p.Source, "https://") {
		return "官方安装脚本 · " + p.Source
	}
	name := path.Base(strings.ReplaceAll(p.Executable, "\\", "/"))
	if p.Source == "npm" {
		name = "npm"
	}
	parts := []string{name}
	for _, arg := range p.Args {
		if arg == "--global" && p.Source == "npm" {
			arg = "-g"
		}
		if strings.ContainsAny(arg, " \t\r\n\"") {
			arg = strconv.Quote(arg)
		}
		parts = append(parts, arg)
	}
	return strings.Join(parts, " ")
}

// InstallerGroup serializes operations that may share an installation root.
func (p ToolPlan) InstallerGroup() string {
	switch p.Source {
	case "npm":
		return "npm"
	case "brew", "brew-cask":
		return "brew"
	default:
		return "script"
	}
}

func InstallHint(id ID) string {
	if pkg := npmPackages[id]; pkg != "" {
		return "npm install -g " + pkg
	}
	if formula := brewFormula[id]; formula != "" {
		if id == "claude" || id == "droid" {
			return "Homebrew cask 或官方安装渠道"
		}
		return "Homebrew · " + formula
	}
	if scripts[id] != "" {
		return "官方安装脚本"
	}
	return "参阅官方文档"
}

func LatestVersion(ctx context.Context, client *http.Client, instance Instance) string {
	var endpoint string
	switch instance.Source {
	case "npm":
		pkg := npmPackages[instance.AgentID]
		if pkg != "" && belongsTo(instance.RealPath, "node_modules", pkg) {
			endpoint = "https://registry.npmjs.org/" + url.PathEscape(pkg) + "/latest"
		}
	case "brew", "brew-cask":
		pkg := brewFormula[instance.AgentID]
		kind, directory := "formula", "Cellar"
		if instance.Source == "brew-cask" {
			kind, directory = "cask", "Caskroom"
		}
		if pkg != "" && !strings.Contains(pkg, "/") && belongsTo(instance.RealPath, directory, pkg) {
			endpoint = "https://formulae.brew.sh/api/" + kind + "/" + url.PathEscape(pkg) + ".json"
		}
	}
	if endpoint == "" {
		return ""
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	response, err := client.Do(request)
	if err != nil {
		return ""
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ""
	}
	var metadata struct {
		Version  string
		Versions struct{ Stable string }
	}
	if json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&metadata) != nil {
		return ""
	}
	release := metadata.Version
	if instance.Source == "brew" {
		release = metadata.Versions.Stable
	}
	if semanticVersion.FindString(release) == release && versionLess(instance.Version, release) {
		return release
	}
	return ""
}

func versionLess(current, latest string) bool {
	if current == "" || latest == "" {
		return false
	}
	old, next := strings.Split(current, "."), strings.Split(latest, ".")
	if len(old) != 3 || len(next) != 3 || strings.Contains(current+latest, "-") {
		return false
	}
	for i := range old {
		a, e1 := strconv.Atoi(old[i])
		b, e2 := strconv.Atoi(next[i])
		if e1 != nil || e2 != nil {
			return false
		}
		if a != b {
			return a < b
		}
	}
	return false
}
