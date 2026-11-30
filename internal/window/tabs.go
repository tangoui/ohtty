package window

import (
	"slices"

	"github.com/tangoui/ohssh/internal/model"
)

type sessionTabs struct {
	ids    []string
	active string
}

func (t *sessionTabs) open(id string) {
	if id == "" {
		return
	}
	if !slices.Contains(t.ids, id) {
		t.ids = append(t.ids, id)
	}
	t.active = id
}

func (t *sessionTabs) close(id string) {
	index := slices.Index(t.ids, id)
	if index < 0 {
		return
	}
	t.ids = slices.Delete(t.ids, index, index+1)
	if t.active != id {
		return
	}
	t.active = ""
	if len(t.ids) > 0 {
		t.active = t.ids[max(index-1, 0)]
	}
}

func (t *sessionTabs) move(id, target string) {
	i, j := slices.Index(t.ids, id), slices.Index(t.ids, target)
	if i < 0 || j < 0 || i == j {
		return
	}
	t.ids = slices.Delete(t.ids, i, i+1)
	t.ids = slices.Insert(t.ids, j, id)
}

func (t *sessionTabs) reconcile(sessions []model.Session) {
	existing := make(map[string]bool, len(sessions))
	for _, session := range sessions {
		existing[session.ID] = true
	}
	for _, id := range slices.Clone(t.ids) {
		if !existing[id] {
			t.close(id)
		}
	}
	if !slices.Contains(t.ids, t.active) {
		t.active = ""
		if len(t.ids) > 0 {
			t.active = t.ids[0]
		}
	}
}

func (w *Window) applyTab() {
	if w.tabs.active == "" {
		w.view.selectSession("")
	} else {
		w.view.selectSession(w.tabs.active)
		w.view.update(w.state.Sessions)
	}
	w.refreshBranch()
	w.focusPending = true
	w.syncPanes()
	w.invalidate()
}

func (w *Window) closeTab(id string) {
	w.tabs.close(id)
	if w.tabs.active != w.view.session {
		w.applyTab()
	}
	w.persistSidebar()
}

func (w *Window) closeOtherTabs(id string) {
	for _, other := range slices.Clone(w.tabs.ids) {
		if other != id {
			w.tabs.close(other)
		}
	}
	w.tabs.open(id)
	w.applyTab()
	w.persistSidebar()
}

func (w *Window) closeTabsRight(id string) {
	if i := slices.Index(w.tabs.ids, id); i >= 0 {
		for j := len(w.tabs.ids) - 1; j > i; j-- {
			w.tabs.close(w.tabs.ids[j])
		}
		if w.tabs.active != w.view.session {
			w.applyTab()
		}
		w.persistSidebar()
	}
}

func (w *Window) tabNumber(n int) {
	if n >= 0 && n < len(w.tabs.ids) {
		w.showSession(w.tabs.ids[n])
	}
}

func (w *Window) cycleTab(delta int) {
	size := len(w.tabs.ids)
	if size == 0 {
		return
	}
	i := slices.Index(w.tabs.ids, w.tabs.active)
	w.tabNumber((i + delta + size) % size)
}

func (w *Window) sessionExpanded(id string) bool {
	if expanded, ok := w.expanded[id]; ok {
		return expanded
	}
	return w.view.session == id
}

func (w *Window) toggleSessionTree(id string) {
	if w.expanded == nil {
		w.expanded = make(map[string]bool)
	}
	w.expanded[id] = !w.sessionExpanded(id)
	w.persistSidebar()
}
