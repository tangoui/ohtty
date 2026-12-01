package model

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

const Ungrouped = "ungrouped"

type Group struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Order     int    `json:"order"`
	Collapsed bool   `json:"collapsed,omitempty"`
	Auto      bool   `json:"auto,omitempty"`
	Key       string `json:"key,omitempty"`
}

func (s *State) Group(id string) *Group {
	for i := range s.Groups {
		if s.Groups[i].ID == id {
			return &s.Groups[i]
		}
	}
	return nil
}

func (s *State) AssignProjectGroup(session *Session) {
	project := ProjectDirectory(session.Dir)
	for _, group := range s.Groups {
		if group.Key == project {
			session.GroupID = group.ID
			return
		}
	}
	name := projectName(project)
	id := rand.Text()
	s.Groups = append(s.Groups, Group{ID: id, Name: name, Key: project, Auto: true, Order: len(s.Groups)})
	session.GroupID = id
}

func ProjectDirectory(dir string) string {
	if !filepath.IsAbs(dir) {
		return dir
	}
	dir = filepath.Clean(dir)
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	for parent := dir; ; parent = filepath.Dir(parent) {
		if info, err := os.Lstat(filepath.Join(parent, ".git")); err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			return parent
		}
		if filepath.Dir(parent) == parent {
			return dir
		}
	}
}

func projectName(dir string) string {
	if home, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(dir) {
		return "~"
	}
	base := filepath.Base(dir)
	first := true
	return strings.Map(func(r rune) rune {
		if !first {
			return r
		}
		first = false
		return unicode.ToUpper(r)
	}, base)
}

func (s *State) RemoveGroup(id string) error {
	i := slices.IndexFunc(s.Groups, func(group Group) bool { return group.ID == id })
	if i < 0 {
		return errors.New("group no longer exists")
	}
	s.Groups = slices.Delete(s.Groups, i, i+1)
	for i := range s.Sessions {
		if s.Sessions[i].GroupID == id {
			s.Sessions[i].GroupID = Ungrouped
		}
	}
	s.updateGroupOrder()
	return nil
}

func (s *State) MoveGroup(id, target string) error {
	i := slices.IndexFunc(s.Groups, func(g Group) bool { return g.ID == id })
	j := slices.IndexFunc(s.Groups, func(g Group) bool { return g.ID == target })
	if i < 0 || j < 0 {
		return errors.New("group no longer exists")
	}
	group := s.Groups[i]
	s.Groups = slices.Delete(s.Groups, i, i+1)
	s.Groups = slices.Insert(s.Groups, j, group)
	s.updateGroupOrder()
	return nil
}

func (s *State) updateGroupOrder() {
	for i := range s.Groups {
		s.Groups[i].Order = i
	}
}

func (s *State) MoveSession(id, groupID, before string) error {
	if groupID != Ungrouped && s.Group(groupID) == nil {
		return errors.New("group no longer exists")
	}
	i := slices.IndexFunc(s.Sessions, func(entry Session) bool { return entry.ID == id })
	if i < 0 {
		return errors.New("session no longer exists")
	}
	if before != "" {
		target := s.Session(before)
		if target == nil || target.GroupID != groupID {
			return errors.New("invalid ordering target")
		}
		if before == id {
			return nil
		}
	}
	session := s.Sessions[i]
	session.GroupID = groupID
	s.Sessions = slices.Delete(s.Sessions, i, i+1)
	j := slices.IndexFunc(s.Sessions, func(s Session) bool { return s.ID == before })
	if j < 0 {
		j = len(s.Sessions)
	}
	s.Sessions = slices.Insert(s.Sessions, j, session)
	return nil
}
