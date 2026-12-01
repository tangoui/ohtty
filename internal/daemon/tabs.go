package daemon

import (
	"crypto/rand"
	"errors"
	"path/filepath"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
)

func (d *Daemon) duplicateTab(session *model.Session, original *model.Tab, palette *ipc.TerminalPalette) (model.Tab, []*terminal, error) {
	tab := model.Tab{ID: rand.Text(), Name: original.Name, Kind: original.Kind, Directory: original.Directory}
	if original.Kind == model.SSHTab {
		return model.Tab{}, nil, errors.New("通过连接 SSH 主机打开新标签")
	}
	if original.Kind == model.GitTab {
		return model.Tab{}, nil, errors.New("Git 工作树已有标签页")
	}
	if original.Kind == model.ChatTab {
		return model.Tab{}, nil, errors.New("请从聊天派生新对话")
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
