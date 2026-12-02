package daemon

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/ohtty/internal/shellintegration"
	"github.com/tangoui/ohtty/internal/ssh/auth"
	"github.com/tangoui/ohtty/internal/ssh/config"
	"github.com/tangoui/ohtty/internal/ssh/credentials"
	"github.com/tangoui/ohtty/internal/ssh/transport"
)

func startRemoteProcess(profile ipc.Profile, spec hostConfig) *transport.Process {
	path := filepath.Join(profile.Root, "ssh-known-hosts")
	rc := ""
	if spec.SSH[len(spec.SSH)-1].IntegrateShell {
		rc = shellintegration.RemoteBashRC()
	}
	return transport.Start(transport.Options{
		Chain:          spec.SSH,
		KnownHosts:     path,
		Directory:      spec.SSHDirectory,
		Command:        spec.SSHCommand,
		ShellRC:        rc,
		ColorFGBG:      terminalColorEnv(spec.TerminalPalette),
		LockKnownHosts: func() (func(), error) { return lockHostFile(path+".lock", true) },
		Secret:         credentials.System(profile.Root, profile.LegacyRoot).Read,
	})
}

func (d *Daemon) launchSSH(s model.State, sessionID, hostID, dir, paneID string, restoring bool, palette *ipc.TerminalPalette, command ...string) (model.Pane, *terminal, error) {
	if !d.hosted {
		return model.Pane{}, nil, errors.New("SSH 需要独立终端宿主")
	}
	chain := []model.SSHHost{}
	seen := map[string]bool{}
	for id := hostID; id != ""; {
		p := s.SSHHost(id)
		if p == nil || !p.HasSSH() || seen[id] || len(chain) >= 8 {
			return model.Pane{}, nil, errors.New("主机不存在或跳板链配置无效")
		}
		seen[id] = true
		chain = append(chain, *p)
		id = p.JumpID
	}
	if len(chain) == 0 {
		return model.Pane{}, nil, errors.New("请选择 SSH 主机")
	}
	target := chain[0]
	if dir == "" {
		dir = target.DefaultDir
	}
	slices.Reverse(chain)
	if paneID == "" {
		paneID = rand.Text()
	}
	term, _, err := launchPTYHost(d.profile, paneID, target.Name, hostConfig{Session: sessionID, Instance: rand.Text(), Token: rand.Text() + rand.Text(), SSH: chain, SSHDirectory: dir, SSHCommand: command, RestoreHistory: restoring, TerminalPalette: palette})
	if err != nil {
		return model.Pane{}, nil, err
	}
	term.ssh = true
	return model.Pane{ID: paneID, Command: model.Command{Kind: model.Shell}, Status: model.Running, LastCommand: target.Name, CurrentDir: dir, CurrentDirRemote: true, LastActivity: time.Now()}, term, nil
}

func (d *Daemon) sshControl(r ipc.Control) ipc.Result {
	switch r.Op {
	case "testSSHHost":
		return d.testSSHHost(r)
	case "sshStatus", "sshAnswer", "sshRetry":
		d.mu.Lock()
		term := d.terminals[r.PaneID]
		pane := d.state.Session(r.SessionID).Pane(r.PaneID)
		d.mu.Unlock()
		if term == nil || !term.ssh || pane == nil || term.host == nil {
			return fail(errors.New("SSH 分屏未连接"))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var reply ipc.Result
		if err := term.host.client.Call(ctx, r, &reply); err != nil {
			return fail(err)
		}
		return reply
	case "listSSHKnown", "removeSSHKnown":
		path := filepath.Join(d.profile.Root, "ssh-known-hosts")
		unlock, err := lockHostFile(path+".lock", true)
		if err != nil {
			return fail(err)
		}
		defer unlock()
		if r.Op == "removeSSHKnown" {
			if err := auth.RemoveKnownHost(path, r.Name); err != nil {
				return fail(err)
			}
		}
		_, entries, err := auth.ListKnownHosts(path)
		if err != nil {
			return fail(err)
		}
		return ipc.Result{SSHKnown: entries}
	case "importSSH":
		home, err := os.UserHomeDir()
		if err != nil {
			return fail(err)
		}
		profiles, warnings, err := config.Discover(home)
		if err != nil {
			return fail(err)
		}
		hosts := make([]model.SSHHost, 0, len(profiles))
		ids := make(map[string]string, len(profiles))
		for _, p := range profiles {
			ids[p.Alias] = rand.Text()
		}
		for _, p := range profiles {
			host := model.SSHHost{ID: ids[p.Alias], Name: p.Alias, Host: p.Host, Port: p.Port, User: p.Username, Auth: "agent", IdentityFile: p.IdentityFile, IntegrateShell: true}
			if p.IdentityFile != "" {
				host.Auth = "key"
			}
			if p.ProxyJump != "" {
				host.JumpID = ids[p.ProxyJump]
				if host.JumpID == "" {
					warnings = append(warnings, "未能解析 "+p.Alias+" 的跳板别名 "+p.ProxyJump)
					continue
				}
			}
			if host.Validate() == nil {
				hosts = append(hosts, host)
			}
		}
		return ipc.Result{SSHHosts: hosts, SSHWarnings: warnings}
	default:
		return fail(ipc.ErrProtocol)
	}
}

func (d *Daemon) testSSHHost(r ipc.Control) ipc.Result {
	host := r.SSHHost
	useStoredSecrets := host.ID != ""
	if host.ID == "" {
		host.ID = rand.Text()
	}
	if err := host.Validate(); err != nil {
		return fail(err)
	}
	if !host.HasSSH() {
		return fail(errors.New("该主机未配置 SSH"))
	}
	d.mu.Lock()
	state := d.state.Clone()
	d.mu.Unlock()
	chain := []model.SSHHost{host}
	seen := map[string]bool{host.ID: true}
	for id := host.JumpID; id != ""; {
		jump := state.SSHHost(id)
		if jump == nil || seen[id] || len(chain) >= 8 {
			return fail(errors.New("跳板链无效"))
		}
		seen[id] = true
		chain = append(chain, *jump)
		id = jump.JumpID
	}
	slices.Reverse(chain)
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	defer cancel()
	readSecret := credentials.System(d.profile.Root, d.profile.LegacyRoot).Read
	return fail(transport.TestConnection(ctx, transport.Options{Chain: chain, KnownHosts: filepath.Join(d.profile.Root, "ssh-known-hosts"), Secret: func(id string) (string, error) {
		if id == host.ID && r.SSHSecret != "" {
			return r.SSHSecret, nil
		}
		if id == host.ID+"/totp" && r.SSHTOTP != "" {
			return r.SSHTOTP, nil
		}
		if !useStoredSecrets && (id == host.ID || id == host.ID+"/totp") {
			return "", nil
		}
		return readSecret(id)
	}}))
}

func (d *Daemon) saveSSHHost(next *model.State, r ipc.Control) error {
	host := r.SSHHost
	if host.ID == "" {
		host.ID = rand.Text()
	}
	host.Name = strings.TrimSpace(host.Name)
	host.Host = strings.TrimSpace(host.Host)
	host.User = strings.TrimSpace(host.User)
	host.DefaultDir = strings.TrimSpace(host.DefaultDir)
	if err := host.Validate(); err != nil {
		return err
	}
	for i, entry := range next.SSHHosts {
		if entry.ID == host.ID {
			if entry.Host != host.Host || entry.Port != host.Port || entry.User != host.User || entry.Auth != host.Auth || entry.IdentityFile != host.IdentityFile {
				return errors.New("变更连接身份时请新建主机配置")
			}
			next.SSHHosts[i] = host
			goto validated
		}
	}
	next.SSHHosts = append(next.SSHHosts, host)
validated:
	if err := next.Validate(); err != nil {
		return err
	}
	seen := make(map[string]bool)
	for current := next.SSHHost(host.ID); current != nil; current = next.SSHHost(current.JumpID) {
		if seen[current.ID] || len(seen) >= 8 {
			return errors.New("跳板链存在循环或过长")
		}
		seen[current.ID] = true
	}
	if (r.SSHSecret != "" || r.SSHTOTP != "" || r.FTPSecret != "") && !d.hosted {
		return errors.New("凭据保存需要后台宿主")
	}
	if r.FTPSecret != "" {
		config := host.TransferConfig()
		if config.Protocol != model.FTP && config.Protocol != model.FTPS {
			return errors.New("请选择 FTP 或显式 FTPS，再保存文件传输密码")
		}
		if strings.ContainsAny(r.FTPSecret, "\x00\r\n") {
			return errors.New("FTP 密码含有无效字符")
		}
		if err := credentials.System(d.profile.Root).Save(config.CredentialID(host.ID), r.FTPSecret); err != nil {
			return err
		}
	}
	if r.SSHSecret != "" {
		if err := credentials.System(d.profile.Root).Save(host.ID, r.SSHSecret); err != nil {
			return err
		}
	}
	if r.SSHTOTP != "" {
		if err := credentials.System(d.profile.Root).Save(host.ID+"/totp", r.SSHTOTP); err != nil {
			return err
		}
	}
	return nil
}
