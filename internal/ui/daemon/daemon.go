package daemon

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/agenthook"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/tango/sys/pty"
)

type Process interface {
	io.ReadWriteCloser
	Resize(int, int, int, int) error
	Wait() (int, error)
	Signal(os.Signal) error
}

type Daemon struct {
	gitUndo           *gitUndoStore
	permissions       PermissionHandlers
	inventory         *inventoryCache
	inventoryHost     func(context.Context, bool, loginPathRecord) (agent.Host, loginPathRecord, error)
	inventoryProbe    func(context.Context, agent.Host, agent.ID) (agent.Inventory, error)
	inventoryVersion  func(context.Context, agent.Instance) (string, bool)
	ftpFiles          map[string]*ftpWorkspace
	toolPreviews      map[string]toolPreview
	planLocalTool     func(agent.ToolRequest) (agent.ToolPlan, error)
	mu                sync.Mutex
	state             model.State
	store             *store.Store
	start             func(pty.Options) (Process, error)
	terminals         map[string]*terminal
	conns             map[net.Conn]struct{}
	peers             map[*ipc.Peer]uint64
	chatJournal       *store.ChatJournal
	listener          net.Listener
	instance          string
	version           string
	eventSeq          atomic.Uint64
	stopOnce          sync.Once
	stopping, done    chan struct{}
	changes           chan struct{}
	stopErr           error
	attentionWatchers map[*ipc.Peer]uint64
	attentionFocus    map[streamKey]string
	deliveryWake      chan struct{}
	externalNotices   []model.AttentionEvent
	externalHooks     hookDedup
	inspectSlots      chan struct{}
	fileSaveMu        sync.Mutex
	filesAI           filesAITurnState
	gitWatchers       map[*ipc.Peer]struct{}
	gitVersions       map[string]uint64
	hosted            bool
	profile           ipc.Profile
	aiPeers           map[*ipc.Peer]aiPrincipal
	aiDisabled        chan struct{}
	aiWrite           aiWriteState
	fixtureRunner     ipc.ProcessIdentity
}

func Open(db *store.Store, start func(pty.Options) (Process, error)) (*Daemon, error) {
	d, err := openDaemon(db, start, ipc.Profile{})
	if err == nil {
		d.requestInventory("local", inventoryJob{again: true})
	}
	return d, err
}

func OpenHosted(db *store.Store, profile ipc.Profile) (*Daemon, error) {
	d, err := openDaemon(db, nil, profile)
	if err != nil {
		return nil, err
	}
	if policy, err := loadPolicy(profile); err == nil && policy.Epoch > d.state.Settings.HistoryEpoch {
		d.state.Settings.DisableHistory, d.state.Settings.HistoryEpoch = policy.Disabled, policy.Epoch
		if err := d.store.Save(d.state); err != nil {
			d.inventory.close()
			return nil, err
		}
	}
	if err := savePolicy(profile, d.state.Settings, d.state.Settings.DisableHistory); err != nil {
		d.inventory.close()
		return nil, err
	}
	d.reconcileChatHandoffs()
	d.recoverTerminals()
	d.startupInventories()
	go d.chatAttentionLoop()
	agenthook.DrainPending(profile, func(request ipc.Control) {
		_ = d.receiveHook(request.SessionID, request.PaneID, request.Hook)
	})
	return d, nil
}

func openDaemon(db *store.Store, start func(pty.Options) (Process, error), profile ipc.Profile) (*Daemon, error) {
	load := db.Load
	if profile.Root != "" {
		load = db.LoadForRecovery
	}
	state, err := load()
	if err != nil {
		return nil, err
	}
	changed := false
	for key, event := range state.Attention.Latest {
		if event.Test || event.Key != "" && event.Reason == model.Approval {
			changed = state.Attention.Forget(key) || changed
		}
	}
	if changed {
		state.Attention.Revision++
		if err := db.Save(state); err != nil {
			return nil, err
		}
	}
	if start == nil {
		start = func(o pty.Options) (Process, error) { return startPTY(o) }
	}
	d := &Daemon{
		gitUndo:   newGitUndoStore(db.Directory(), time.Now),
		inventory: newInventoryCache(db.Directory()), inventoryHost: localInventoryHost, inventoryProbe: agent.Probe, inventoryVersion: agent.ReadVersion,
		planLocalTool: buildToolPlan,
		state:         state, store: db, start: start, instance: rand.Text(),
		terminals: make(map[string]*terminal), conns: make(map[net.Conn]struct{}), peers: make(map[*ipc.Peer]uint64),
		chatJournal: store.NewChatJournal(db.Directory()),
		stopping:    make(chan struct{}), done: make(chan struct{}), changes: make(chan struct{}, 1),
		attentionWatchers: make(map[*ipc.Peer]uint64), attentionFocus: make(map[streamKey]string), deliveryWake: make(chan struct{}, 1),
		inspectSlots: make(chan struct{}, 4),
		gitWatchers:  make(map[*ipc.Peer]struct{}), gitVersions: make(map[string]uint64),
		hosted: profile.Root != "", profile: profile,
		aiPeers: make(map[*ipc.Peer]aiPrincipal), aiDisabled: make(chan struct{}),
	}
	d.aiWrite.audit.clean(db.Directory(), time.Now())
	d.initFilesAI()
	return d, nil
}

func (d *Daemon) Done() <-chan struct{}    { return d.done }
func (d *Daemon) Changes() <-chan struct{} { return d.changes }

func (d *Daemon) SetSettings(settings model.Settings) error {
	result := d.mutate(ipc.Control{Op: "settings", Settings: settings})
	if result.Error != "" {
		return errors.New(result.Error)
	}
	return nil
}

func (d *Daemon) State() model.State {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state.Clone()
}

func (d *Daemon) Serve(listener net.Listener) error {
	defer listener.Close()
	d.mu.Lock()
	select {
	case <-d.stopping:
		d.mu.Unlock()
		return net.ErrClosed
	default:
	}
	d.listener = listener
	d.mu.Unlock()
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		d.mu.Lock()
		select {
		case <-d.stopping:
			conn.Close()
			d.mu.Unlock()
			return net.ErrClosed
		default:
		}
		if len(d.conns) >= 32 {
			conn.Close()
			d.mu.Unlock()
			continue
		}
		d.conns[conn] = struct{}{}
		d.mu.Unlock()
		peer := ipc.CapturePeerProcess(conn)
		go d.handle(conn, peer)
	}
}

func (d *Daemon) handle(conn net.Conn, identity ipc.PeerProcess) {
	defer func() {
		conn.Close()
		d.mu.Lock()
		delete(d.conns, conn)
		d.mu.Unlock()
	}()
	welcome, err := ipc.ServerHandshake(conn, d.instance)
	if err != nil {
		return
	}
	if welcome.AI != nil {
		if welcome.Capabilities&ipc.AIControlV1 != 0 {
			d.serveAI(conn, *welcome.AI)
		}
		return
	}
	p := ipc.NewPeer(conn)
	writes := gitWritePeer{daemon: d, peer: p, active: make(map[uint64]*gitWriteOperation)}
	defer writes.close()
	role := d.peerDesktopRole(identity)
	desktopAI := welcome.Capabilities&ipc.AIControlV1 != 0 && role == desktopWindow
	streams := make(map[uint64]*terminal)
	if role == desktopWindow || role == desktopDaemon {
		d.mu.Lock()
		d.peers[p] = welcome.Capabilities
		d.mu.Unlock()
	}
	defer func() {
		p.Close()
		d.mu.Lock()
		delete(d.peers, p)
		delete(d.gitWatchers, p)
		d.unwatchAttention(p)
		d.mu.Unlock()
		for id, t := range streams {
			t.detach(p, id)
		}
	}()
	read := p.Read
	if welcome.Capabilities&ipc.FileDocumentV1 != 0 && (role == desktopWindow || role == desktopDaemon) {
		read = p.ReadFileRequest
	}
	for {
		f, err := read()
		if err != nil {
			return
		}
		if role != desktopUnknown {
			if _, ok := identity.Current(); !ok {
				return
			}
		}
		switch f.Kind {
		case ipc.Request, ipc.FileSaveRequest:
			if f.ID == 0 {
				return
			}
			var request ipc.Control
			if ipc.Decode(f.Payload, &request) != nil {
				return
			}
			if (f.Kind == ipc.FileSaveRequest) != (request.Op == "saveDocument") {
				return
			}
			if !role.allows(request.Op) {
				if !p.Send(ipc.Marshal(ipc.Response, f.ID, 0, 0, fail(ipc.ErrProtocol))) {
					return
				}
				continue
			}
			if role == desktopMigration && request.Op == "list" {
				if !p.Send(ipc.Marshal(ipc.Response, f.ID, 0, 0, ipc.Result{})) {
					return
				}
				continue
			}
			if role == desktopNotify && request.Op == "notifyExternalEvent" {
				if process, ok := identity.Current(); ok {
					request = d.notifyFromPane(process.PID, request)
				}
			}
			if role == desktopHostNotify && !d.authenticatedHostNotify(ipc.ConnectionPID(conn), request) {
				if !p.Send(ipc.Marshal(ipc.Response, f.ID, 0, 0, fail(ipc.ErrProtocol))) {
					return
				}
				continue
			}
			if (request.Op == "aiSetEnabled" || request.Op == "aiConnections" || request.Op == "aiWorkspace" ||
				request.Op == "aiAdmin" || request.Op == "aiPolicy" || request.Op == "aiInspectionTab") &&
				(!desktopAI || request.Op == "aiPolicy" || request.Op == "aiInspectionTab") {
				if !p.Send(ipc.Marshal(ipc.Response, f.ID, 0, 0, fail(ipc.ErrProtocol))) {
					return
				}
				continue
			}
			if request.Op == "shutdown" || request.Op == "shutdownAll" {
				if !p.Send(ipc.Marshal(ipc.Response, f.ID, 0, 0, ipc.Result{})) {
					return
				}
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
					defer cancel()
					if request.Op == "shutdownAll" {
						_ = d.ShutdownAll(ctx)
					} else {
						_ = d.Shutdown(ctx)
					}
				}()
				continue
			}
			if request.Op == "gitMessageStatus" || request.Op == "gitMessageStart" || request.Op == "gitMessageCancel" {
				if welcome.Capabilities&ipc.GitWriteV1 == 0 || len(streams) != 0 || f.Sequence != 0 {
					writes.reply(f.ID, fail(ipc.ErrProtocol))
				} else if request.Op == "gitMessageCancel" && f.Stream != 0 {
					writes.cancel(f.Stream)
					writes.reply(f.ID, ipc.Result{})
				} else if request.Op != "gitMessageCancel" && f.Stream == 0 {
					writes.beginGitMessage(f.ID, request)
				} else {
					writes.reply(f.ID, fail(ipc.ErrProtocol))
				}
				continue
			}
			if request.Op == "gitWrite" || request.Op == "gitWriteCancel" {
				if welcome.Capabilities&ipc.GitWriteV1 == 0 || len(streams) != 0 || f.Sequence != 0 {
					writes.reply(f.ID, fail(ipc.ErrProtocol))
				} else if request.Op == "gitWrite" && f.Stream == 0 {
					writes.begin(f.ID, request)
				} else if request.Op == "gitWriteCancel" && f.Stream != 0 {
					writes.cancel(f.Stream)
					writes.reply(f.ID, ipc.Result{})
				} else {
					writes.reply(f.ID, fail(ipc.ErrProtocol))
				}
				continue
			}
			if capability := ipc.InspectionCapability(request.Op); capability != 0 {
				if capability == ipc.WorkspaceSearchV1 && welcome.Capabilities&capability != 0 && len(streams) == 0 {
					d.serveWorkspaceSearch(p, f.ID, request, welcome.Capabilities)
					return
				}
				res := fail(ipc.ErrProtocol)
				documentOptions := request.Inspect.TrackDocument || request.Inspect.DocumentCreate ||
					request.Inspect.DocumentIdentity != "" || len(request.Inspect.DocumentCandidate) != 0
				const documentTabs = ipc.GitV1 | ipc.FilesWorkbenchV1 | ipc.FileDocumentV1 | ipc.FilesWorkbenchTabsV1
				if welcome.Capabilities&capability != 0 && len(streams) == 0 &&
					(!documentOptions || welcome.Capabilities&documentTabs == documentTabs) {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					if request.Op == "discoverGit" {
						res = d.inspectWithProgress(ctx, request, func(entry ipc.GitRepositoryEntry) {
							p.Send(ipc.Marshal(ipc.GitDiscoveryProgress, f.ID, 0, 0, entry))
						}, nil)
					} else {
						res = d.inspect(ctx, request)
					}
					cancel()
				}
				if res.Inspect != nil && welcome.Capabilities&ipc.GitWriteV1 == 0 {
					res.Inspect.GitWriteMode = ""
				}
				if res.Inspect != nil && res.Inspect.Status != nil {
					stripUnsupportedFilesAI(res.Inspect.Status, welcome.Capabilities)
				}
				frames, err := ipc.InspectionFrames(f.ID, chatProjection(res, welcome.Capabilities))
				if err != nil {
					frames = []ipc.Frame{ipc.Marshal(ipc.Response, f.ID, 0, 0, fail(err))}
				}
				if !p.SendInspection(frames) {
					return
				}
				continue
			}
			result := chatProjection(d.control(p, streams, welcome.Capabilities, request), welcome.Capabilities)
			if !p.Send(ipc.Marshal(ipc.Response, f.ID, 0, 0, result)) {
				return
			}
		case ipc.GitWriteData:
			if (role != desktopWindow && role != desktopDaemon) || welcome.Capabilities&ipc.GitWriteV1 == 0 || len(streams) != 0 {
				return
			}
			writes.data(f)
		case ipc.Input:
			if role != desktopWindow && role != desktopDaemon {
				return
			}
			t := streams[f.Stream]
			if t == nil || len(f.Payload) > 64<<10 {
				return
			}
			err := d.filesAITerminalInput(t, streamKey{p, f.Stream}, f.Payload)
			if err != nil && !errors.Is(err, io.ErrClosedPipe) {
				return
			}
			if err == nil && !automaticFocusInput(f.Payload) {
				d.acknowledgeTerminalInput(streamKey{p, f.Stream}, t)
			}
		default:
			return
		}
	}
}

func (d *Daemon) control(p *ipc.Peer, streams map[uint64]*terminal, caps uint64, r ipc.Control) ipc.Result {
	if r.Command.Kind == model.ToolOperation {
		return fail(ipc.ErrProtocol)
	}
	if r.Command.Kind == model.AgentTool && caps&ipc.AgentToolsV1 == 0 {
		return fail(ipc.ErrProtocol)
	}
	switch r.Op {
	case "updateProcess":
		return ipc.Result{UpdateProcess: &ipc.UpdateProcess{PID: os.Getpid(), Version: d.version}}
	case "macOSPermissions", "requestMacOSNotifications":
		return d.permissionControl(r.Op)
	case "aiConnections":
		if caps&ipc.AIControlV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return ipc.Result{AIConnections: d.aiConnections()}
	case "aiSetEnabled":
		if caps&ipc.AIControlV1 == 0 || r.AIControl == nil {
			return fail(ipc.ErrProtocol)
		}
		return d.mutate(r)
	case "aiWorkspace", "aiAdmin":
		if caps&ipc.AIControlV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return d.aiDesktopControl(r)
	case "remoteAgentInventory", "remoteToolPreview", "remoteAgentTerminal":
		if caps&ipc.AgentToolsV1 == 0 || caps&ipc.RemoteToolsV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		if r.Op == "remoteAgentInventory" {
			if caps&ipc.AgentInventoryV1 != 0 {
				term, host, _ := d.findRemoteHost(r)
				return d.cachedInventory(r, host, term)
			}
			return d.remoteAgents(r)
		}
		if r.Op == "remoteAgentTerminal" {
			return d.remoteAgentTerminal(r)
		}
		return d.previewRemoteTool(r, "")
	case "codexHookPreview", "codexHookTrust":
		if caps&ipc.AgentToolsV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return d.codexHookControl(r)
	case "setTerminalPalette":
		return d.updateTerminalPalette(r)
	case "sshForwardStart", "sshForwardPause", "sshForwardStop", "sshForwardList":
		return d.sshForwardControl(r)
	case "chatWake":
		if caps&ipc.ChatV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return d.wakeChat(r)
	case "chatComposerSave":
		if caps&ipc.ChatComposerV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return d.saveChatComposer(r.Chat)
	case "chatDraft":
		if caps&ipc.ChatV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return d.saveChatDraft(r.Chat)
	case "terminalFork":
		if caps&ipc.ChatV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return d.forkTerminal(r)
	case "chatFork":
		if caps&ipc.ChatV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return d.forkChat(r)
	case "terminalToChat", "chatToTerminal":
		if caps&ipc.ChatV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		if r.Op == "terminalToChat" {
			return d.terminalToChat(r)
		}
		return d.chatToTerminal(r)
	case "reopenChatTerminal":
		if caps&ipc.ChatV1 == 0 || !d.hosted {
			return fail(ipc.ErrProtocol)
		}
		return d.reopenChatTerminal(r)
	case "sshStatus", "sshAnswer", "sshRetry", "importSSH", "listSSHKnown", "removeSSHKnown", "testSSHHost":
		return d.sshControl(r)
	case "chatCreate":
		if caps&ipc.ChatV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return d.createChat(r)
	case "chatHistory", "chatSend", "chatAnswer", "chatInterrupt":
		if caps&ipc.ChatV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return d.chatOperation(r)
	case "toolPreview", "toolRetryPreview", "toolStart", "toolPath":
		if caps&ipc.AgentToolsV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		if r.Op == "toolPreview" {
			return d.previewTool(r)
		}
		if r.Op == "toolRetryPreview" {
			return d.previewToolRetry(r, caps&ipc.RemoteToolsV1 != 0)
		}
		if r.Op == "toolPath" {
			return d.selectToolPath(r.ToolRequest)
		}
		return d.startTool(r)
	case "agentInventory":
		if caps&ipc.AgentToolsV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		if caps&ipc.AgentInventoryV1 != 0 {
			return d.cachedInventory(r, "local", nil)
		}
		return d.agentInventory(r)
	case "agentDefault":
		if caps&ipc.AgentToolsV1 == 0 || r.TabID != "" && caps&ipc.RemoteToolsV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return d.setAgentDefault(r)
	case "clearHistory":
		return fail(d.clearTerminalHistory())
	case "gitWatch":
		if caps&ipc.GitV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		d.mu.Lock()
		d.gitWatchers[p] = struct{}{}
		p.Send(ipc.Marshal(ipc.GitUpdates, 0, 0, 0, d.gitVersions))
		d.mu.Unlock()
		return ipc.Result{}
	case "notifyTestEvent":
		if caps&ipc.AttentionV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return fail(d.receiveHookTest(r.SessionID, r.Hook))
	case "notifyEvent":
		if caps&ipc.AttentionV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return fail(d.receiveHook(r.SessionID, r.PaneID, r.Hook))
	case "notifyExternalEvent":
		if caps&ipc.AttentionV1 == 0 || r.SessionID != "" || r.PaneID != "" {
			return fail(ipc.ErrProtocol)
		}
		return fail(d.receiveExternalHook(r.Hook))
	case "attentionSync", "attentionAck", "attentionRead", "attentionReadAll", "attentionClear", "attentionOpen", "attentionFocus":
		if caps&ipc.AttentionV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		return d.attentionControl(p, streams, r)
	case "list":
		state := d.State()
		return chatProjection(ipc.Result{State: &state}, caps)
	case "clearTerminal", "resetTerminal":
		if caps&ipc.TerminalDisplayV1 == 0 {
			return fail(ipc.ErrProtocol)
		}
		d.mu.Lock()
		term := d.terminals[r.PaneID]
		pane := d.state.Session(r.SessionID).Pane(r.PaneID)
		d.mu.Unlock()
		if term == nil || pane == nil {
			return fail(errors.New("terminal is unavailable"))
		}
		if term.host != nil {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			return fail(callHost(ctx, term.host.client, r.Op))
		}
		term.output(displaySequence(r.Op))
		return ipc.Result{}
	case "attach":
		d.mu.Lock()
		t := d.terminals[r.PaneID]
		d.mu.Unlock()
		if t == nil {
			return ipc.Result{Code: "terminal-unavailable", Error: "terminal is unavailable"}
		}
		if r.StreamID == 0 || streams[r.StreamID] != nil {
			return fail(ipc.ErrProtocol)
		}
		if err := t.attach(p, r.StreamID, !r.LiveOnly && caps&ipc.ReplayV1 != 0); err != nil {
			return fail(err)
		}
		streams[r.StreamID] = t
		return ipc.Result{}
	case "detach", "viewport", "focus":
		t := streams[r.StreamID]
		if t == nil {
			return fail(errors.New("terminal stream is closed"))
		}
		switch r.Op {
		case "detach":
			_ = d.setAttentionFocus(streamKey{p, r.StreamID}, t, false, false)
			t.detach(p, r.StreamID)
			delete(streams, r.StreamID)
		case "viewport":
			return fail(t.viewport(p, r.StreamID, r.Grid))
		case "focus":
			return fail(t.focus(p, r.StreamID))
		}
		return ipc.Result{}
	default:
		return chatProjection(d.mutateForPeer(r, "", caps&ipc.ChatV1 == 0), caps)
	}
}

// SetVersion is called before Serve starts accepting connections.
func (d *Daemon) SetVersion(version string) { d.version = version }

func fail(err error) ipc.Result {
	if err == nil {
		return ipc.Result{}
	}
	message := i18n.Versions(err)
	return ipc.Result{Error: message.Original, ErrorEnglish: message.English}
}

func (d *Daemon) mutate(r ipc.Control) ipc.Result {
	return d.mutateInDirectory(r, "")
}

func (d *Daemon) mutateInDirectory(r ipc.Control, directory string) ipc.Result {
	return d.mutateForPeer(r, directory, false)
}

func (d *Daemon) mutateForPeer(r ipc.Control, directory string, legacy bool) ipc.Result {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.mutateLocked(r, directory, legacy)
}

func (d *Daemon) mutateLocked(r ipc.Control, directory string, legacy bool) ipc.Result {
	select {
	case <-d.stopping:
		return fail(net.ErrClosed)
	default:
	}
	if r.Revision != nil && *r.Revision != d.state.Revision {
		return ipc.Result{Code: "stale", Error: "refresh the session list and try again"}
	}
	next := d.state.Clone()
	session := next.Session(r.SessionID)
	if legacy {
		if err := protectHiddenChat(session, r); err != nil {
			return fail(err)
		}
	}
	var added, removed *terminal
	var closing, duplicated []*terminal
	var closedPaneIDs []string
	var closedChats []model.Conversation
	result := ipc.Result{SessionID: r.SessionID, PaneID: r.PaneID, TabID: r.TabID}
	var err error
	switch r.Op {
	case "saveSSHHost":
		err = d.saveSSHHost(&next, r)
	case "saveSSHHostAppearance":
		host := next.SSHHost(r.SSHHost.ID)
		if host == nil {
			return fail(i18n.NewError("request.hostNotFound"))
		}
		host.Color, host.Production, host.TerminalScheme = r.SSHHost.Color, r.SSHHost.Production, r.SSHHost.TerminalScheme
		err = d.saveSSHHost(&next, ipc.Control{SSHHost: *host})
	case "saveSSHImport":
		if len(r.SSHImport) == 0 || len(r.SSHImport) > 200 {
			return fail(i18n.NewError("request.invalidSSHImport"))
		}
		next.SSHHosts = append(next.SSHHosts, r.SSHImport...)
		err = next.Validate()
	case "deleteSSHHost":
		position := slices.IndexFunc(next.SSHHosts, func(h model.SSHHost) bool { return h.ID == r.Name })
		if position < 0 {
			return fail(i18n.NewError("request.hostNotFound"))
		}
		next.SSHHosts = slices.Delete(next.SSHHosts, position, position+1)
		if err := next.Validate(); err != nil {
			return fail(i18n.NewError("request.hostInUse"))
		}
	case "createSSHTab":
		if session == nil {
			if r.SessionID != "" {
				return fail(i18n.NewError("request.sessionNotFound"))
			}
			host := next.SSHHost(r.Name)
			if host == nil {
				return fail(i18n.NewError("request.hostNotFound"))
			}
			next.Sessions = append(next.Sessions, model.Session{ID: rand.Text(), Name: host.Name, NameMode: "auto", HostID: "local", Dir: d.store.Directory(), GroupID: model.Ungrouped})
			session = &next.Sessions[len(next.Sessions)-1]
		}
		var pane model.Pane
		pane, added, err = d.launchSSH(next, session.ID, r.Name, r.Dir, "", false, r.TerminalPalette)
		if err == nil {
			tab := model.Tab{ID: rand.Text(), Kind: model.SSHTab, HostID: r.Name, Root: &model.Node{PaneID: pane.ID}, Panes: []model.Pane{pane}}
			session.Tabs = append(session.Tabs, tab)
			session.SelectTab(tab.ID)
			result.SessionID, result.TabID, result.PaneID = session.ID, tab.ID, pane.ID
		}
	case "create":
		autoName := strings.TrimSpace(r.Name) == ""
		if autoName {
			r.Name = model.DefaultSessionName(r.Dir, r.Command, next.Sessions)
		}
		var entry model.Session
		entry, added, err = d.create(r)
		if err == nil {
			entry.MigrateTabs()
			if r.GroupID != "" {
				if r.GroupID != model.Ungrouped && next.Group(r.GroupID) == nil {
					added.retire()
					return fail(errors.New("group no longer exists"))
				}
				entry.GroupID = r.GroupID
			} else {
				next.AssignProjectGroup(&entry)
			}
			entry.NameMode = "manual"
			if autoName {
				entry.NameMode = "auto"
			}
			next.Settings.Recents = append([]string{entry.Dir}, slices.DeleteFunc(next.Settings.Recents, func(s string) bool { return s == entry.Dir })...)
			next.Settings.Recents = next.Settings.Recents[:min(8, len(next.Settings.Recents))]
			next.Sessions = append(next.Sessions, entry)
			result.SessionID, result.PaneID = entry.ID, entry.Panes[0].ID
			result.TabID = entry.ActiveTab
		}
	case "createTab":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		session.MigrateTabs()
		dir := directory
		if dir == "" {
			dir = session.Dir
			if pane := session.Pane(r.PaneID); pane != nil && !pane.CurrentDirRemote && pane.CurrentDir != "" {
				dir = pane.CurrentDir
			}
		}
		command := r.Command
		if command.Kind == "" {
			command.Kind = model.Shell
		}
		var pane model.Pane
		pane, added, err = d.newPane(session.ID, dir, command, rand.Text(), "", r.TerminalPalette)
		if err == nil {
			tab := model.Tab{ID: rand.Text(), Kind: model.TerminalTab, Root: &model.Node{PaneID: pane.ID}, Panes: []model.Pane{pane}}
			session.Tabs = append(session.Tabs, tab)
			session.SelectTab(tab.ID)
			result.TabID, result.PaneID = tab.ID, pane.ID
		}
	case "duplicateTab":
		if session == nil || session.Tab(r.TabID) == nil {
			return fail(errors.New("tab no longer exists"))
		}
		var tab model.Tab
		tab, duplicated, err = d.duplicateTab(session, session.Tab(r.TabID), r.TerminalPalette)
		if err == nil {
			session.Tabs = append(session.Tabs, tab)
			session.SelectTab(tab.ID)
			result.TabID = tab.ID
			if leaves := tab.Root.Leaves(); len(leaves) > 0 {
				result.PaneID = leaves[0]
			}
		}
	case "transferTab":
		result, err = transferTabs(&next, r)
	case "selectTab", "renameTab", "moveTab":
		if session == nil || session.Tab(r.TabID) == nil {
			return fail(errors.New("tab no longer exists"))
		}
		switch r.Op {
		case "selectTab":
			session.SelectTab(r.TabID)
		case "renameTab":
			name := strings.TrimSpace(r.Name)
			if len(name) > 256 {
				return fail(errors.New("invalid tab name"))
			}
			session.Tab(r.TabID).Name = name
		case "moveTab":
			if len(r.IDs) > 1 && r.IDs[0] == r.TabID {
				err = session.MoveTabs(r.IDs, r.NodeID)
			} else {
				err = session.MoveTab(r.TabID, r.NodeID)
			}
		}
	case "closeTabs":
		if session == nil || len(r.IDs) == 0 {
			return fail(errors.New("tabs no longer exist"))
		}
		for _, id := range r.IDs {
			tab := session.Tab(id)
			if tab == nil {
				return fail(errors.New("tab no longer exists"))
			}
			chat, err := markChatClosed(&next, tab)
			if err != nil {
				return fail(err)
			}
			if chat.ID != "" {
				closedChats = append(closedChats, chat)
			}
			for _, pane := range tab.Panes {
				chat, err := closePaneChat(&next, pane)
				if err != nil {
					return fail(err)
				}
				if chat.ID != "" {
					closedChats = append(closedChats, chat)
				}
				if err := markTerminalFormClosed(&next, pane.ID); err != nil {
					return fail(err)
				}
				closedPaneIDs = append(closedPaneIDs, pane.ID)
				if next.Attention.Forget(pane.ID) {
					next.Attention.Revision++
				}
				if term := d.terminals[pane.ID]; term != nil {
					closing = append(closing, term)
				}
			}
			_, err = session.CloseTab(id)
			if err != nil {
				return fail(err)
			}
		}
		if session.Tab(r.NodeID) != nil {
			session.SelectTab(r.NodeID)
			result.TabID = r.NodeID
		}
		if len(session.Tabs) == 0 {
			if next.Attention.Forget(model.HookTestKey(r.SessionID)) {
				next.Attention.Revision++
			}
			next.Sessions = slices.DeleteFunc(next.Sessions, func(s model.Session) bool { return s.ID == r.SessionID })
		}
	case "createGroup", "renameGroup", "toggleGroup", "deleteGroup", "moveGroup", "moveSession":
		err = amendGroups(&next, r, &result)
	case "renameSession":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		name := strings.TrimSpace(r.Name)
		if name == "" || len(name) > 256 {
			return fail(errors.New("invalid session name"))
		}
		session.Name = name
		session.NameMode = "manual"
	case "resetSessionName":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		command := model.Command{Kind: model.Shell}
		if len(session.Panes) > 0 {
			command = session.Panes[0].Command
		}
		others := slices.DeleteFunc(slices.Clone(next.Sessions), func(s model.Session) bool { return s.ID == session.ID })
		session.Name = model.DefaultSessionName(session.Dir, command, others)
		session.NameMode = "auto"
	case "renamePane":
		if session == nil || session.Pane(r.PaneID) == nil {
			return fail(errors.New("pane no longer exists"))
		}
		name := strings.TrimSpace(r.Name)
		if len(name) > 256 {
			return fail(errors.New("invalid pane name"))
		}
		session.Pane(r.PaneID).Name = name
	case "setSessionDir":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		dir, err := sessionDirectory(r.Dir)
		if err != nil {
			return fail(err)
		}
		session.Dir = dir
	case "closeSession":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		for _, tab := range session.Tabs {
			chat, err := markChatClosed(&next, &tab)
			if err != nil {
				return fail(err)
			}
			if chat.ID != "" {
				closedChats = append(closedChats, chat)
			}
		}
		for _, pane := range session.AllPanes() {
			chat, err := closePaneChat(&next, pane)
			if err != nil {
				return fail(err)
			}
			if chat.ID != "" {
				closedChats = append(closedChats, chat)
			}
			closedPaneIDs = append(closedPaneIDs, pane.ID)
			if next.Attention.Forget(pane.ID) {
				next.Attention.Revision++
			}
			if terminal := d.terminals[pane.ID]; terminal != nil {
				closing = append(closing, terminal)
			}
		}
		if next.Attention.Forget(model.HookTestKey(r.SessionID)) {
			next.Attention.Revision++
		}
		next.Sessions = slices.DeleteFunc(next.Sessions, func(s model.Session) bool { return s.ID == r.SessionID })
		for _, paneID := range closedPaneIDs {
			if err := markTerminalFormClosed(&next, paneID); err != nil {
				return fail(err)
			}
		}
	case "split":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		var pane model.Pane
		if r.TabKind == model.FilesTab || r.TabKind == model.GitTab {
			pane, err = aiInspectionPane(r.TabKind, r.GroupID, directory)
		} else if tab := session.TabForPane(r.PaneID); tab != nil && tab.Kind == model.SSHTab {
			if directory == "" {
				directory = session.Pane(r.PaneID).CurrentDir
			}
			pane, added, err = d.launchSSH(next, session.ID, tab.HostID, directory, "", false, r.TerminalPalette)
		} else {
			if r.TabKind == model.SSHTab {
				return fail(i18n.NewError("request.sshPaneClosed"))
			}
			if directory == "" {
				directory = session.Dir
			}
			command := r.Command
			if command.Kind == "" {
				command.Kind = model.Shell
			}
			pane, added, err = d.newPane(session.ID, directory, command, rand.Text(), "", r.TerminalPalette)
		}
		if err == nil {
			err = session.SplitAt(r.PaneID, rand.Text(), r.Direction, pane, r.Active)
			result.PaneID = pane.ID
			if tab := session.TabForPane(pane.ID); tab != nil {
				result.TabID = tab.ID
			}
		}
	case "aiInspectionTab":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		pane, err := aiInspectionPane(r.TabKind, r.GroupID, directory)
		if err != nil {
			return fail(err)
		}
		kind := r.TabKind
		if kind == model.FilesTab && r.GroupID != "" {
			kind = model.SFTPTab
		}
		tab := model.Tab{ID: rand.Text(), Kind: kind, Directory: pane.CurrentDir, HostID: r.GroupID}
		session.Tabs = append(session.Tabs, tab)
		session.SelectTab(tab.ID)
		result.TabID = tab.ID
	case "closePane":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		if pane := session.Pane(r.PaneID); pane != nil {
			chat, err := closePaneChat(&next, *pane)
			if err != nil {
				return fail(err)
			}
			if chat.ID != "" {
				closedChats = append(closedChats, chat)
			}
		}
		if err := markTerminalFormClosed(&next, r.PaneID); err != nil {
			return fail(err)
		}
		var empty bool
		empty, err = session.ClosePane(r.PaneID)
		if err == nil && session.Tab(r.NodeID) != nil {
			session.SelectTab(r.NodeID)
			result.TabID = r.NodeID
		}
		if err == nil && next.Attention.Forget(r.PaneID) {
			next.Attention.Revision++
		}
		if empty {
			for i := range next.Sessions {
				if next.Sessions[i].ID == r.SessionID {
					next.Sessions = append(next.Sessions[:i], next.Sessions[i+1:]...)
					break
				}
			}
		}
		removed = d.terminals[r.PaneID]
	case "resizeSplit":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		err = session.ResizeSplit(r.NodeID, r.Ratio)
	case "restartPane":
		if session == nil {
			return fail(errors.New("session no longer exists"))
		}
		pane := session.Pane(r.PaneID)
		if pane == nil || pane.Status == model.Running || pane.ChatOpen {
			return fail(errors.New("terminal cannot be restarted"))
		}
		if pane.Command.Kind == model.ToolOperation {
			return fail(i18n.NewError("request.previewToolAgain"))
		}
		interruptedAt := pane.InterruptedAt
		name := pane.Name
		wasInterrupted := pane.Status == model.Interrupted
		dir := session.Dir
		if !pane.CurrentDirRemote {
			if current, dirErr := sessionDirectory(pane.CurrentDir); dirErr == nil {
				dir = current
			}
		}
		if pane.Agent == model.Codex || pane.Command.AgentKind() == model.Codex {
			conversation := next.Conversations[pane.ConversationID]
			if pane.AgentID != "" || conversation.ID != "" || r.Chat.NativeID != "" {
				key, err := terminalConversationIdentity(*pane)
				if err != nil {
					return fail(err)
				}
				cwd := dir
				if pane.AgentDirectory != "" {
					cwd = pane.AgentDirectory
				}
				if conversation.ID != "" {
					if conversation.Owner.Surface != "terminal" || conversation.Owner.Instance != pane.ID {
						return fail(i18n.NewError("request.conversationHeld"))
					}
					key, cwd = conversation.Key, conversation.CWD
				}
				id, recent, err := d.resolveCodexTerminal(*pane, key, cwd, r.Chat.NativeID)
				if err != nil {
					return fail(err)
				}
				if id == "" {
					return ipc.Result{ChatHandoffProblem: codexIdentityProblem, ChatCandidates: recent}
				}
				key.NativeID = id
				if _, err := updateCodexTerminalIdentity(&next, pane, key); err != nil {
					return fail(err)
				}
			}
		}
		if tab := session.TabForPane(r.PaneID); tab != nil && tab.Kind == model.SSHTab {
			*pane, added, err = d.launchSSH(next, session.ID, tab.HostID, pane.CurrentDir, r.PaneID, true, r.TerminalPalette)
		} else if pane.ConversationID != "" {
			*pane, added, err = d.startConversationPane(next, *session, *pane, wasInterrupted && d.hosted)
		} else {
			*pane, added, err = d.startPane(session.ID, dir, pane.Command, r.PaneID, pane.AgentID, session.Name, wasInterrupted && d.hosted, "", r.TerminalPalette)
		}
		pane.Name = name
		if err == nil && wasInterrupted && !d.hosted {
			if !interruptedAt.IsZero() {
				added.emulator.Write([]byte("\x1b[90m             ─── ✕ 中断 " + interruptedAt.Local().Format("01/02 15:04") + " ───\x1b[0m\r\n"))
			}
			added.emulator.Write([]byte("\x1b[90m             ─── ↺ 恢复 " + time.Now().Format("01/02 15:04") + " ───\x1b[0m\r\n\r\n"))
		}
		removed = d.terminals[r.PaneID]
	case "setLanguage":
		next.Settings.Language = i18n.Preference(r.Settings.Language)
	case "settings":
		next.Settings = r.Settings
		if next.Settings.FilesAIMarks == nil {
			next.Settings.FilesAIMarks = d.state.Settings.FilesAIMarks
		}
		next.Settings.AIConfirmSame = d.state.Settings.AIConfirmSame
		next.Settings.AIDenyCross = d.state.Settings.AIDenyCross
		next.Settings.Language = d.state.Settings.Language
		next.Settings.AIControl = d.state.Settings.AIControl
		if next.Settings.NewTabAction == "" {
			next.Settings.NewTabAction = d.state.Settings.NewTabAction
		}
		switch next.Settings.NewTabAction {
		case "", model.NewTabShell, model.NewTabPicker, model.NewTabRepeat:
		default:
			return fail(ipc.ErrProtocol)
		}
		next.Settings.CodexHookConsent = d.state.Settings.CodexHookConsent
		if next.Settings.AgentHookMode == "" {
			next.Settings.AgentHookMode = d.state.Settings.AgentHookMode
		}
		if next.Settings.AgentHookMode != "" && next.Settings.AgentHookMode != model.AgentHooksGlobal && next.Settings.AgentHookMode != model.AgentHooksPerLaunch {
			return fail(ipc.ErrProtocol)
		}
		next.Settings.AgentChoices = d.state.Settings.AgentChoices
		next.Settings.ChatComposers = d.state.Settings.ChatComposers
		next.Settings.AgentPaths = d.state.Settings.AgentPaths
		next.Settings.HistoryEpoch = d.state.Settings.HistoryEpoch
		if d.hosted && r.Settings.DisableHistory != d.state.Settings.DisableHistory {
			next.Settings.HistoryEpoch++
			if err := savePolicy(d.profile, next.Settings, r.Settings.DisableHistory); err != nil {
				return fail(err)
			}
		}
	case "aiSetEnabled":
		next.Settings.AIControl = *r.AIControl
	case "aiPolicy":
		if r.AIAdmin == nil {
			return fail(ipc.ErrProtocol)
		}
		if r.AIAdmin.ConfirmSame != nil {
			next.Settings.AIConfirmSame = *r.AIAdmin.ConfirmSame
		}
		if r.AIAdmin.DenyCross != nil {
			next.Settings.AIDenyCross = *r.AIAdmin.DenyCross
		}
	default:
		return fail(fmt.Errorf("unknown operation %q", r.Op))
	}
	if err == nil {
		if r.RememberAgent && (r.Op == "create" || r.Op == "createTab") {
			if created := next.Session(result.SessionID); created != nil && (r.Command.Kind == model.Shell || r.Command.Kind == model.AgentTool) {
				choice := model.AgentLaunchChoice{AgentID: r.Command.AgentName, Surface: "terminal", Model: r.Command.Model, Effort: r.Command.Effort}
				if r.Command.Kind == model.Shell {
					choice.AgentID = "shell"
				}
				if next.Settings.AgentChoices == nil {
					next.Settings.AgentChoices = make(map[string]model.AgentLaunchChoice)
				}
				next.Settings.AgentChoices[created.HostID] = choice
			}
		}
		err = d.save(next)
	}
	if err == nil && r.Op == "aiSetEnabled" && !next.Settings.AIControl {
		d.aiWrite.policyRevision++
		d.cancelAIApprovalsLocked("")
		clear(d.aiWrite.activity)
		clear(d.aiWrite.grants)
		clear(d.aiWrite.external)
		d.aiWrite.focus = ipc.AIFocus{Sequence: d.aiWrite.focus.Sequence}
	}
	if err != nil {
		if added != nil {
			added.retire()
		}
		for _, term := range duplicated {
			term.retire()
		}
		return fail(err)
	}
	if r.Op == "saveSSHHost" {
		d.clearFTPWorkspace(r.SSHHost.ID)
	} else if r.Op == "deleteSSHHost" {
		d.clearFTPWorkspace(r.Name)
	}
	if removed != nil {
		d.dropPaneFocus(r.PaneID)
		delete(d.terminals, r.PaneID)
		removed.retire()
	}
	if r.Op == "closePane" {
		d.removeTerminalFiles(r.PaneID)
	}
	for _, conversation := range closedChats {
		go d.stopClosedChat(conversation)
	}
	for _, terminal := range closing {
		d.dropPaneFocus(terminal.paneID)
		delete(d.terminals, terminal.paneID)
		terminal.retire()
	}
	for _, paneID := range closedPaneIDs {
		d.removeTerminalFiles(paneID)
	}
	if added != nil {
		duplicated = append(duplicated, added)
	}
	for _, term := range duplicated {
		d.trackTerminal(term)
	}
	result.State = new(d.state.Clone())
	return result
}

func (d *Daemon) save(next model.State) error {
	next.Revision++
	return d.saveState(next)
}

func (d *Daemon) saveState(next model.State) error {
	attentionChanged := d.state.Attention.Revision != next.Attention.Revision
	frame := ipc.Marshal(ipc.State, 0, 0, 0, next)
	if len(frame.Payload)+64 > ipc.MaxFrame {
		return fmt.Errorf("session state exceeds IPC limit")
	}
	if err := d.store.Save(next); err != nil {
		return err
	}
	if d.state.Settings.AIControl && !next.Settings.AIControl {
		close(d.aiDisabled)
		d.aiDisabled = make(chan struct{})
	}
	if d.state.Settings.FileAIMarksEnabled() != next.Settings.FileAIMarksEnabled() {
		d.filesAISettingsChangedLocked()
	}
	d.state = next
	for id := range d.filesAI.state.Panes {
		if sessionOwningPane(&next, "", id) == nil {
			d.discardFilesAIPaneLocked(id)
		}
	}
	for id := range d.gitVersions {
		if next.Session(id) == nil {
			delete(d.gitVersions, id)
		}
	}
	select {
	case d.changes <- struct{}{}:
	default:
	}
	frame.Sequence = d.eventSeq.Add(1)
	d.broadcastStateLocked(next, frame)
	if attentionChanged {
		attention := ipc.Marshal(ipc.Attention, 0, 0, next.Attention.Sequence, next.Attention)
		for p := range d.attentionWatchers {
			p.Send(attention)
		}
		select {
		case d.deliveryWake <- struct{}{}:
		default:
		}
	}
	return nil
}

func (d *Daemon) finished(sessionID, paneID string, term *terminal, code int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	select {
	case <-d.stopping:
		return
	default:
	}
	if d.terminals[paneID] != term {
		return
	}
	owner := sessionOwningPane(&d.state, sessionID, paneID)
	if owner == nil {
		return
	}
	sessionID = owner.ID
	if d.hosted && code == hostDisconnected {
		go d.reconnectTerminal(sessionID, paneID, term)
		return
	}
	if d.hosted && term.fallbackOnExit && code != 0 {
		go d.restoreShellAfterAgentExit(sessionID, paneID, term)
		return
	}
	next := d.state.Clone()
	pane := next.Session(sessionID).Pane(paneID)
	pane.Status, pane.ExitCode = model.Exited, code
	if !pane.AgentStartedAt.IsZero() && pane.AgentStoppedAt.IsZero() {
		pane.AgentStoppedAt = time.Now()
	}
	if err := d.save(next); err != nil {
		log.Printf("save process exit: %v", err)
	}
	if pane.Command.Kind == model.ToolOperation {
		host := ""
		if tab := next.Session(sessionID).TabForPane(paneID); tab != nil {
			host = tab.HostID
		}
		d.refreshToolInventoryLocked(host)
	}
}

func (d *Daemon) Shutdown(ctx context.Context) error {
	d.stopOnce.Do(func() {
		close(d.stopping)
		go d.shutdown(false)
	})
	select {
	case <-d.done:
		return d.stopErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *Daemon) ShutdownAll(ctx context.Context) error {
	d.stopOnce.Do(func() {
		close(d.stopping)
		go d.shutdown(true)
	})
	return d.Shutdown(ctx)
}

func (d *Daemon) shutdown(endSessions bool) {
	defer close(d.done)
	d.inventory.close()
	d.mu.Lock()
	d.mu.Unlock()
	d.filesAI.work.Wait()
	d.mu.Lock()
	if d.listener != nil {
		d.listener.Close()
	}
	for hostID := range d.ftpFiles {
		d.clearFTPWorkspace(hostID)
	}
	for c := range d.conns {
		c.Close()
	}
	next := d.state.Clone()
	if (!d.hosted || endSessions) && next.MarkInterrupted() {
		if d.hosted {
			for i := range next.Sessions {
				s := &next.Sessions[i]
				for _, value := range s.AllPanes() {
					s.Pane(value.ID).RecoveryPaused = true
				}
			}
		}
		d.stopErr = d.save(next)
	}
	terminals := make([]*terminal, 0, len(d.terminals))
	for _, t := range d.terminals {
		terminals = append(terminals, t)
	}
	d.mu.Unlock()
	var retired sync.WaitGroup
	if endSessions {
		for _, conversation := range next.Conversations {
			if conversation.Owner.Surface == "chat" {
				retired.Go(func() { d.stopChatOnShutdown(conversation) })
			}
		}
	}
	for _, t := range terminals {
		retired.Go(func() {
			if !endSessions && t.host != nil {
				t.host.disconnect()
			} else {
				t.retire()
			}
		})
	}
	retired.Wait()
	for _, t := range terminals {
		<-t.reaped
	}
}
