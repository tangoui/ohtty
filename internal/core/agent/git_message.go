package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/envscrub"
)

var ErrGitMessageAuth = errors.New("agent sign-in required")
var ErrGitMessageUnsupported = errors.New("agent does not support commit message generation")

var gitMessageUnauthorized = regexp.MustCompile(`(?i)\b(?:status(?: code)?[ :=]+401|http(?:/[0-9.]+)?[ :]+401|401 unauthorized)\b`)

func gitMessageAuthRequired(text string) bool {
	if gitMessageUnauthorized.MatchString(text) {
		return true
	}
	text = strings.ToLower(text)
	for _, marker := range []string{"not logged in", "not signed in", "login required", "sign in required", "authentication required", "invalid api key", "unauthorized", "please log in"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func StreamGitMessage(ctx context.Context, id ID, executable string, prompt io.Reader, emit func(string)) error {
	var args []string
	switch id {
	case "claude":
		args = []string{"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
			"--tools", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--setting-sources", "", "--no-session-persistence"}
	case "codex":
		args = []string{"exec", "--json", "--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only",
			"-c", `approval_policy="never"`, "-c", `web_search="disabled"`, "-c", "mcp_servers={}",
			"--disable", "shell_tool", "--disable", "hooks", "-"}
	default:
		return ErrGitMessageUnsupported
	}
	dir, err := os.MkdirTemp("", "ohtty-git-message-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir, cmd.Env = dir, envscrub.Filter(os.Environ())
	cmd.Stdin = prompt
	cmd.WaitDelay = 250 * time.Millisecond
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr gitMessageLimitedOutput
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	stopIO := context.AfterFunc(ctx, func() { _ = stdout.Close() })
	defer stopIO()
	scan := bufio.NewScanner(stdout)
	scan.Buffer(make([]byte, 4096), 2<<20)
	emitted := 0
	authRequired, failed := false, false
	for scan.Scan() {
		var event struct {
			Type, Message, Result string
			IsError               bool `json:"is_error"`
			Item                  struct{ Type, Text string }
			Event                 struct {
				Type  string
				Delta struct{ Type, Text string }
			}
			Error struct{ Message string }
		}
		if json.Unmarshal(scan.Bytes(), &event) != nil {
			continue
		}
		switch {
		case event.Type == "error":
			authRequired = authRequired || gitMessageAuthRequired(event.Message)
		case event.Type == "turn.failed":
			failed = true
			authRequired = authRequired || gitMessageAuthRequired(event.Error.Message)
		case event.Type == "result" && event.IsError:
			failed = true
			authRequired = authRequired || gitMessageAuthRequired(event.Result)
		}
		text := ""
		switch {
		case id == "claude" && event.Type == "stream_event" && event.Event.Type == "content_block_delta" && event.Event.Delta.Type == "text_delta":
			text = event.Event.Delta.Text
		case id == "codex" && event.Type == "item.completed" && event.Item.Type == "agent_message":
			text = event.Item.Text
		}
		if text != "" && ctx.Err() == nil {
			emitted += len(text)
			if emitted > 64<<10 {
				cancel()
				_ = cmd.Wait()
				return errors.New("agent commit message exceeds the output limit")
			}
			emit(text)
		}
	}
	if scan.Err() != nil {
		cancelled := ctx.Err()
		cancel()
		_ = cmd.Wait()
		if cancelled != nil {
			return cancelled
		}
		return scan.Err()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if (err != nil || failed || emitted == 0) && (authRequired || gitMessageAuthRequired(stderr.buf.String())) {
		return ErrGitMessageAuth
	}
	if err != nil {
		return err
	}
	if failed {
		return errors.New("agent could not generate a commit message")
	}
	if emitted == 0 {
		return errors.New("agent returned no commit message")
	}
	return nil
}

type gitMessageLimitedOutput struct{ buf bytes.Buffer }

func (w *gitMessageLimitedOutput) Write(data []byte) (int, error) {
	_, _ = w.buf.Write(data[:min(len(data), (64<<10)-w.buf.Len())])
	return len(data), nil
}
