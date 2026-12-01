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
	"time"

	"github.com/tangoui/ohssh/internal/agent"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/ohssh/internal/shellintegration"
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
	pane, terminal, err := d.newPane(sessionID, dir, r.Command, "", "")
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

func (d *Daemon) newPane(sessionID, dir string, command model.Command, id, agentID string) (model.Pane, *terminal, error) {
	return d.startPane(sessionID, dir, command, id, agentID, "", false, "")
}

func (d *Daemon) startPane(sessionID, dir string, command model.Command, id, agentID, sessionName string, restore bool, pending string) (model.Pane, *terminal, error) {
	options, title, err := commandOptionsWithPath(dir, command, d.state.Settings.AgentPaths[command.AgentName])
	if err != nil {
		return model.Pane{}, nil, err
	}
	return d.startPreparedPane(sessionID, command, id, agentID, sessionName, restore, pending, options, title)
}

func (d *Daemon) startPreparedPane(sessionID string, command model.Command, id, agentID, sessionName string, restore bool, pending string, options pty.Options, title string, writerLock ...string) (model.Pane, *terminal, error) {
	dir := options.Dir
	if id == "" {
		id = rand.Text()
	}
	instance := rand.Text()
	if options.Env == nil {
		options.Env = os.Environ()
	}
	options.Env = append(options.Env,
		"OHSSH_SESSION_ID="+sessionID, "OHSSH_PANE_ID="+id,
		"OHSSH_IPC_ENDPOINT="+d.store.Directory(), "OHSSH_PANE_INSTANCE="+instance)
	if command.Kind == model.Shell {
		if err := shellintegration.Prepare(d.store.Directory(), &options); err != nil {
			return model.Pane{}, nil, err
		}
		if pending != "" {
			options.Env = append(options.Env, "OHSSH_RECOVERY_COMMAND="+pending)
		}
	}
	if validAgentID(agentID) {
		switch command.AgentKind() {
		case model.Claude:
			options.Args = append(options.Args, "--resume", agentID)
		case model.Codex:
			options.Args = append(options.Args, "resume", agentID)
		}
	} else if restore {
		switch command.AgentKind() {
		case model.Claude:
			options.Args = append(options.Args, "--continue")
		case model.Codex:
			options.Args = append(options.Args, "resume", "--last")
		}
	}
	pane := model.Pane{ID: id, Command: command, Status: model.Running, LastCommand: title, AgentID: agentID, CurrentDir: dir, LastActivity: time.Now()}
	if provider := command.AgentKind(); provider == model.Claude || provider == model.Codex {
		pane.AgentProfile, _ = chatIdentity(agent.ID(provider))
	}
	if d.hosted {
		if sessionName == "" {
			if session := d.state.Session(sessionID); session != nil {
				sessionName = session.Name
			} else {
				sessionName = filepath.Base(dir)
			}
		}
		config := hostConfig{Session: sessionID, Instance: instance, Token: rand.Text() + rand.Text(), Options: options, RestoreHistory: restore}
		if len(writerLock) > 0 {
			config.WriterLock = writerLock[0]
		}
		term, _, err := launchPTYHost(d.profile, id, sessionName, config)
		if err != nil {
			return model.Pane{}, nil, err
		}
		term.agentKind = command.AgentKind()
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
	term.paneID, term.sessionID, term.instance, term.cwd = id, sessionID, instance, dir
	term.agentKind = command.AgentKind()
	if command.Kind == model.Custom {
		term.agentKind = commandAgent(command.Text)
	}
	return pane, term, nil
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
			return pty.Options{}, "", errors.New("所选 CLI 路径已变化，请在 AI 工具中重新检测")
		}
		inventory.Preferred = preferred
		if inventory.Selected().Path == "" {
			return pty.Options{}, "", fmt.Errorf("%s 未安装或未加入 PATH", inventory.Tool.Name)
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
				opts.Env = append(os.Environ(), "PATH="+path)
			}
		}
		if err != nil {
			return pty.Options{}, "", fmt.Errorf("%s 未安装或未加入登录 shell 的 PATH。请安装 %s CLI，并确认在终端运行 %s --version 成功", name, name, name)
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
