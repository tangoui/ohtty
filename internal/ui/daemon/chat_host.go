package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agent/acp"
	"github.com/tangoui/ohtty/internal/core/agent/claude"
	"github.com/tangoui/ohtty/internal/core/agent/codex"
	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/envscrub"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

type chatHostConfig struct {
	Key                             model.ConversationKey
	WriterLock                      string
	ConversationID, Instance, Token string
	Generation                      uint64
	Start                           agent.StartRequest
}

type chatHost struct {
	config     chatHostConfig
	run        agent.Run
	journal    *store.ChatJournal
	mu         sync.Mutex
	actuate    sync.Mutex
	cursor     uint64
	pending    map[string]agent.ChatEvent
	deliveries map[string]error
	nativeID   string
	processKey string
	stop       context.CancelFunc
	working    bool
	failure    string
}

func newChatHost(config chatHostConfig, run agent.Run, journal *store.ChatJournal) *chatHost {
	return &chatHost{config: config, run: run, journal: journal, pending: make(map[string]agent.ChatEvent),
		deliveries: make(map[string]error), nativeID: config.Start.ResumeExact, processKey: processKey(run.PID())}
}

func chatAdapter(id agent.ID) agent.Adapter {
	switch agent.SessionProvider(id) {
	case "claude":
		return claude.Adapter{}
	case "codex":
		return codex.Adapter{}
	case "opencode", "qwen-code", "kimi", "copilot", "goose":
		return acp.Adapter{}
	default:
		return nil
	}
}

const conversationLockErrorPrefix = "conversation-lock:"
const conversationLockErrorKey = "backend.conversationLockHeld"

func (h *chatHost) record(event agent.ChatEvent) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	cursor, err := h.journal.Append(h.config.ConversationID, []agent.ChatEvent{event})
	if err != nil {
		h.failure = err.Error()
		return err
	}
	h.cursor = cursor
	switch event.Kind {
	case "session":
		h.nativeID = event.Text
	case "question", "approval":
		h.pending[event.Request] = event
	case "working":
		h.working = true
	case "done", "error":
		h.working = false
		clear(h.pending)
	case "answered":
		delete(h.pending, event.Request)
	}
	return nil
}

func (h *chatHost) snapshot() ipc.ChatHostSnapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	pending := make([]agent.ChatEvent, 0, len(h.pending))
	for _, event := range h.pending {
		pending = append(pending, event)
	}
	slices.SortFunc(pending, func(a, b agent.ChatEvent) int { return strings.Compare(a.Request, b.Request) })
	shared, connectsToShared := h.run.(interface{ UsesSharedServer() bool })
	bypass, canBypass := h.run.(interface{ BypassReady() bool })
	return ipc.ChatHostSnapshot{Instance: h.config.Instance, Generation: h.config.Generation,
		PID: h.run.PID(), HostPID: os.Getpid(), NativeID: h.nativeID, Cursor: h.cursor,
		Pending: pending, Working: h.working, Failure: h.failure, ProcessKey: h.processKey,
		Composer: h.composerState(), SharedServer: connectsToShared && shared.UsesSharedServer(),
		ClaudeBypassReady: canBypass && bypass.BypassReady()}
}

func (h *chatHost) send(ctx context.Context, request ipc.ChatRequest) error {
	h.actuate.Lock()
	defer h.actuate.Unlock()
	if request.ClientID == "" || len(request.ClientID) > 150 || len(request.Text) > 64<<10 || strings.TrimSpace(request.Text) == "" && len(request.Images) == 0 {
		return errors.New("invalid chat message")
	}
	if request.Generation != h.config.Generation {
		return errors.New("chat ownership changed")
	}
	if outcome, duplicate := h.deliveries[request.ClientID]; duplicate {
		return outcome
	}
	if h.snapshot().Working {
		return errors.New("wait for the current turn")
	}
	if err := h.prepareComposer(ctx, &request); err != nil {
		h.deliveries[request.ClientID] = err
		return err
	}
	if err := h.record(agent.ChatEvent{ID: "draft:" + request.ClientID, Kind: "user-pending", Role: "user", Text: request.Text}); err != nil {
		return err
	}
	h.mu.Lock()
	h.working = true
	h.mu.Unlock()
	err := h.run.Send(ctx, agent.Prompt{ClientID: request.ClientID, Text: request.Text, Model: request.Model, Effort: request.Effort, Images: request.Images, Composer: request.Composer})
	h.deliveries[request.ClientID] = err
	if err != nil {
		h.mu.Lock()
		h.working = false
		h.mu.Unlock()
		_ = h.record(agent.ChatEvent{ID: "delivery:" + request.ClientID, Kind: "delivery-unknown", Text: request.Text})
		return err
	}
	text := request.Text
	if request.Context != "" {
		if text == request.Context {
			text = ""
		} else {
			text = strings.TrimSuffix(text, "\n\n"+request.Context)
		}
	}
	return h.record(agent.ChatEvent{ID: "delivery:" + request.ClientID, Kind: "user", Role: "user", Text: text, Context: request.Context})
}

func (h *chatHost) answer(ctx context.Context, request ipc.ChatRequest) error {
	h.actuate.Lock()
	defer h.actuate.Unlock()
	if request.Generation != h.config.Generation {
		return errors.New("chat ownership changed")
	}
	h.mu.Lock()
	event, known := h.pending[request.RequestID]
	h.mu.Unlock()
	if !known {
		return errors.New("request is no longer pending")
	}
	if event.Kind == "approval" && !slices.Contains(event.Choices, request.Decision) {
		return errors.New("this decision is unavailable")
	}
	if err := h.run.Resolve(ctx, agent.Decision{Request: request.RequestID, Choice: request.Decision, Answers: request.Answers}); err != nil {
		return err
	}
	return h.record(agent.ChatEvent{ID: rand.Text(), Kind: "answered", Request: request.RequestID})
}

func RunChatHost(args []string, input io.Reader) error {
	if len(args) != 2 || args[1] == "" {
		return ipc.ErrProtocol
	}
	profile, err := ipc.NewProfile(args[0])
	if err != nil {
		return err
	}
	var config chatHostConfig
	if json.NewDecoder(io.LimitReader(input, 4<<20)).Decode(&config) != nil || config.Instance == "" ||
		config.Token == "" || config.ConversationID != args[1] || config.Generation == 0 {
		return ipc.ErrProtocol
	}
	adapter := chatAdapter(config.Start.Instance.AgentID)
	if adapter == nil {
		return ipc.ErrProtocol
	}
	endpoint := ipc.ChatHostProfile(profile, config.ConversationID)
	if err = ipc.Prepare(endpoint); err != nil {
		return err
	}
	unlock, err := lockHost(endpoint)
	if err != nil {
		return err
	}
	defer unlock()
	if config.WriterLock != "" {
		release, err := lockHostFile(config.WriterLock, false)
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
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	run, err := adapter.Open(ctx, config.Start)
	if err != nil {
		return err
	}
	host := newChatHost(config, run, store.NewChatJournal(profile.Root))
	host.stop = cancel
	credential := hostCredentialPath(endpoint)
	if err := writeHostJSON(credential+".state", host.snapshot()); err != nil {
		return err
	}
	if err = writeHostJSON(credential, hostCredential{Pane: config.ConversationID, Instance: config.Instance, Token: config.Token}); err != nil {
		return err
	}
	defer os.Remove(credential)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		var releaseWriter func()
		defer func() {
			if releaseWriter != nil {
				releaseWriter()
			}
		}()
		for event := range run.Events() {
			if event.Kind == "session" && config.WriterLock == "" && config.Key.ProfileID != "" && releaseWriter == nil {
				key := config.Key
				key.NativeID = event.Text
				path, err := chatWriterLock(key)
				if err == nil {
					releaseWriter, err = lockHostFile(path, false)
				}
				if err != nil {
					_ = host.record(agent.ChatEvent{
						ID: conversationLockErrorPrefix + rand.Text(), Kind: "error",
						Text: i18n.T(i18n.Chinese, conversationLockErrorKey),
					})
					cancel()
					continue
				}
			}
			_ = host.record(event)
		}
		_ = host.record(agent.ChatEvent{ID: rand.Text(), Kind: "host-exited"})
		listener.Close()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			break
		}
		go host.serve(conn)
	}
	<-drained
	_ = os.Remove(credential + ".state")
	return nil
}

func (h *chatHost) serve(conn net.Conn) {
	defer conn.Close()
	if _, err := ipc.ServerHandshake(conn, h.config.Instance); err != nil {
		return
	}
	for {
		frame, err := ipc.ReadFrame(conn, ipc.MaxFrame)
		if err != nil {
			return
		}
		var req ipc.Control
		if frame.Kind != ipc.Request || ipc.Decode(frame.Payload, &req) != nil || subtle.ConstantTimeCompare([]byte(req.HostToken), []byte(h.config.Token)) != 1 {
			return
		}
		var result ipc.Result
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		switch req.Op {
		case "snapshot":
			snapshot := h.snapshot()
			if snapshot.Composer != nil && req.Settings.Language != i18n.System {
				snapshot.Composer = new(snapshot.Composer.ForLanguage(req.Settings.Language))
			}
			result.ChatHost = &snapshot
		case "send":
			result = fail(h.send(ctx, req.Chat))
		case "answer":
			result = fail(h.answer(ctx, req.Chat))
		case "interrupt":
			result = fail(h.run.Interrupt(ctx))
		case "release":
			h.actuate.Lock()
			state := h.snapshot()
			if req.Chat.VerifyReleaseIdentity && (req.Chat.Generation != state.Generation || req.Chat.NativeID != state.NativeID) {
				result = fail(i18n.NewError("backend.originalHostChatIDChanged"))
			} else if state.Working || len(state.Pending) > 0 {
				result = fail(errors.New("chat still has active work"))
			} else {
				result = fail(h.run.Release(ctx))
			}
			h.actuate.Unlock()
		case "stop":
			if h.stop != nil {
				defer h.stop()
			}
		case "fork":
			h.actuate.Lock()
			snapshot := h.snapshot()
			id, err := "", errors.New("wait for the current turn before forking")
			if !snapshot.Working && len(snapshot.Pending) == 0 && req.Chat.Generation == h.config.Generation {
				id, err = h.run.Fork(ctx)
			}
			h.actuate.Unlock()
			if err != nil {
				result = fail(err)
			} else {
				result.ChatHost = &ipc.ChatHostSnapshot{NativeID: id}
			}
		default:
			result = fail(ipc.ErrProtocol)
		}
		cancel()
		if ipc.WriteFrame(conn, ipc.Marshal(ipc.Response, frame.ID, 0, 0, result)) != nil {
			return
		}
		if req.Op == "stop" {
			return
		}
	}
}

func callChatHost(ctx context.Context, profile ipc.Profile, id, instance string, request ipc.Control) (ipc.Result, error) {
	endpoint := ipc.ChatHostProfile(profile, id)
	var credential hostCredential
	if err := readHostJSON(hostCredentialPath(endpoint), &credential); err != nil {
		return ipc.Result{}, err
	}
	if credential.Pane != id || credential.Instance != instance || credential.Token == "" {
		return ipc.Result{}, ipc.ErrProtocol
	}
	remote, err := client.Dial(ctx, endpoint)
	if err != nil {
		return ipc.Result{}, err
	}
	defer remote.Close()
	if remote.Welcome.Instance != instance {
		return ipc.Result{}, ipc.ErrProtocol
	}
	request.HostToken = credential.Token
	var result ipc.Result
	err = remote.Call(ctx, request, &result)
	return result, err
}

const ChatHostAuthRequiredExit = 3

func launchChatHost(profile ipc.Profile, config chatHostConfig, language i18n.Language) (ipc.ChatHostSnapshot, error) {
	executable, err := os.Executable()
	if err != nil {
		return ipc.ChatHostSnapshot{}, err
	}
	data, err := json.Marshal(config)
	if err != nil {
		return ipc.ChatHostSnapshot{}, err
	}
	command := exec.Command(executable, "chat-host", profile.Root, config.ConversationID)
	command.Env = envscrub.Environ()
	command.Stdin = bytes.NewReader(data)
	var diagnostic bytes.Buffer
	command.Stderr = &diagnostic
	detachHost(command)
	if err := command.Start(); err != nil {
		return ipc.ChatHostSnapshot{}, err
	}
	stopped := make(chan error, 1)
	go func() { stopped <- command.Wait() }()
	timeout := 12 * time.Second
	if acp.Supports(config.Start.Instance.AgentID) {
		timeout = acp.HandshakeTimeout + 5*time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ticker := time.NewTicker(30 * time.Millisecond)
	defer ticker.Stop()
	for {
		value, err := callChatHost(ctx, profile, config.ConversationID, config.Instance, ipc.Control{
			Op: "snapshot", Settings: model.Settings{Language: language},
		})
		if err == nil && value.ChatHost != nil {
			return *value.ChatHost, nil
		}
		select {
		case err := <-stopped:
			var exited *exec.ExitError
			if errors.As(err, &exited) && exited.ExitCode() == ChatHostAuthRequiredExit {
				return ipc.ChatHostSnapshot{}, acp.ErrAuthenticationRequired
			}
			if detail := strings.TrimSpace(diagnostic.String()); detail != "" {
				return ipc.ChatHostSnapshot{}, errors.New(detail)
			}
			return ipc.ChatHostSnapshot{}, i18n.NewError("backend.chatProcessExitedAtStart")
		case <-ctx.Done():
			_ = command.Process.Kill()
			return ipc.ChatHostSnapshot{}, ctx.Err()
		case <-ticker.C:
		}
	}
}
