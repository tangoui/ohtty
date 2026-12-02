package transport

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/ohtty/internal/ssh/auth"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

var errNetwork = i18n.NewError("backend.sshNetworkUnavailable")

func contextClose(ctx context.Context, cleanup func()) func() {
	stop := context.AfterFunc(ctx, cleanup)
	return func() { stop() }
}

func (p *Process) connect(ctx context.Context, options Options) (*connection, error) {
	conn := &connection{}
	for _, host := range options.Chain {
		p.stage("connecting", i18n.NewError("backend.sshConnecting", "host", host.Name))
		addr := net.JoinHostPort(host.Host, strconv.Itoa(host.Port))
		var wire net.Conn
		var err error
		if conn.target != nil {
			wire, err = conn.target.DialContext(ctx, "tcp", addr)
		} else if host.SOCKS != "" {
			name, port, parseErr := net.SplitHostPort(host.SOCKS)
			number, _ := strconv.Atoi(port)
			if parseErr != nil {
				return nil, i18n.NewError("backend.socksAddressInvalid")
			}
			wire, err = auth.DialThroughSocks(auth.SocksProxyConfig{Host: name, Port: number}, addr, 8*time.Second)
		} else {
			wire, err = (&net.Dialer{Timeout: 8 * time.Second}).DialContext(ctx, "tcp", addr)
		}
		if err != nil {
			conn.Close()
			return nil, i18n.WrapError(errNetwork, "backend.sshConnectFailed", "error", errNetwork, "host", host.Name)
		}
		result, err := p.handshake(ctx, wire, host, addr, options)
		if err != nil {
			wire.Close()
			conn.Close()
			return nil, err
		}
		conn.target = result
		conn.clients = append(conn.clients, result)
	}
	if conn.target == nil {
		return nil, i18n.NewError("backend.sshHostUnavailable")
	}
	return conn, nil
}

// Authentication follows MinCode OSS terminal/ssh_auth.go (AGPL-3.0).
func (p *Process) handshake(ctx context.Context, wire net.Conn, host model.SSHHost, addr string, o Options) (*ssh.Client, error) {
	stop := contextClose(ctx, func() { wire.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		_ = wire.SetDeadline(deadline)
	}
	policy := auth.AlgorithmPolicyModern
	if host.Legacy {
		policy = auth.AlgorithmPolicyLegacy
	}
	algorithms := auth.AlgorithmSet(policy)
	cfg := &ssh.ClientConfig{User: host.User, Config: ssh.Config{KeyExchanges: algorithms.KeyExchanges, Ciphers: algorithms.Ciphers, MACs: algorithms.MACs}, HostKeyAlgorithms: algorithms.HostKeys}
	var failure error
	cfg.HostKeyCallback = func(_ string, _ net.Addr, key ssh.PublicKey) error {
		failure = p.verifyKey(ctx, o, addr, key)
		if failure == nil {
			p.stage("auth", i18n.NewError("backend.sshAuthenticating", "host", host.Name))
		}
		return failure
	}
	secret := func(questionKey string) (string, error) {
		if o.Secret != nil {
			if result, err := o.Secret(host.ID); err == nil && result != "" {
				return result, nil
			}
		}
		values, err := p.promptWithQuestionKey(ctx, "auth", host.Name, []string{i18n.T(i18n.Chinese, questionKey)}, questionKey)
		if err != nil {
			return "", err
		}
		return values[0], nil
	}
	if host.Auth == "password" {
		cfg.Auth = append(cfg.Auth, ssh.PasswordCallback(func() (string, error) { return secret("backend.sshPassword") }))
	}
	if host.Auth == "key" || host.Auth == "interactive" && host.IdentityFile != "" {
		cfg.Auth = append(cfg.Auth, ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			for _, keyPath := range auth.PrivateKeyPaths(host.IdentityFile) {
				data, err := os.ReadFile(keyPath)
				if err != nil {
					continue
				}
				signer, err := ssh.ParsePrivateKey(data)
				var encrypted *ssh.PassphraseMissingError
				if errors.As(err, &encrypted) {
					value, promptErr := secret("backend.sshKeyPassphrase")
					if promptErr != nil {
						return nil, promptErr
					}
					signer, err = ssh.ParsePrivateKeyWithPassphrase(data, []byte(value))
				}
				if err == nil {
					return []ssh.Signer{signer}, nil
				}
			}
			return nil, i18n.NewError("backend.privateKeyLoadFailed")
		}))
	}
	if host.Auth == "interactive" {
		cfg.Auth = append(cfg.Auth, ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			if o.Secret != nil {
				if seed, err := o.Secret(host.ID + "/totp"); err == nil && shouldAutoRespondTerminalTOTP(questions, &seed) {
					if code, err := generateTerminalTOTP(seed, time.Now()); err == nil {
						return []string{code}, nil
					}
				}
			}
			return p.prompt(ctx, "mfa", host.Name, questions)
		}))
	}
	var agentConn net.Conn
	if host.Auth == "agent" {
		cfg.Auth = append(cfg.Auth, ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			var err error
			agentConn, err = (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", os.Getenv("SSH_AUTH_SOCK"))
			if err != nil {
				return nil, err
			}
			return agent.NewClient(agentConn).Signers()
		}))
	}
	c, channels, requests, err := ssh.NewClientConn(wire, addr, cfg)
	if agentConn != nil {
		agentConn.Close()
	}
	if err != nil {
		if failure != nil {
			return nil, failure
		}
		if auth.IsNoCommonAlgorithmError(err) {
			return nil, i18n.NewError("backend.sshNoCommonAlgorithm")
		}
		if ctx.Err() != nil {
			return nil, i18n.NewError("backend.sshHandshakeTimeout")
		}
		return nil, i18n.NewError("backend.sshHandshakeFailed")
	}
	_ = wire.SetDeadline(time.Time{})
	return ssh.NewClient(c, channels, requests), nil
}

type hostAddr string

func (hostAddr) Network() string  { return "tcp" }
func (a hostAddr) String() string { return string(a) }

// Trust handling derives from MinCode OSS sshauth/known_hosts.go (AGPL-3.0).
// The selected profile owns this file. A first-use decision is always explicit.
func (p *Process) verifyKey(ctx context.Context, o Options, addr string, key ssh.PublicKey) error {
	check := func() error {
		if info, err := os.Lstat(o.KnownHosts); err == nil && !info.Mode().IsRegular() {
			return i18n.NewError("backend.knownHostsTypeInvalid")
		}
		cb, err := knownhosts.New(o.KnownHosts)
		if errors.Is(err, os.ErrNotExist) {
			return &knownhosts.KeyError{}
		}
		if err != nil {
			return err
		}
		return cb(addr, hostAddr(addr), key)
	}
	first := check()
	if first == nil {
		return nil
	}
	var missing *knownhosts.KeyError
	if !errors.As(first, &missing) || len(missing.Want) > 0 {
		return i18n.NewError("backend.fingerprintMismatch", "address", addr, "fingerprint", ssh.FingerprintSHA256(key))
	}
	if p.probe {
		return i18n.NewError("backend.fingerprintUntrusted", "fingerprint", ssh.FingerprintSHA256(key))
	}
	const questionKey = "backend.sshConfirmTrust"
	answer, err := p.promptWithQuestionKey(ctx, "trust", addr+" · "+key.Type()+" · "+ssh.FingerprintSHA256(key), []string{i18n.T(i18n.Chinese, questionKey)}, questionKey)
	if err != nil || answer[0] != "yes" {
		return i18n.NewError("backend.hostFingerprintRejected")
	}
	unlock, err := o.LockKnownHosts()
	if err != nil {
		return i18n.NewError("backend.knownHostsLockFailed")
	}
	defer unlock()
	if err := check(); err == nil {
		return nil
	} else if !errors.As(err, &missing) || len(missing.Want) > 0 {
		return i18n.NewError("backend.hostFingerprintChanged")
	}
	file, err := os.OpenFile(o.KnownHosts, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return i18n.NewError("backend.hostFingerprintSaveFailed")
	}
	_, err = file.WriteString(knownhosts.Line([]string{knownhosts.Normalize(addr)}, key) + " " + auth.TrustTimestampPrefix + time.Now().UTC().Format(time.RFC3339) + "\n")
	if errors.Join(err, file.Close()) != nil {
		return i18n.NewError("backend.hostFingerprintSaveFailed")
	}
	return nil
}
