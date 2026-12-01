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
	options, title, err := commandOptions(dir, command)
	if err != nil {
		return model.Pane{}, nil, err
	}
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
		switch command.Kind {
		case model.Claude:
			options.Args = append(options.Args, "--resume", agentID)
		case model.Codex:
			options.Args = append(options.Args, "resume", agentID)
		}
	} else if restore {
		switch command.Kind {
		case model.Claude:
			options.Args = append(options.Args, "--continue")
		case model.Codex:
			options.Args = append(options.Args, "resume", "--last")
		}
	}
	pane := model.Pane{ID: id, Command: command, Status: model.Running, LastCommand: title, AgentID: agentID, CurrentDir: dir, LastActivity: time.Now()}
	if d.hosted {
		if sessionName == "" {
			if session := d.state.Session(sessionID); session != nil {
				sessionName = session.Name
			} else {
				sessionName = filepath.Base(dir)
			}
		}
		term, _, err := launchPTYHost(d.profile, id, sessionName, hostConfig{Session: sessionID, Instance: instance,
			Token: rand.Text() + rand.Text(), Options: options, RestoreHistory: restore})
		if err != nil {
			return model.Pane{}, nil, err
		}
		term.agentKind = command.Kind
		term.fallbackOnExit = restore && (command.Kind == model.Claude || command.Kind == model.Codex)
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
	term.agentKind = command.Kind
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
	case model.Claude, model.Codex:
		name := string(command.Kind)
		binary, err := exec.LookPath(name)
		if err != nil && runtime.GOOS != "windows" {
			path := loginPath(shell)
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

func loginPath(shell string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const marker = "ohssh-login-path="
	b, err := exec.CommandContext(ctx, shell, "-l", "-c", "printf '\\n"+marker+"%s\\n' \"$PATH\"").Output()
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		if strings.HasPrefix(line, marker) {
			return strings.TrimPrefix(line, marker)
		}
	}
	return ""
}
