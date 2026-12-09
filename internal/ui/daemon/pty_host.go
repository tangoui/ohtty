package daemon

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/appenv"
	"github.com/tangoui/ohtty/internal/core/envscrub"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/ssh/transport"
	"github.com/tangoui/tango/sys/pty"
	"github.com/tangoui/tango/ui/terminal/vt"
)

const hostProtocol = "1"

type hostConfig struct {
	QwenEvents               bool
	SSHCommand               []string
	WriterLock               string
	ResourceLease            string
	SSH                      []model.SSHHost
	SSHDirectory             string
	Session, Instance, Token string
	Options                  pty.Options
	TerminalPalette          *ipc.TerminalPalette
	RestoreHistory           bool
	AgentTeams               bool `json:",omitempty"`
}

type hostCredential struct {
	Session, Pane, Instance, Token string
}

func hostArguments(profile ipc.Profile, pane, name string) []string {
	label := strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	if len(label) > 160 {
		label = label[:160]
	}
	return []string{"pty-host", profile.Root, pane, label, hostProtocol}
}

func hostCredentialPath(profile ipc.Profile) string {
	return filepath.Join(profile.Root, profile.Socket+".key")
}

func RunPTYHost(args []string, stdin io.Reader) error {
	if len(args) != 4 || args[3] != hostProtocol || args[1] == "" {
		return errors.New("invalid PTY host arguments")
	}
	profile, err := ipc.NewProfile(args[0])
	if err != nil {
		return err
	}
	endpoint := ipc.HostProfile(profile, args[1])
	if err := ipc.Prepare(endpoint); err != nil {
		return err
	}
	unlock, err := lockHost(endpoint)
	if err != nil {
		return err
	}
	defer unlock()
	var config hostConfig
	if err := json.NewDecoder(io.LimitReader(stdin, 4<<20)).Decode(&config); err != nil {
		return errors.New("invalid PTY host configuration")
	}
	if config.Token == "" || config.Instance == "" {
		return errors.New("incomplete PTY host configuration")
	}
	if config.WriterLock != "" {
		release, err := lockHostFile(config.WriterLock, false)
		if err != nil {
			return err
		}
		defer release()
	}
	if config.ResourceLease != "" {
		release, err := lockHostFile(config.ResourceLease, false)
		if err != nil {
			return err
		}
		defer release()
	}
	listener, err := ipc.Listen(endpoint)
	if err != nil {
		return err
	}
	defer listener.Close()
	var process Process
	var sshProcess *transport.Process
	pid := 0
	if len(config.SSH) > 0 {
		sshProcess = startRemoteProcess(profile, config)
		process = sshProcess
	} else {
		if config.Options.Env == nil {
			config.Options.Env = envscrub.Environ()
		} else {
			config.Options.Env = envscrub.Filter(config.Options.Env)
		}
		if config.AgentTeams {
			config.Options.Env = append(config.Options.Env, "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1")
		}
		stopEvents := attachQwenEvents(profile, args[1], &config)
		defer stopEvents()
		local, err := startPTY(config.Options)
		if err != nil {
			return errors.New("PTY host could not start the child process")
		}
		process, pid = local, local.Pid()
	}
	host := &ptyHost{config: config, profile: profile, pane: args[1], listener: listener,
		state:     ipc.HostState{Instance: config.Instance, PID: pid, HostPID: os.Getpid(), CWD: config.Options.Dir, Remote: sshProcess != nil},
		ssh:       sshProcess,
		connected: make(chan struct{})}
	host.state.ProcessKey = processKey(pid)
	host.term = newTerminal(process, host.observe)
	host.prefillBash = filepath.Base(config.Options.Path) == "bash" && appenv.FromList(config.Options.Env, "RECOVERY_COMMAND") != ""
	host.restore()
	setTerminalPalette(host.term, config.TerminalPalette)
	host.credential = hostCredentialPath(endpoint)
	if err := writeHostJSON(host.credential, hostCredential{config.Session, host.pane, config.Instance, config.Token}); err != nil {
		host.term.retire()
		<-host.term.reaped
		return err
	}
	defer os.Remove(host.credential)
	host.persistStatus()
	done := make(chan struct{})
	go host.term.run(func(code int) {
		host.mu.Lock()
		host.state.Exited, host.state.ExitCode = true, code
		host.mu.Unlock()
		host.persistStatus()
		host.saveHistory(true)
		host.term.mu.Lock()
		frame := ipc.Marshal(ipc.StreamEnd, 0, 0, 0, ipc.HostState{Exited: true, ExitCode: code})
		host.term.broadcast(ipc.StreamEnd, frame.Payload)
		host.term.mu.Unlock()
		select {
		case <-host.connected:
			time.Sleep(90 * time.Millisecond)
		case <-time.After(time.Second):
		}
		listener.Close()
		close(done)
	})
	go host.historyLoop(done)
	go func() {
		<-host.term.reaped
		select {
		case <-done:
		case <-time.After(700 * time.Millisecond):
			_ = process.Close()
		}
	}()
	defer func() { <-done }()
	for {
		conn, err := listener.Accept()
		if err != nil {
			return nil
		}
		go host.serve(conn)
	}
}

type ptyHost struct {
	ftpMu            sync.Mutex
	ftp              *ftpWorkspace
	ssh              *transport.Process
	mu               sync.Mutex
	config           hostConfig
	profile          ipc.Profile
	pane, credential string
	listener         net.Listener
	term             *terminal
	state            ipc.HostState
	connected        chan struct{}
	connectOnce      sync.Once
	pendingCommand   string
	prefillBash      bool
	historyEpoch     uint64
	historySequence  uint64
	historyDisabled  bool
	historyShadow    *vt.Terminal
	lastHistory      time.Time
	saveMu           sync.Mutex
}

func (h *ptyHost) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	welcome, err := ipc.ServerHandshake(conn, h.config.Instance)
	if err != nil {
		return
	}
	peer := ipc.NewPeer(conn)
	defer peer.Close()
	first, err := peer.Read()
	var auth ipc.Control
	if err != nil || first.Kind != ipc.Request || first.ID == 0 || ipc.Decode(first.Payload, &auth) != nil ||
		auth.Op != "hostAuth" || auth.PaneID != h.pane || auth.SessionID != h.config.Session ||
		subtle.ConstantTimeCompare([]byte(auth.HostToken), []byte(h.config.Token)) != 1 {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	h.mu.Lock()
	state := h.state
	h.mu.Unlock()
	if !peer.Send(ipc.Marshal(ipc.Response, first.ID, 0, 0, ipc.Result{Host: &state})) {
		return
	}
	var stream uint64
	defer func() {
		if stream != 0 {
			h.term.detach(peer, stream)
		}
	}()
	for {
		frame, err := peer.Read()
		if err != nil {
			return
		}
		if frame.Kind == ipc.Input {
			if stream == 0 || frame.Stream != stream || len(frame.Payload) > 64<<10 {
				return
			}
			_ = h.term.input(peer, stream, frame.Payload)
			continue
		}
		var request ipc.Control
		if frame.Kind != ipc.Request || frame.ID == 0 || ipc.Decode(frame.Payload, &request) != nil {
			return
		}
		if request.Op == "sshTool" && request.Name == "gitWrite" {
			if stream != 0 || h.ssh == nil || welcome.Capabilities&ipc.SSHGitWriteV1 == 0 {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), gitWriteTimeout)
			defer cancel()
			stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
			defer stop()
			_ = ipc.ServeRemoteGitWrite(ctx, frame, peer.Read, func(frame ipc.Frame) error {
				return peer.SendWait(ctx, frame)
			}, func(ctx context.Context, request ipc.RemoteTool, content io.Reader, prepare ipc.GitWritePrepare) ipc.GitWriteResult {
				reply, err := h.ssh.GitWrite(ctx, request.Directory, *request.GitWrite, content, prepare)
				if err != nil {
					return gitWriteError(ctx, "remote-write", err)
				}
				return reply
			})
			return
		}
		if request.Op == "sshTool" && request.Name == "gitWriteProbe" && welcome.Capabilities&ipc.SSHGitWriteV1 == 0 {
			return
		}
		var operationErr error
		switch request.Op {
		case "sshTool", "remoteTransferStart", "remoteTransferList", "remoteTransferCancel", "remoteTransferRetry", "remoteTransferClear", "sshForwardStart", "sshForwardPause", "sshForwardStop", "sshForwardList":
			if stream != 0 {
				return
			}
			reply := h.remoteTool(request)
			frames, err := ipc.InspectionFrames(frame.ID, reply)
			if err != nil {
				frames = []ipc.Frame{ipc.Marshal(ipc.Response, frame.ID, 0, 0, fail(err))}
			}
			if !peer.SendInspection(frames) {
				return
			}
			continue
		case "sshStatus", "sshAnswer", "sshRetry":
			if h.ssh == nil {
				return
			}
			if request.Op == "sshAnswer" {
				operationErr = h.ssh.SetAnswer(request.Sequence, request.SSHAnswers)
			}
			if request.Op == "sshRetry" {
				h.ssh.Retry(request.Active)
			}
			language := request.Settings.Language
			if language == i18n.System {
				language = i18n.Chinese
			}
			status := h.ssh.StatusFor(language)
			reply := fail(operationErr)
			reply.SSH = &status
			if !peer.Send(ipc.Marshal(ipc.Response, frame.ID, 0, 0, reply)) {
				return
			}
			continue
		case "attach":
			if stream != 0 || request.StreamID == 0 || request.PaneID != h.pane {
				return
			}
			stream = request.StreamID
			operationErr = h.term.attach(peer, stream, !request.LiveOnly)
			if operationErr == nil {
				h.mu.Lock()
				state := h.state
				h.mu.Unlock()
				if state.Exited {
					h.term.mu.Lock()
					peer.Send(ipc.Marshal(ipc.StreamEnd, 0, stream, h.term.sequence+1, state))
					h.term.mu.Unlock()
				}
			}
		case "viewport", "focus", "detach":
			if stream == 0 || request.StreamID != stream {
				return
			}
			switch request.Op {
			case "viewport":
				operationErr = h.term.viewport(peer, stream, request.Grid)
			case "focus":
				operationErr = h.term.focus(peer, stream)
			default:
				h.term.detach(peer, stream)
				stream = 0
			}
		case "clearTerminal", "resetTerminal":
			h.term.output(displaySequence(request.Op))
		case "hostTerminalPalette":
			if request.TerminalPalette == nil || !request.TerminalPalette.Valid() {
				operationErr = ipc.ErrProtocol
			} else {
				setTerminalPalette(h.term, request.TerminalPalette)
			}
		case "hostStop":
			// The reply confirms that the caller owns this PTY host. Cleanup is
			// complete when the process and the private credential are gone.
			peer.Send(ipc.Marshal(ipc.Response, frame.ID, 0, 0, ipc.Result{}))
			go h.term.retire()
			continue
		default:
			operationErr = ipc.ErrProtocol
		}
		if !peer.Send(ipc.Marshal(ipc.Response, frame.ID, 0, 0, fail(operationErr))) {
			return
		}
		if request.Op == "attach" && operationErr == nil {
			h.connectOnce.Do(func() { close(h.connected) })
		}
	}
}

func (h *ptyHost) observe(_ *terminal, events []vt.Event) {
	if len(events) == 0 {
		return
	}
	h.mu.Lock()
	before := h.state
	for _, event := range events {
		switch event.Kind {
		case vt.EventCommandInput:
			if h.prefillBash {
				h.prefillBash = false
				h.term.mu.Lock()
				if !h.term.stopped {
					select {
					case h.term.inputQueue <- []byte("\x1b[99~"):
					default:
					}
				}
				h.term.mu.Unlock()
			}
		case vt.EventDirectory:
			if dir, remote := terminalDirectory(event.Directory); h.ssh != nil && strings.HasPrefix(event.Directory.Path, "/") {
				h.state.CWD, h.state.Remote = event.Directory.Path, true
			} else if remote {
				h.state.Remote = true
			} else if dir != "" {
				h.state.CWD, h.state.Remote = dir, false
			}
		case vt.EventCommandLine:
			h.pendingCommand = recoveryCommandLine(event.CommandLine)
		case vt.EventCommandStart:
			h.state.Command = h.pendingCommand
		case vt.EventCommandEnd:
			h.state.Command = ""
			h.pendingCommand = ""
		}
	}
	changed := before != h.state
	h.mu.Unlock()
	if changed {
		h.persistStatus()
	}
}

func displaySequence(op string) []byte {
	if op == "resetTerminal" {
		return []byte("\x1bc")
	}
	return []byte("\x1b[2J\x1b[H")
}

func callHost(ctx context.Context, c interface {
	Call(context.Context, ipc.Control, *ipc.Result) error
}, op string) error {
	return c.Call(ctx, ipc.Control{Op: op}, nil)
}
