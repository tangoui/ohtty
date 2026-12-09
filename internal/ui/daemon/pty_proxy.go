package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/envscrub"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

const hostDisconnected = -1024

type remoteHost struct {
	client   *client.Client
	stream   *client.Stream
	endpoint ipc.Profile
	done     chan struct{}
	finish   sync.Once
	code     int
	identity ipc.ProcessIdentity
}

func launchPTYHost(profile ipc.Profile, pane, name string, config hostConfig) (*terminal, ipc.HostState, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, ipc.HostState{}, err
	}
	data, err := json.Marshal(config)
	if err != nil {
		return nil, ipc.HostState{}, err
	}
	cmd := exec.Command(executable, hostArguments(profile, pane, name)...)
	cmd.Env = envscrub.Environ()
	cmd.Stdin = bytes.NewReader(data)
	detachHost(cmd)
	if err := cmd.Start(); err != nil {
		return nil, ipc.HostState{}, err
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		term, state, err := attachPTYHostMode(ctx, profile, config.Session, pane, true)
		if err == nil && state.Instance == config.Instance {
			return term, state, nil
		}
		if term != nil {
			term.host.disconnect()
		}
		select {
		case <-exited:
			return nil, ipc.HostState{}, errors.New("PTY host exited during startup")
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			return nil, ipc.HostState{}, errors.New("PTY host did not become ready")
		case <-tick.C:
		}
	}
}

func attachPTYHost(ctx context.Context, profile ipc.Profile, session, pane string) (*terminal, ipc.HostState, error) {
	return attachPTYHostMode(ctx, profile, session, pane, false)
}

func attachPTYHostMode(ctx context.Context, profile ipc.Profile, session, pane string, fresh bool) (*terminal, ipc.HostState, error) {
	endpoint := ipc.HostProfile(profile, pane)
	var credential hostCredential
	if err := readHostJSON(hostCredentialPath(endpoint), &credential); err != nil {
		return nil, ipc.HostState{}, err
	}
	if credential.Session != session || credential.Pane != pane || credential.Token == "" {
		return nil, ipc.HostState{}, ipc.ErrProtocol
	}
	remote, err := client.Dial(ctx, endpoint)
	if err != nil {
		return nil, ipc.HostState{}, err
	}
	owned := false
	defer func() {
		if !owned {
			remote.Close()
		}
	}()
	var result ipc.Result
	err = remote.Call(ctx, ipc.Control{Op: "hostAuth", SessionID: session, PaneID: pane, HostToken: credential.Token}, &result)
	if err != nil {
		return nil, ipc.HostState{}, err
	}
	if result.Host == nil || result.Host.Instance != credential.Instance || remote.Welcome.Instance != credential.Instance {
		return nil, ipc.HostState{}, ipc.ErrProtocol
	}
	stream, err := remote.Attach(ctx, pane, false)
	if err != nil {
		return nil, ipc.HostState{}, err
	}
	first, err := stream.Next(ctx)
	var start ipc.Start
	if err != nil || ipc.Decode(first.Payload, &start) != nil {
		return nil, ipc.HostState{}, ipc.ErrProtocol
	}
	var replay []byte
	if start.Replay {
		for {
			frame, err := stream.Next(ctx)
			if err != nil {
				return nil, ipc.HostState{}, err
			}
			if frame.Kind == ipc.ReplayEnd {
				break
			}
			if len(replay)+len(frame.Payload) > ipc.MaxReplay {
				return nil, ipc.HostState{}, ipc.ErrProtocol
			}
			replay = append(replay, frame.Payload...)
		}
	}
	identity, _ := ipc.LookupProcess(result.Host.HostPID)
	host := &remoteHost{client: remote, stream: stream, endpoint: endpoint, done: make(chan struct{}), identity: identity}
	term := newTerminal(host, nil)
	term.host, term.grid, term.sequence = host, start.Grid, first.Sequence
	term.ssh = result.Host.Remote && result.Host.PID == 0
	term.sessionID, term.paneID, term.instance, term.cwd = session, pane, credential.Instance, result.Host.CWD
	if start.Replay {
		emulator := restoreVT(historyFrame{Grid: start.Grid, Data: replay}, term.vtOptions())
		if emulator == nil {
			host.disconnect()
			return nil, ipc.HostState{}, ipc.ErrProtocol
		}
		term.emulator = emulator
		term.aiTerminal = aiTerminalState{}
	} else {
		term.emulator.Resize(start.Grid.Cols, start.Grid.Rows)
	}
	// Only a host just started for this pane can seed a prompt from its
	// live attach state. A recovered pane waits for a new prompt event.
	term.aiTerminal.idle = fresh && start.CleanPrompt
	owned = true
	return term, *result.Host, nil
}

func (h *remoteHost) Read([]byte) (int, error)       { return 0, io.EOF }
func (h *remoteHost) Write(data []byte) (int, error) { return h.stream.Write(data) }
func (h *remoteHost) Wait() (int, error)             { <-h.done; return h.code, nil }
func (h *remoteHost) Close() error                   { h.disconnect(); return nil }
func (h *remoteHost) Signal(_ os.Signal) error       { h.stop(); return nil }

func (h *remoteHost) Resize(cols, rows, width, height int) error {
	if err := h.stream.Resize(ipc.Grid{Cols: cols, Rows: rows, Width: width, Height: height}); err != nil {
		return err
	}
	return h.stream.Focus()
}

func (h *remoteHost) disconnect() {
	h.client.Close()
	h.end(hostDisconnected)
}

func (h *remoteHost) end(code int) {
	h.finish.Do(func() { h.code = code; close(h.done) })
}

func (h *remoteHost) stop() {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	_ = callHost(ctx, h.client, "hostStop")
	defer cancel()
	h.disconnect()
	for ctx.Err() == nil {
		release, err := lockHost(h.endpoint)
		if err == nil {
			release()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (t *terminal) runHosted(finished func(int)) {
	code := hostDisconnected
	for {
		frame, err := t.host.stream.Next(context.Background())
		if err != nil {
			break
		}
		switch frame.Kind {
		case ipc.Output:
			t.output(frame.Payload)
		case ipc.GridResize:
			var grid ipc.Grid
			if ipc.Decode(frame.Payload, &grid) == nil {
				t.mu.Lock()
				t.grid = grid
				t.emulator.Resize(grid.Cols, grid.Rows)
				t.emulator.SetPixelSize(grid.Width, grid.Height)
				t.broadcast(ipc.GridResize, frame.Payload)
				t.mu.Unlock()
			}
		case ipc.StreamEnd:
			var state ipc.HostState
			if ipc.Decode(frame.Payload, &state) == nil && state.Exited {
				code = state.ExitCode
			}
		}
		if frame.Kind == ipc.StreamEnd {
			break
		}
	}
	t.host.end(code)
	t.host.client.Close()
	t.mu.Lock()
	t.stopLocked()
	t.mu.Unlock()
	finished(code)
}
