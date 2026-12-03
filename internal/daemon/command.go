package daemon

import (
	"context"
	"crypto/rand"

	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/childproc"
	"github.com/tangoui/ohtty/internal/envscrub"
	"github.com/tangoui/ohtty/internal/i18n"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/ohtty/internal/shellintegration"
	"github.com/tangoui/tango/sys/pty"
)

func (d *Daemon) create(r ipc.Control) (model.Session, *terminal, error) {
	absolute, err := filepath.Abs(r.Dir)
	if err != nil {
		return model.Session{}, nil, err
	}
	dir, err := sessionDirectory(absolute)
	if err != nil {
		return model.Session{}, nil, err
	}
	name := strings.TrimSpace(r.Name)
	if name == "" {
		name = filepath.Base(dir)
	}
	sessionID := rand.Text()
	pane, terminal, err := d.newPane(sessionID, dir, r.Command, "", "", r.TerminalPalette)
	if err != nil {
		return model.Session{}, nil, err
	}
	return model.Session{
		ID: sessionID, Name: name, HostID: "local", Dir: dir,
		Panes: []model.Pane{pane}, Root: &model.Node{PaneID: pane.ID},
	}, terminal, nil
}

func sessionDirectory(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("choose an absolute working directory")
	}
	dir := filepath.Clean(path)
	info, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("choose a working directory")
	}
	return dir, nil
}

func (d *Daemon) newPane(sessionID, dir string, command model.Command, id, agentID string, palette *ipc.TerminalPalette) (model.Pane, *terminal, error) {
	return d.startPane(sessionID, dir, command, id, agentID, "", false, "", palette)
}

func (d *Daemon) startPane(sessionID, dir string, command model.Command, id, agentID, sessionName string, restore bool, pending string, palette ...*ipc.TerminalPalette) (model.Pane, *terminal, error) {
	options, title, err := commandOptionsWithPath(dir, command, d.state.Settings.AgentPaths[command.AgentName])
	if err != nil {
		return model.Pane{}, nil, err
	}
	var colors *ipc.TerminalPalette
	if len(palette) != 0 {
		colors = palette[0]
	}
	return d.startPreparedPane(sessionID, command, id, agentID, sessionName, restore, pending, options, title, colors)
}

func (d *Daemon) startPreparedPane(sessionID string, command model.Command, id, agentID, sessionName string, restore bool, pending string, options pty.Options, title string, palette *ipc.TerminalPalette, writerLock ...string) (model.Pane, *terminal, error) {
	return d.startPreparedPaneMode(sessionID, command, id, agentID, sessionName, restore, pending, options, title, palette, false, writerLock...)
}

func (d *Daemon) startPreparedPaneMode(sessionID string, command model.Command, id, agentID, sessionName string, restore bool, pending string, options pty.Options, title string, palette *ipc.TerminalPalette, codexShared bool, writerLock ...string) (model.Pane, *terminal, error) {
	return d.startPreparedAgentPane(sessionID, command, id, agentID, sessionName, restore, pending, options, title, palette, codexShared, false, writerLock...)
}

func (d *Daemon) startPreparedAgentPane(sessionID string, command model.Command, id, agentID, sessionName string, restore bool, pending string, options pty.Options, title string, palette *ipc.TerminalPalette, codexShared, fork bool, writerLock ...string) (model.Pane, *terminal, error) {
	dir := options.Dir
	if id == "" {
		id = rand.Text()
	}
	instance := rand.Text()
	if options.Env == nil {
		options.Env = envscrub.Environ()
	}
	options.Env = withTerminalColorEnv(options.Env, palette)
	options.Env = append(options.Env,
		"OHTTY_SESSION_ID="+sessionID, "OHTTY_PANE_ID="+id,
		"OHTTY_IPC_ENDPOINT="+d.store.Directory(), "OHTTY_PANE_INSTANCE="+instance)
	if command.Kind == model.Shell {
		if err := shellintegration.Prepare(d.store.Directory(), &options); err != nil {
			return model.Pane{}, nil, err
		}
		if pending != "" {
			options.Env = append(options.Env, "OHTTY_RECOVERY_COMMAND="+pending)
		}
	}
	provider := model.CommandKind(agent.SessionProvider(agent.ID(command.AgentKind())))
	if command.Kind == model.Custom {
		provider = commandAgent(command.Text)
	}
	var resourceLease string
	if command.Kind != model.Custom {
		resourceLease = d.prepareAgentHooks(provider, &options, instance, codexShared)
	}
	if resume := agent.SessionResumeArgs(agent.ID(provider), agentID); !fork && len(resume) != 0 && command.Kind != model.Custom {
		options.Args = append(options.Args, resume...)
	} else if restore && !fork {
		switch provider {
		case model.Claude:
			options.Args = append(options.Args, "--continue")
		case model.Codex:
			options.Args = append(options.Args, "resume", "--last")
		}
	} else if (provider == model.Claude || provider == "qwen-code" || provider == "copilot") && command.Kind != model.Custom && !fork {
		agentID = newClaudeSessionID()
		options.Args = append(options.Args, "--session-id", agentID)
	}
	if d.hosted && provider == model.Codex && command.Kind != model.Custom && !codexShared && codexNoDaemonSupported(options) {
		options.Args = append(options.Args, "--no-daemon")
	}
	now := time.Now()
	pane := model.Pane{ID: id, Command: command, Status: model.Running, LastCommand: title, AgentID: agentID, CurrentDir: dir, LastActivity: now}
	if agent.SessionSupportFor(agent.ID(provider)).Resume == agent.Supported {
		pane.Agent, pane.AgentStartedAt, pane.AgentDirectory = provider, now, dir
		pane.AgentProfile, _ = chatIdentity(agent.ID(provider))
	}
	if err := launchProblem(options); err != nil {
		return model.Pane{}, nil, err
	}
	if d.hosted {
		if sessionName == "" {
			if session := d.state.Session(sessionID); session != nil {
				sessionName = session.Name
			} else {
				sessionName = filepath.Base(dir)
			}
		}
		config := hostConfig{Session: sessionID, Instance: instance, Token: rand.Text() + rand.Text(), Options: options, RestoreHistory: restore, TerminalPalette: palette, ResourceLease: resourceLease}
		config.AgentTeams = command.Kind == model.AgentTool && command.AgentName == "claude-agent-teams"
		config.QwenEvents = provider == "qwen-code" && command.Kind != model.Custom && qwenJSONFileSupported(options)
		if len(writerLock) > 0 {
			config.WriterLock = writerLock[0]
		}
		term, _, err := launchPTYHost(d.profile, id, sessionName, config)
		if err != nil {
			return model.Pane{}, nil, err
		}
		if pending != "" && command.Kind == model.Shell {
			term.aiTerminal.idle = false
			term.aiTerminal.userDirty = true
		}
		term.agentKind = provider
		term.fallbackOnExit = restore && (term.agentKind == model.Claude || term.agentKind == model.Codex)
		if command.Kind == model.Custom {
			term.agentKind = commandAgent(command.Text)
		}
		return pane, term, nil
	}
	process, err := d.start(options)
	if err != nil {
		return model.Pane{}, nil, fmt.Errorf("start %s: %w", title, err)
	}
	term := newTerminal(process, d.handleTerminalEvents)
	setTerminalPalette(term, palette)
	term.paneID, term.sessionID, term.instance, term.cwd = id, sessionID, instance, dir
	term.agentKind = command.AgentKind()
	if command.Kind == model.Custom {
		term.agentKind = commandAgent(command.Text)
	}
	return pane, term, nil
}

var codexNoDaemonCache sync.Map

func codexNoDaemonSupported(options pty.Options) bool {
	info, err := os.Stat(options.Path)
	if err != nil {
		return false
	}
	type executableIdentity struct {
		path    string
		size    int64
		changed time.Time
	}
	key := executableIdentity{options.Path, info.Size(), info.ModTime()}
	if cached, ok := codexNoDaemonCache.Load(key); ok {
		return cached.(bool)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := childproc.Background(exec.CommandContext(ctx, options.Path, "--help"))
	cmd.Env = options.Env
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	supported := err == nil && strings.Contains(string(output), "--no-daemon")
	if err == nil {
		codexNoDaemonCache.Store(key, supported)
	}
	return supported
}

func newClaudeSessionID() string {
	var value [16]byte
	rand.Read(value[:])
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[:4], value[4:6], value[6:8], value[8:10], value[10:])
}

func validAgentID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, r := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if r != '-' {
				return false
			}
		} else if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

func commandOptions(dir string, command model.Command) (pty.Options, string, error) {
	return commandOptionsWithPath(dir, command, "")
}

func commandOptionsWithPath(dir string, command model.Command, preferred string) (pty.Options, string, error) {
	if !command.Valid() {
		return pty.Options{}, "", errors.New("choose an initial command")
	}
	shell, args := pty.DefaultShell()
	opts := pty.Options{Dir: dir, Path: shell, Args: args, Cols: 80, Rows: 24}
	switch command.Kind {
	case model.Shell:
		return opts, filepath.Base(shell), nil
	case model.Custom:
		if runtime.GOOS == "windows" {
			return pty.Options{}, "", errors.New("custom shell commands are supported on macOS and Linux")
		}
		opts.Args = []string{shell, "-l", "-c", command.Text}
		return opts, command.Text, nil
	case model.AgentTool:
		host := agentHost()
		inventory, err := agent.Probe(context.Background(), host, command.AgentName)
		if err != nil {
			return pty.Options{}, "", err
		}
		if (inventory.Selected().Path == "" || preferred != "" && preferred != inventory.GUI.Path) && runtime.GOOS != "windows" {
			host.LoginPath, err = loginPath(shell, false)
			if err != nil {
				return pty.Options{}, "", err
			}
			inventory, err = agent.Probe(context.Background(), host, command.AgentName)
			if err != nil {
				return pty.Options{}, "", err
			}
		}
		if preferred != "" && preferred != inventory.GUI.Path && preferred != inventory.Login.Path {
			return pty.Options{}, "", i18n.NewError("backend.selectedCLIPathChanged")
		}
		inventory.Preferred = preferred
		if inventory.Selected().Path == "" {
			return pty.Options{}, "", i18n.NewError("backend.cliMissing", "name", inventory.Tool.Name)
		}
		spec, err := agent.TerminalLaunch(inventory.Selected(), agent.LaunchOptions{Directory: dir, Model: command.Model, Effort: command.Effort})
		if err != nil {
			return pty.Options{}, "", err
		}
		opts.Path, opts.Args, opts.Env = spec.Path, spec.Args, spec.Env
		return opts, inventory.Tool.Program, nil
	case model.Claude, model.Codex:
		name := string(command.Kind)
		binary, err := exec.LookPath(name)
		if err != nil && runtime.GOOS != "windows" {
			path, probeErr := loginPath(shell, false)
			if probeErr != nil {
				return pty.Options{}, "", probeErr
			}
			for _, dir := range filepath.SplitList(path) {
				if !filepath.IsAbs(dir) {
					continue
				}
				if found, lookupErr := exec.LookPath(filepath.Join(dir, name)); lookupErr == nil {
					binary, err = found, nil
					break
				}
			}
			if err == nil {
				opts.Env = append(envscrub.Environ(), "PATH="+path)
			}
		}
		if err != nil {
			return pty.Options{}, "", i18n.NewError("backend.cliMissingFromLoginPath", "name", name)
		}
		opts.Path, opts.Args = binary, []string{binary}
		return opts, name, nil
	default:
		return pty.Options{}, "", ipc.ErrProtocol
	}
}

func agentHost() agent.Host {
	return agent.Host{GOOS: runtime.GOOS, GUIPath: os.Getenv("PATH"), PathExt: os.Getenv("PATHEXT")}
}
