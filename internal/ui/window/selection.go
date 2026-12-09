package window

import (
	"slices"

	"github.com/tangoui/ohtty/internal/core/model"
)

type selection struct {
	session, tab, pane, maximized string
}

func (v *selection) update(sessions []model.Session) {
	index := slices.IndexFunc(sessions, func(s model.Session) bool { return s.ID == v.session })
	if index < 0 {
		if len(sessions) == 0 {
			v.selectSession("")
			return
		}
		index = 0
		v.selectSession(sessions[index].ID)
	}
	session := &sessions[index]
	root := session.Root
	if len(session.Tabs) != 0 {
		tab := session.Tab(v.tab)
		if tab == nil {
			tab = session.Tab(session.ActiveTab)
		}
		if tab != nil {
			v.tab, root = tab.ID, tab.Root
		}
	}
	ids := root.Leaves()
	if !slices.Contains(ids, v.pane) {
		v.pane = ""
		if len(ids) > 0 {
			v.pane = ids[0]
		}
	}
	if !slices.Contains(ids, v.maximized) {
		v.maximized = ""
	}
}

func (v *selection) selectSession(id string) {
	if v.session != id {
		*v = selection{session: id}
	}
}

func (v *selection) move(session *model.Session, delta int) {
	if session == nil {
		return
	}
	root := session.Root
	if tab := session.Tab(v.tab); tab != nil {
		root = tab.Root
	}
	ids := root.Leaves()
	if len(ids) == 0 {
		return
	}
	i := max(slices.Index(ids, v.pane), 0)
	v.pane = ids[(i+delta+len(ids))%len(ids)]
}

func (v *selection) toggleMax() {
	if v.maximized != "" {
		v.maximized = ""
	} else {
		v.maximized = v.pane
	}
}
