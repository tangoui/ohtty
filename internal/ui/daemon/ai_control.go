package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/maphash"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

type aiSource struct {
	session, pane, instance string
	host                    ipc.ProcessIdentity
}

type aiPrincipal struct {
	aiSource
	name        string
	sharedCodex bool
	id          string
	actor       ipc.ProcessIdentity
}

func resolveAIIdentity(pid int, hint ipc.AIHint, sources []aiSource, lookup func(int) (ipc.ProcessIdentity, bool)) aiPrincipal {
	p := aiPrincipal{name: ipc.AIExternalName}
	var childBirth int64
	var provider ipc.ProcessIdentity
	var child ipc.ProcessIdentity
	for depth := 0; pid > 1 && depth < 64; depth++ {
		process, ok := lookup(pid)
		if !ok || process.Birth == 0 || (childBirth != 0 && process.Birth > childBirth) {
			break
		}
		if depth == 0 {
			p.actor = process
		}
		switch {
		case strings.HasPrefix(process.Name, "claude"):
			if p.name == ipc.AIExternalName {
				p.name = "Claude"
				provider = process
			}
		case strings.HasPrefix(process.Name, "codex"):
			if p.name == ipc.AIExternalName {
				p.name = "Codex"
				provider = process
			}
			p.sharedCodex = p.sharedCodex || process.SharedCodex
		}
		if ix := slices.IndexFunc(sources, func(s aiSource) bool { return s.host.PID == pid }); ix >= 0 {
			s := sources[ix]
			if depth > 0 && s.host.Birth == process.Birth && (hint.Pane == "" || hint.Pane == s.pane) {
				p.aiSource, p.sharedCodex = s, false
				p.actor = child
				if p.name == ipc.AIExternalName {
					p.name = "ohtty"
				}
			}
			break
		}
		child, childBirth, pid = process, process.Birth, process.Parent
	}
	if provider.Executable != "" {
		p.actor = provider
	}
	if p.actor.Birth != 0 && p.actor.Executable != "" {
		p.id = fmt.Sprintf("%d/%d/%s", p.actor.PID, p.actor.Birth, p.instance)
	}
	return p
}

func (d *Daemon) aiPrincipalAliveLocked(p aiPrincipal) bool {
	if p.actor.Birth == 0 || p.actor.Executable == "" {
		return false
	}
	process, ok := ipc.LookupProcess(p.actor.PID)
	if !ok || process.Birth != p.actor.Birth || process.Executable != p.actor.Executable {
		return false
	}
	if p.pane == "" {
		return true
	}
	term := d.terminals[p.pane]
	if term == nil || term.instance != p.instance || term.host == nil ||
		term.host.identity.PID != p.host.PID || term.host.identity.Birth != p.host.Birth {
		return false
	}
	owner := sessionOwningPane(&d.state, p.session, p.pane)
	if owner == nil || owner.ID != p.session {
		return false
	}
	host, ok := ipc.LookupProcess(p.host.PID)
	return ok && host.Birth == p.host.Birth
}

func (d *Daemon) identifyAI(conn net.Conn, hint ipc.AIHint) aiPrincipal {
	return resolveAIIdentity(ipc.ConnectionPID(conn), hint, d.terminalSources(), ipc.LookupProcess)
}

// terminalSources lists the pty hosts of local panes, the ancestors that tie
// a process to the pane it runs in.
func (d *Daemon) terminalSources() []aiSource {
	d.mu.Lock()
	defer d.mu.Unlock()
	sources := make([]aiSource, 0, len(d.terminals))
	for _, session := range d.state.Sessions {
		for _, pane := range session.AllPanes() {
			t := d.terminals[pane.ID]
			if t != nil && t.host != nil && t.host.identity.PID > 1 {
				sources = append(sources, aiSource{session.ID, t.paneID, t.instance, t.host.identity})
			}
		}
	}
	return sources
}

func (d *Daemon) aiConnections() []ipc.AIConnection {
	d.mu.Lock()
	defer d.mu.Unlock()
	result := make([]ipc.AIConnection, 0, len(d.aiPeers))
	for _, p := range d.aiPeers {
		connection := d.aiConnectionLocked(p)
		if !slices.Contains(result, connection) {
			result = append(result, connection)
		}
	}
	slices.SortFunc(result, func(a, b ipc.AIConnection) int {
		return strings.Compare(a.Name, b.Name)
	})
	return result
}

func (d *Daemon) aiConnectionLocked(p aiPrincipal) ipc.AIConnection {
	return ipc.AIConnection{ID: p.id, Name: p.name, External: p.pane == "", SharedCodex: p.sharedCodex,
		CanGrant: p.pane == "" && p.id != "", Granted: d.aiWrite.external[p.id]}
}

type aiSubscription struct {
	hash uint64
}

type aiPeer struct {
	d         *Daemon
	peer      *ipc.Peer
	principal aiPrincipal
	ctx       context.Context
	mu        sync.Mutex
	calls     map[uint64]context.CancelFunc
	uris      map[string]aiSubscription
	listHash  uint64
	seed      maphash.Seed
	policy    <-chan struct{}
}

func (d *Daemon) serveAI(conn net.Conn, hint ipc.AIHint) {
	principal := d.identifyAI(conn, hint)
	peer := ipc.NewPeer(conn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer peer.Close()
	c := &aiPeer{d: d, peer: peer, principal: principal, ctx: ctx, calls: make(map[uint64]context.CancelFunc), uris: make(map[string]aiSubscription), seed: maphash.MakeSeed()}
	d.mu.Lock()
	d.aiPeers[peer] = principal
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.aiPeers, peer)
		if principal.pane == "" && !d.aiPrincipalAliveLocked(principal) {
			delete(d.aiWrite.external, principal.id)
		}
		d.mu.Unlock()
	}()
	go c.publishUpdates()
	for {
		f, err := peer.Read()
		if err != nil {
			return
		}
		var call ipc.AICall
		if f.Kind != ipc.AIRequest || f.Stream != 0 || ipc.Decode(f.Payload, &call) != nil {
			return
		}
		if call.Method == "cancel" && f.ID == 0 {
			c.mu.Lock()
			stop := c.calls[call.Cancel]
			c.mu.Unlock()
			if stop != nil {
				stop()
			}
			continue
		}
		if f.ID == 0 || !c.start(f.ID, call) {
			return
		}
	}
}

func (c *aiPeer) start(id uint64, call ipc.AICall) bool {
	if call.Method == "subscribe" || call.Method == "unsubscribe" || call.Method == "resources" || call.Method == "status" {
		return c.reply(id, c.handle(c.ctx, call))
	}
	c.mu.Lock()
	if _, exists := c.calls[id]; exists {
		c.mu.Unlock()
		return false
	}
	if len(c.calls) >= 16 {
		c.mu.Unlock()
		return c.reply(id, aiError("busy", "too many AI requests"))
	}
	ctx, cancel := context.WithCancel(c.ctx)
	c.calls[id] = cancel
	c.mu.Unlock()
	go func() {
		defer cancel()
		result := c.handle(ctx, call)
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()
		c.reply(id, result)
	}()
	return true
}

func (c *aiPeer) reply(id uint64, result ipc.AIResult) bool {
	f := ipc.Marshal(ipc.AIResponse, id, 0, 0, result)
	if len(f.Payload) > ipc.MaxFrame-64 {
		f = ipc.Marshal(ipc.AIResponse, id, 0, 0, aiError("too_large", "AI response exceeds the IPC limit"))
	}
	return c.peer.Send(f)
}

func (d *Daemon) aiPolicy() (bool, <-chan struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state.Settings.AIControl, d.aiDisabled
}

func aiError(code, message string) ipc.AIResult {
	return ipc.AIResult{Code: code, Message: message}
}

func aiData(v any) ipc.AIResult {
	data, err := json.Marshal(v)
	if err != nil {
		return aiError("internal", err.Error())
	}
	return ipc.AIResult{Data: data}
}

func (c *aiPeer) handle(ctx context.Context, call ipc.AICall) ipc.AIResult {
	started := time.Now().UTC()
	result := c.handleRequest(ctx, call)
	if call.Method == "tool" || call.Method == "read" {
		c.d.auditAICall(started, c.principal, call, result)
	}
	return result
}

func (c *aiPeer) handleRequest(ctx context.Context, call ipc.AICall) ipc.AIResult {
	enabled, disabled := c.d.aiPolicy()
	if !enabled {
		return aiError("disabled", i18n.Text("aiControl.disabled"))
	}
	if call.Method == "subscribe" || call.Method == "unsubscribe" || call.Method == "resources" {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.policy != disabled {
			clear(c.uris)
			c.listHash, c.policy = 0, disabled
		}
		switch call.Method {
		case "subscribe":
			if len(c.uris) >= 64 {
				return aiError("busy", "too many subscriptions")
			}
			hash, ok := c.resourceHash(call.URI)
			if !ok {
				return aiError("not_found", "resource not found")
			}
			c.uris[call.URI] = aiSubscription{hash: hash}
		case "unsubscribe":
			delete(c.uris, call.URI)
		case "resources":
			data := aiData(c.d.aiResources())
			c.listHash = maphash.Bytes(c.seed, data.Data)
			return data
		}
		return aiData(struct{}{})
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopped := make(chan struct{})
	defer close(stopped)
	go func() {
		select {
		case <-disabled:
			cancel()
		case <-stopped:
		case <-ctx.Done():
		}
	}()
	var result ipc.AIResult
	switch call.Method {
	case "status":
		c.d.mu.Lock()
		status := c.d.aiConnectionLocked(c.principal)
		c.d.mu.Unlock()
		result = aiData(status)
	case "tool":
		result = c.d.callAI(ctx, c.principal, call)
	case "read":
		result = c.d.aiResource(call.URI)
	default:
		return aiError("invalid_request", "unknown AI IPC method")
	}
	select {
	case <-disabled:
		return aiError("disabled", i18n.Text("aiControl.disabled"))
	default:
		return result
	}
}

func (c *aiPeer) publishUpdates() {
	timer := time.NewTicker(250 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.d.stopping:
			return
		case <-timer.C:
		}
		c.mu.Lock()
		select {
		case <-c.policy:
			clear(c.uris)
			c.listHash, c.policy = 0, nil
		default:
		}
		for uri, subscription := range c.uris {
			hash, ok := c.resourceHash(uri)
			if !ok {
				delete(c.uris, uri)
			} else if hash != subscription.hash {
				c.uris[uri] = aiSubscription{hash: hash}
				c.sendResourceUpdate(ipc.AIUpdate{URI: uri})
			}
		}
		if c.listHash != 0 {
			data := aiData(c.d.aiResources())
			hash := maphash.Bytes(c.seed, data.Data)
			if hash != c.listHash {
				c.listHash = hash
				c.sendResourceUpdate(ipc.AIUpdate{ListChanged: true})
			}
		}
		c.mu.Unlock()
	}
}

func (c *aiPeer) sendResourceUpdate(update ipc.AIUpdate) {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	if c.d.state.Settings.AIControl && c.policy == c.d.aiDisabled {
		c.peer.Send(ipc.Marshal(ipc.AIResourceUpdate, 0, 0, 0, update))
	}
}

func (c *aiPeer) resourceHash(uri string) (uint64, bool) {
	result := c.d.aiResource(uri)
	return maphash.Bytes(c.seed, result.Data), result.Code == ""
}

func decodeAIArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 {
		return nil
	}
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte{'{'}) {
		return fmt.Errorf("arguments must be an object")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}
