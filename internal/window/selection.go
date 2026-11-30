package window

import (
	"slices"

	"github.com/tangoui/ohssh/internal/model"
)

type selection struct {
	session, pane, maximized string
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
	ids := sessions[index].Root.Leaves()
	if !slices.Contains(ids, v.pane) && len(ids) > 0 {
		v.pane = ids[0]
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
	ids := session.Root.Leaves()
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
