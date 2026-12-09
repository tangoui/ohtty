package daemon

import (
	"crypto/rand"
	"errors"
	"path/filepath"
	"slices"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func sessionOwningPane(state *model.State, launchSession, pane string) *model.Session {
	if session := state.Session(launchSession); session.Pane(pane) != nil {
		return session
	}
	for i := range state.Sessions {
		if session := &state.Sessions[i]; session.Pane(pane) != nil {
			return session
		}
	}
	return nil
}

func transferTabs(state *model.State, req ipc.Control) (ipc.Result, error) {
	source, target := state.Session(req.SessionID), state.Session(req.NodeID)
	if source == nil || target == nil || source == target {
		return ipc.Result{}, i18n.NewError("backend.moveTabSessionMissing")
	}
	ids := req.IDs
	if len(ids) == 0 {
		ids = []string{req.TabID}
	}
	if !slices.Contains(ids, req.TabID) {
		return ipc.Result{}, ipc.ErrProtocol
	}
	for _, id := range ids {
		tab := source.Tab(id)
		if tab == nil {
			return ipc.Result{}, i18n.NewError("backend.tabClosed")
		}
		conversations := []string{tab.ConversationID}
		for _, pane := range tab.Panes {
			conversations = append(conversations, pane.ConversationID)
		}
		for _, id := range conversations {
			if handoff := state.Conversations[id].PendingHandoff; handoff.ID != "" && handoff.Problem == "" {
				return ipc.Result{}, i18n.NewError("backend.chatSwitchInProgress")
			}
		}
		// Keep the identity already exported to the process and PTY host.
		for i := range tab.Panes {
			if tab.Panes[i].LaunchSessionID == "" {
				tab.Panes[i].LaunchSessionID = source.ID
			}
			if tab.Panes[i].LaunchSessionID == target.ID {
				tab.Panes[i].LaunchSessionID = ""
			}
			moveTabAttention(state, tab.Panes[i].ID, target.ID)
		}
		moveTabAttention(state, tab.ID, target.ID)
		target.Tabs = append(target.Tabs, *tab)
		if _, err := source.CloseTab(id); err != nil {
			return ipc.Result{}, err
		}
	}
	target.SelectTab(req.TabID)
	target.ProjectFirstTab()
	result := ipc.Result{SessionID: target.ID, TabID: req.TabID}
	if len(source.Tabs) == 0 {
		state.Sessions = slices.DeleteFunc(state.Sessions, func(s model.Session) bool { return s.ID == req.SessionID })
	}
	return result, state.Validate()
}

func moveTabAttention(state *model.State, id, session string) {
	if event, ok := state.Attention.Latest[id]; ok {
		event.SessionID = session
		state.Attention.Latest[id] = event
		state.Attention.Revision++
	}
}

func (d *Daemon) duplicateTab(session *model.Session, original *model.Tab, palette *ipc.TerminalPalette) (model.Tab, []*terminal, error) {
	tab := model.Tab{ID: rand.Text(), Name: original.Name, Kind: original.Kind, Directory: original.Directory, HostID: original.HostID}
	if original.Kind == model.SSHTab {
		return model.Tab{}, nil, i18n.NewError("backend.newTabNeedsSSHHost")
	}
	if original.Kind == model.ChatTab {
		return model.Tab{}, nil, i18n.NewError("backend.newChatNeedsFork")
	}
	if !original.IsTerminal() {
		return tab, nil, nil
	}
	var terms []*terminal
	paneIDs := make(map[string]string, len(original.Panes))
	for _, old := range original.Panes {
		dir := session.Dir
		if filepath.IsAbs(old.CurrentDir) && !old.CurrentDirRemote {
			dir = old.CurrentDir
		}
		pane, term, err := d.newPane(session.ID, dir, old.Command, rand.Text(), "", palette)
		if err != nil {
			return model.Tab{}, terms, err
		}
		paneIDs[old.ID] = pane.ID
		pane.Name = old.Name
		tab.Panes = append(tab.Panes, pane)
		terms = append(terms, term)
	}
	tab.Root = duplicateLayout(original.Root, paneIDs)
	return tab, terms, nil
}

func (d *Daemon) openInspectionTab(req ipc.Control, result *ipc.InspectionResult) ipc.Result {
	d.mu.Lock()
	defer d.mu.Unlock()
	next := d.state.Clone()
	s := next.Session(req.SessionID)
	if s == nil {
		return fail(errors.New("session no longer exists"))
	}
	var id string
	for _, tab := range s.Tabs {
		if tab.Kind == req.TabKind && tab.Directory == result.Root.Path {
			id = tab.ID
			break
		}
	}
	if id == "" {
		id = rand.Text()
		s.Tabs = append(s.Tabs, model.Tab{ID: id, Kind: req.TabKind, Directory: result.Root.Path})
	}
	if s.ActiveTab != id {
		s.SelectTab(id)
		if err := d.save(next); err != nil {
			return fail(err)
		}
	}
	return ipc.Result{SessionID: s.ID, TabID: id, State: new(d.state.Clone()), Inspect: result}
}

func duplicateLayout(node *model.Node, paneIDs map[string]string) *model.Node {
	if node.PaneID != "" {
		return &model.Node{PaneID: paneIDs[node.PaneID]}
	}
	return &model.Node{ID: rand.Text(), Direction: node.Direction, Ratio: node.Ratio,
		First: duplicateLayout(node.First, paneIDs), Second: duplicateLayout(node.Second, paneIDs)}
}
