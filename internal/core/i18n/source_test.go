package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

type sourceException struct {
	path, literal string
}

var chineseSourceExceptions = map[sourceException]string{
	{"core/agent/tool_data.go", "已清理"}:                        "Tool command stdout.",
	{"ui/daemon/chat_takeover.go", "连接服务商"}:                   "Matches localized Qwen terminal output.",
	{"ui/daemon/chat_takeover.go", "Qwen 会员账号"}:               "Matches localized Qwen terminal output.",
	{"ui/daemon/chat_takeover.go", "服务条款和隐私声明"}:               "Matches localized Qwen terminal output.",
	{"ui/daemon/chat_takeover.go", "連接服務商"}:                   "Matches localized Qwen terminal output.",
	{"ui/daemon/chat_takeover.go", "使用 Qwen 訂閱帳號"}:            "Matches localized Qwen terminal output.",
	{"ui/daemon/chat_takeover.go", "服務條款和隱私聲明"}:               "Matches localized Qwen terminal output.",
	{"ui/daemon/chat_takeover.go", "正在等待登录…"}:                 "Matches localized Qwen terminal output.",
	{"ui/daemon/chat_takeover.go", "正在等待登入…"}:                 "Matches localized Qwen terminal output.",
	{"ui/daemon/chat_takeover.go", "按 Esc 取消"}:                "Matches localized Qwen terminal output.",
	{"ui/daemon/chat_takeover.go", "Qwen OAuth 认证"}:           "Matches localized Qwen terminal output.",
	{"ui/daemon/chat_takeover.go", "Qwen OAuth 認證"}:           "Matches localized Qwen terminal output.",
	{"ui/daemon/chat_takeover.go", "等待授权中"}:                   "Matches localized Qwen terminal output.",
	{"ui/daemon/chat_takeover.go", "等待授權中"}:                   "Matches localized Qwen terminal output.",
	{"ui/daemon/daemon.go", "\x1b[90m             ─── ✕ 中断 "}: "Terminal or shell output.",
	{"ui/daemon/daemon.go", "\x1b[90m             ─── ↺ 恢复 "}: "Terminal or shell output.",
	{"ui/daemon/pty_history.go", "─── ↺ 已恢复 "}:                "Matches or writes recovery markers in the terminal scrollback.",
	{"ui/daemon/pty_history.go", "↺ 已恢复 "}:                    "Matches or writes recovery markers in the terminal scrollback.",
	{"ui/daemon/pty_history.go", "↺ 已恢复"}:                     "Matches or writes recovery markers in the terminal scrollback.",
	{"ui/migrate/install_compat_darwin.go", "</string>\n  <key>CFBundleName</key><string>ohtty 兼容入口</string>\n  <key>CFBundleDisplayName</key><string>ohtty 兼容入口</string>\n  <key>CFBundlePackageType</key><string>APPL</string>\n  <key>CFBundleVersion</key><string>1</string>\n  <key>LSUIElement</key><true/>\n</dict>\n</plist>\n"}: "Static metadata for the legacy command-line compatibility bundle.",
	{"core/model/tool_operation.go", "安装"}:                                  "Reads operation titles persisted by older versions.",
	{"core/model/tool_operation.go", "更新"}:                                  "Reads operation titles persisted by older versions.",
	{"core/model/tool_operation.go", "卸载"}:                                  "Reads operation titles persisted by older versions.",
	{"core/ssh/transport/process.go", "\r\n─── SSH 已重连，已打开新 Shell ───\r\n"}: "Terminal scrollback marker.",
	{"core/ssh/transport/totp.go", "验证码"}:                                   "Matches one-time-password prompts sent by SSH servers.",
	{"core/ssh/transport/totp.go", "动态口令"}:                                  "Matches one-time-password prompts sent by SSH servers.",
	{"core/ssh/transport/totp.go", "动态密码"}:                                  "Matches one-time-password prompts sent by SSH servers.",
	{"core/ssh/transport/totp.go", "令牌"}:                                    "Matches one-time-password prompts sent by SSH servers.",
	{"ui/window/chat_context.go", "来源："}:                                    "Reads legacy source markers persisted in conversation drafts.",
	{"ui/window/chat_context.go", " · 可见输出"}:                                "Reads legacy source markers persisted in conversation drafts.",
	{"ui/window/chat_context.go", " · 选区"}:                                  "Reads legacy source markers persisted in conversation drafts.",
	{"ui/window/chat_handoff.go", "这个 Codex 是在终端里直接启动的，聊天暂时无法接管。重新打开后会继续同一个对话。"}: "Recognizes the reopen prompt returned by older background services.",
	{"ui/window/ssh.go", "SSH 密码"}:             "Recognizes SSH status payloads sent by older terminal hosts.",
	{"ui/window/ssh.go", "私钥口令"}:               "Recognizes SSH status payloads sent by older terminal hosts.",
	{"ui/window/ssh.go", "没有共同的 SSH 算法"}:       "Recognizes SSH status payloads sent by older terminal hosts.",
	{"ui/window/ssh.go", "正在连接 "}:              "Recognizes SSH status payloads sent by older terminal hosts.",
	{"ui/window/ssh.go", "正在认证 "}:              "Recognizes SSH status payloads sent by older terminal hosts.",
	{"ui/window/ssh.go", "正在等待 SSH 主机重新上线"}:    "Recognizes SSH status payloads sent by older terminal hosts.",
	{"ui/window/ssh.go", "原 SSH 通道已关闭，正在重新连接"}: "Recognizes SSH status payloads sent by older terminal hosts.",
	{"ui/window/ssh.go", "等待原 SSH 通道恢复"}:       "Recognizes SSH status payloads sent by older terminal hosts.",
	{"ui/window/ssh.go", "正在启动远程终端"}:           "Recognizes SSH status payloads sent by older terminal hosts.",
	{"ui/window/ssh.go", "远程主机未能启动终端"}:         "Recognizes SSH status payloads sent by older terminal hosts.",
	{"ui/app/main.go", "已导出 %d 个分屏的终端历史\n"}:    "Command-line output kept for compatibility.",
	{"ui/migrate/hooks.go", "用法: ohtty hooks migrate (--dry-run | --apply)；ohtty hooks install|remove <qwen|opencode|kimi|copilot|goose> (--dry-run | --apply)"}: "Command-line usage.",
	{"ui/migrate/install_compat_darwin.go", "旧应用包已保存在 %s\n"}:                                                                                                     "Command-line migration output.",
}

func TestChineseUIStringsAreInCatalog(t *testing.T) {
	const root = "../.."
	seen := make(map[sourceException]bool)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING && literal.Kind != token.CHAR {
				return true
			}
			value, err := strconv.Unquote(literal.Value)
			if err != nil || !strings.ContainsFunc(value, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
				return true
			}
			exception := sourceException{filepath.ToSlash(relative), value}
			if chineseSourceExceptions[exception] == "" {
				t.Errorf("%s: move %q to the translation catalog or document why it is data", set.Position(literal.Pos()), value)
			}
			seen[exception] = true
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for exception := range chineseSourceExceptions {
		if !seen[exception] {
			t.Errorf("unused exception in %s for %q", exception.path, exception.literal)
		}
	}
}

func TestCatalogLanguagesHaveMatchingMessages(t *testing.T) {
	zh, en := catalogs[Chinese], catalogs[English]
	for key := range en {
		if _, ok := zh[key]; !ok {
			t.Errorf("missing Chinese message for %s", key)
		}
	}
	for key, chinese := range zh {
		english, ok := en[key]
		if !ok {
			t.Errorf("missing English message for %s", key)
			continue
		}
		want := messagePlaceholders(chinese.other())
		if english.forms == nil {
			if got := messagePlaceholders(english.text); !slices.Equal(got, want) {
				t.Errorf("%s placeholder names = %v, want %v", key, got, want)
			}
			continue
		}
		for form, text := range english.forms {
			if got := messagePlaceholders(text); !slices.Equal(got, want) {
				t.Errorf("%s (%s) placeholder names = %v, want %v", key, form, got, want)
			}
		}
	}
}

func messagePlaceholders(text string) []string {
	tokens := placeholder.FindAllString(text, -1)
	slices.Sort(tokens)
	return slices.Compact(tokens)
}
