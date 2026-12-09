package daemon

import (
	"crypto/rand"
	"errors"
	"slices"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

type aiWriteState struct {
	pending        map[string]*aiPending
	grants         map[string]aiGrant
	external       map[string]bool
	activity       map[*terminal]*aiActive
	focus          ipc.AIFocus
	locate         func(session, tab, pane string) error
	audit          aiAudit
	policyRevision uint64
}

func (d *Daemon) SetAILocationHandler(locate func(session, tab, pane string) error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.aiWrite.locate = locate
}

type aiPending struct {
	card  ipc.AIApproval
	actor string
	reply chan string
}

type aiGrant struct {
	id        string
	principal aiPrincipal
	session   string
}

type aiActive struct {
	view  ipc.AIActivity
	count int
}

func (d *Daemon) aiDesktopControl(r ipc.Control) ipc.Result {
	var audit []ipc.AIAuditEntry
	if r.Op == "aiWorkspace" && r.Active {
		audit = d.aiWrite.audit.recent(d.store.Directory(), time.Now())
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	a := &d.aiWrite
	if r.Op == "aiWorkspace" {
		result := &ipc.AIWorkspace{Focus: a.focus, Audit: audit}
		for _, pending := range a.pending {
			result.Approvals = append(result.Approvals, pending.card)
		}
		slices.SortFunc(result.Approvals, func(a, b ipc.AIApproval) int { return a.Expires.Compare(b.Expires) })
		for term, active := range a.activity {
			if d.terminals[term.paneID] != term || active.count == 0 && time.Now().After(active.view.Until) {
				delete(a.activity, term)
				continue
			}
			result.Activity = append(result.Activity, active.view)
		}
		for id, grant := range a.grants {
			if d.state.Session(grant.session) == nil || !d.aiPrincipalAliveLocked(grant.principal) {
				delete(a.grants, id)
				continue
			}
			result.Grants = append(result.Grants, ipc.AIGrant{ID: grant.id, Source: grant.principal.name, Target: d.state.Session(grant.session).Name})
		}
		return ipc.Result{AIWorkspace: result}
	}
	admin := r.AIAdmin
	if admin == nil {
		return fail(ipc.ErrProtocol)
	}
	switch {
	case admin.ConfirmSame != nil || admin.DenyCross != nil:
		r.Op = "aiPolicy"
		result := d.mutateLocked(r, "", false)
		if result.Error == "" {
			a.policyRevision++
			d.cancelAIApprovalsLocked("")
		}
		return result
	case admin.Client != "" && admin.Grant != nil:
		for _, p := range d.aiPeers {
			if p.id != admin.Client || p.pane != "" || p.actor.Birth == 0 || !d.aiPrincipalAliveLocked(p) {
				continue
			}
			if a.external == nil {
				a.external = make(map[string]bool)
			}
			if *admin.Grant {
				a.external[p.id] = true
			} else {
				delete(a.external, p.id)
				a.policyRevision++
				d.cancelAIApprovalsLocked(p.id)
			}
			return ipc.Result{}
		}
	case admin.Revoke != "":
		for key, grant := range a.grants {
			if grant.id == admin.Revoke {
				delete(a.grants, key)
				a.policyRevision++
				d.cancelAIApprovalsLocked(grant.principal.id)
				return ipc.Result{}
			}
		}
	case admin.Request != "":
		pending := a.pending[admin.Request]
		if pending == nil {
			return fail(errors.New("approval no longer exists"))
		}
		if time.Now().After(pending.card.Expires) {
			d.resolveAIApprovalLocked(pending, "expired")
			return fail(errors.New("approval expired"))
		}
		if admin.Decision != "deny" && admin.Decision != "once" && (admin.Decision != "session" || !pending.card.SessionGrant) {
			return fail(ipc.ErrProtocol)
		}
		d.resolveAIApprovalLocked(pending, admin.Decision)
		return ipc.Result{}
	}
	return fail(ipc.ErrProtocol)
}

func (d *Daemon) cancelAIApprovalsLocked(actor string) {
	for _, pending := range d.aiWrite.pending {
		if actor == "" || pending.actor == actor {
			d.resolveAIApprovalLocked(pending, "cancelled")
		}
	}
}

func (d *Daemon) resolveAIApprovalLocked(pending *aiPending, decision string) {
	delete(d.aiWrite.pending, pending.card.ID)
	next := d.state.Clone()
	if next.Attention.Forget(pending.card.ID) {
		_ = d.saveAttention(next, true)
	}
	pending.reply <- decision
}

func (d *Daemon) newAIApprovalLocked(p aiPrincipal, target aiTarget, tool string, kind aiDecision, detail, directory string) (*aiPending, error) {
	if len(d.aiWrite.pending) >= 32 {
		return nil, errors.New("too many pending approvals")
	}
	card := ipc.AIApproval{
		ID: "ai-" + rand.Text(), Source: p.name, Tool: tool,
		Session: target.session, Tab: target.tab, Pane: target.pane,
		Target: target.name, ProductionHost: target.production,
		Detail: detail, Directory: directory,
		SessionGrant: kind == aiConfirmSession && target.session != "",
		Expires:      time.Now().Add(90 * time.Second),
	}
	pending := &aiPending{card: card, actor: p.id, reply: make(chan string, 1)}
	if card.Session != "" {
		next := d.state.Clone()
		next.Attention.Publish(model.AttentionEvent{
			Key: card.ID, SessionID: card.Session, TabID: card.Tab, PaneID: card.Pane,
			Reason: model.Approval, Source: p.name, Summary: tool, At: time.Now(),
		}, false)
		if err := d.saveAttention(next, true); err != nil {
			return nil, err
		}
	}
	if d.aiWrite.pending == nil {
		d.aiWrite.pending = make(map[string]*aiPending)
	}
	d.aiWrite.pending[card.ID] = pending
	return pending, nil
}

func (d *Daemon) aiBeginActivityLocked(term *terminal, source string) func() {
	if d.aiWrite.activity == nil {
		d.aiWrite.activity = make(map[*terminal]*aiActive)
	}
	active := d.aiWrite.activity[term]
	if active == nil {
		active = &aiActive{}
		d.aiWrite.activity[term] = active
	}
	active.count++
	active.view = ipc.AIActivity{Source: source, Session: term.sessionID, Pane: term.paneID}
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		active.count--
		if active.count == 0 {
			active.view.Until = time.Now().Add(10 * time.Second)
		}
	}
}
