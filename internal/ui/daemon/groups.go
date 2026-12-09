package daemon

import (
	"crypto/rand"
	"errors"
	"strings"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func amendGroups(state *model.State, request ipc.Control, result *ipc.Result) error {
	group := state.Group(request.GroupID)
	switch request.Op {
	case "createGroup", "renameGroup":
		name := strings.TrimSpace(request.Name)
		if name == "" || len(name) > 256 {
			return errors.New("invalid group name")
		}
		if request.Op == "createGroup" {
			if request.SessionID != "" && state.Session(request.SessionID) == nil {
				return errors.New("session no longer exists")
			}
			id := rand.Text()
			state.Groups = append(state.Groups, model.Group{ID: id, Name: name, Order: len(state.Groups)})
			if request.SessionID != "" {
				return state.MoveSession(request.SessionID, id, "")
			}
		} else if group != nil {
			group.Name = name
		} else {
			return errors.New("group no longer exists")
		}
	case "toggleGroup":
		if group == nil {
			return errors.New("group no longer exists")
		}
		group.Collapsed = !group.Collapsed
	case "deleteGroup":
		return state.RemoveGroup(request.GroupID)
	case "moveGroup":
		return state.MoveGroup(request.GroupID, request.NodeID)
	case "moveSession":
		return state.MoveSession(request.SessionID, request.GroupID, request.NodeID)
	}
	return nil
}
