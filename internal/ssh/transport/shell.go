package transport

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/i18n"
	"golang.org/x/crypto/ssh"
)

type connection struct {
	target  *ssh.Client
	clients []*ssh.Client
}

func (c *connection) Close() {
	for i := len(c.clients) - 1; i >= 0; i-- {
		_ = c.clients[i].Close()
	}
}

func (p *Process) shell(conn *connection, options Options) (int, bool) {
	p.stage("shell", i18n.NewError("backend.sshStartingTerminal"))
	release := contextClose(p.ctx, conn.Close)
	defer release()
	session, err := p.openShell(conn.target, options)
	if err != nil {
		p.stage("failed", i18n.NewError("backend.sshTerminalStartFailed"))
		return 1, false
	}
	defer session.Close()
	p.stage("ready", nil)
	done := make(chan error, 1)
	go func() { done <- session.Wait() }()
	var keepalive <-chan time.Time
	if !options.Chain[len(options.Chain)-1].DisableReconnect {
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		keepalive = ticker.C
	}
	for {
		select {
		case <-p.ctx.Done():
			return 0, false
		case err := <-done:
			p.mu.Lock()
			p.input = nil
			p.session = nil
			p.mu.Unlock()
			if err == nil {
				return 0, false
			}
			var exit *ssh.ExitError
			if errors.As(err, &exit) {
				return exit.ExitStatus(), false
			}
			return 1, true
		case <-keepalive:
			ping := make(chan error, 1)
			go func() { _, _, err := conn.target.SendRequest("keepalive@openssh.com", true, nil); ping <- err }()
			timeout := time.NewTimer(3 * time.Second)
			select {
			case err := <-ping:
				timeout.Stop()
				if err != nil {
					return 1, true
				}
			case <-timeout.C:
				p.stage("reconnecting", i18n.NewError("backend.sshWaitingForChannel"))
				grace := time.NewTimer(22 * time.Second)
				select {
				case err := <-ping:
					grace.Stop()
					if err != nil {
						return 1, true
					}
					p.stage("ready", nil)
				case <-grace.C:
					return 1, true
				case <-p.ctx.Done():
					grace.Stop()
					return 0, false
				case err := <-done:
					grace.Stop()
					var exit *ssh.ExitError
					if errors.As(err, &exit) {
						return exit.ExitStatus(), false
					}
					return 1, true
				}
			case <-p.ctx.Done():
				timeout.Stop()
				return 0, false
			}
		}
	}
}

func (p *Process) openShell(client *ssh.Client, options Options) (*ssh.Session, error) {
	open := func(command string) (*ssh.Session, error) {
		session, err := client.NewSession()
		if err != nil {
			return nil, err
		}
		p.mu.Lock()
		cols, rows := p.cols, p.rows
		p.mu.Unlock()
		_ = session.Setenv("COLORTERM", "truecolor")
		if options.ColorFGBG != "" {
			_ = session.Setenv("COLORFGBG", options.ColorFGBG)
		}
		if err := session.RequestPty("xterm-256color", rows, cols, nil); err != nil {
			session.Close()
			return nil, err
		}
		input, err := session.StdinPipe()
		if err != nil {
			session.Close()
			return nil, err
		}
		session.Stdout, session.Stderr = p.writer, p.writer
		if command == "" {
			err = session.Shell()
		} else {
			err = session.Start(command)
		}
		if err != nil {
			session.Close()
			return nil, err
		}
		p.mu.Lock()
		p.session, p.input = session, input
		p.mu.Unlock()
		return session, nil
	}
	if len(options.Command) != 0 {
		return open(visibleProgram(options.Directory, options.Command))
	}
	command := initialCommand(options.Directory, options.ShellRC)
	if command != "" {
		if session, err := open(command); err == nil {
			return session, nil
		}
	}
	return open("")
}

func visibleProgram(directory string, argv []string) string {
	var command strings.Builder
	if path.IsAbs(directory) {
		fmt.Fprintf(&command, "cd %s || exit 1\n", quote(directory))
	}
	command.WriteString("exec")
	for _, arg := range argv {
		command.WriteByte(' ')
		command.WriteString(quote(arg))
	}
	return "sh -lc " + quote(command.String())
}

func initialCommand(directory, rc string) string {
	var command strings.Builder
	if path.IsAbs(directory) && !strings.ContainsAny(directory, "\x00\r\n") {
		fmt.Fprintf(&command, "cd %s 2>/dev/null || :\n", quote(directory))
	}
	if rc == "" {
		if command.Len() == 0 {
			return ""
		}
		return command.String() + "exec \"${SHELL:-/bin/sh}\" -il"
	}
	if strings.Contains(rc, "\nOHTTY_SHELL_RC\n") {
		return ""
	}
	command.WriteString("if command -v bash >/dev/null 2>&1 && test -r /dev/fd/0; then\nexec bash --rcfile /dev/fd/3 -i 3<<'OHTTY_SHELL_RC'\n")
	command.WriteString(rc)
	command.WriteString("\nOHTTY_SHELL_RC\nfi\nexec \"${SHELL:-/bin/sh}\" -il")
	return "sh -c " + quote(command.String())
}

// Adapted from MinCode OSS terminal/ssh_initialization.go (AGPL-3.0).
func quote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
