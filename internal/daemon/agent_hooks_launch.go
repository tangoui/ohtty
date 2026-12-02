package daemon

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/agent/codex"
	"github.com/tangoui/ohtty/internal/agenthook"
	"github.com/tangoui/ohtty/internal/childproc"
	"github.com/tangoui/ohtty/internal/envscrub"
	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/sys/pty"
)

var claudeResourceVersion = regexp.MustCompile(`^[0-9a-f]{64}$`)

func reapClaudePlugins(current string) {
	base := filepath.Dir(filepath.Dir(current))
	entries, _ := os.ReadDir(base)
	for _, entry := range entries {
		if !entry.IsDir() || !claudeResourceVersion.MatchString(entry.Name()) {
			continue
		}
		version := filepath.Join(base, entry.Name())
		if version == filepath.Dir(current) {
			continue
		}
		leases, err := os.ReadDir(filepath.Join(version, "leases"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			continue
		}
		busy := false
		for _, lease := range leases {
			release, err := lockHostFile(filepath.Join(version, "leases", lease.Name()), false)
			if err != nil {
				busy = true
				break
			}
			release()
		}
		if !busy {
			_ = os.RemoveAll(version)
		}
	}
}

func terminalCodexRequest(options pty.Options) agent.StartRequest {
	return agent.StartRequest{Instance: agent.Instance{AgentID: "codex", Path: options.Path}, Directory: options.Dir, Env: options.Env}
}

// prepareAgentHooks runs for managed child launches. A dedicated host holds the
// lease before starting Claude and releases it after the child has been reaped.
func (d *Daemon) prepareAgentHooks(provider model.CommandKind, options *pty.Options, instance string, codexShared bool) string {
	if !d.hosted || d.state.Settings.HookMode() != model.AgentHooksPerLaunch {
		return ""
	}
	executable, err := os.Executable()
	if err != nil {
		return ""
	}
	switch provider {
	case model.Claude:
		if runtime.GOOS == "windows" {
			return ""
		}
		plugin, err := agenthook.ClaudePlugin(d.store.Directory())
		if err != nil {
			return ""
		}
		leases := filepath.Join(filepath.Dir(plugin), "leases")
		if err := os.MkdirAll(leases, 0700); err != nil {
			return ""
		}
		reapClaudePlugins(plugin)
		options.Args = append(options.Args, "--plugin-dir", plugin)
		options.Env = append(options.Env, "OHTTY_HOOK_EXECUTABLE="+executable)
		return filepath.Join(leases, instance+".lock")
	case model.Codex:
		if codexShared {
			return ""
		}
		ctx := context.Background()
		request := terminalCodexRequest(*options)
		if consent := d.state.Settings.CodexHookConsent; consent != "" && runtime.GOOS != "windows" {
			hooks, err := codex.TerminalHookPreview(ctx, request, executable)
			if err == nil {
				if flags := codex.TrustedTerminalArgs(hooks, executable, consent); len(flags) > 0 {
					options.Args = append(options.Args, flags...)
					return ""
				}
			}
		}
		options.Args = append(options.Args, codex.TerminalNotifyArgs(ctx, request, executable)...)
	}
	return ""
}

func (d *Daemon) codexHookControl(request ipc.Control) ipc.Result {
	if !d.hosted {
		return fail(ipc.ErrProtocol)
	}
	if request.Op == "codexHookTrust" && request.Name == "" {
		return d.saveCodexHookConsent("")
	}
	if runtime.GOOS == "windows" {
		return fail(i18n.NewError("backend.codexHookUsesNotify"))
	}
	dir, err := sessionDirectory(request.Dir)
	if err != nil {
		return fail(err)
	}
	d.mu.Lock()
	preferred := d.state.Settings.AgentPaths["codex"]
	d.mu.Unlock()
	options, _, err := commandOptionsWithPath(dir, model.Command{Kind: model.AgentTool, AgentName: "codex"}, preferred)
	if err != nil {
		return fail(err)
	}
	executable, err := os.Executable()
	if err != nil {
		return fail(err)
	}
	hooks, err := codex.TerminalHookPreview(context.Background(), terminalCodexRequest(options), executable)
	if err != nil {
		return fail(err)
	}
	fingerprint := codex.HookFingerprint(hooks)
	if request.Op == "codexHookPreview" {
		result := ipc.Result{CodexHookConsent: fingerprint}
		for _, hook := range hooks {
			result.CodexHooks = append(result.CodexHooks, ipc.CodexHookDeclaration{Event: hook.Event, Command: hook.Command, Hash: hook.Hash})
		}
		return result
	}
	if request.Name != fingerprint {
		return fail(i18n.NewError("backend.codexHookChanged"))
	}
	return d.saveCodexHookConsent(fingerprint)
}

func (d *Daemon) saveCodexHookConsent(fingerprint string) ipc.Result {
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	next.Settings.CodexHookConsent = fingerprint
	if err := d.save(next); err != nil {
		return fail(err)
	}
	return ipc.Result{State: new(d.state.Clone())}
}

var qwenJSONFileCache sync.Map

func qwenJSONFileSupported(options pty.Options) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	info, err := os.Stat(options.Path)
	if err != nil {
		return false
	}
	key := options.Path + info.ModTime().String()
	if supported, ok := qwenJSONFileCache.Load(key); ok {
		return supported.(bool)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := childproc.Background(exec.CommandContext(ctx, options.Path, "--help"))
	cmd.Env = envscrub.Filter(options.Env)
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	if err != nil {
		return false
	}
	supported := bytes.Contains(output, []byte("--json-file"))
	qwenJSONFileCache.Store(key, supported)
	return supported
}
