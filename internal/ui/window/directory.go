package window

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/tangoui/ohtty/internal/core/model"
)

func (w *Window) sessionLocation(s model.Session) string {
	location := hostLabel(s.HostID) + " · " + homePath(w.home, w.sessionDirectory(s))
	if branch := w.sessionBranch(s); branch != "" {
		location += " · ⎇ " + branch
	}
	return location
}

func (w *Window) sessionDirectory(s model.Session) string {
	pane := w.sessionPane(s)
	if pane != nil && !pane.CurrentDirRemote && filepath.IsAbs(pane.CurrentDir) {
		return pane.CurrentDir
	}
	return s.Dir
}

func (w *Window) sessionPane(s model.Session) *model.Pane {
	id := w.lastPanes[s.ID]
	if s.ID == w.view.session {
		id = w.view.pane
	}
	pane := s.Pane(id)
	if pane == nil && len(s.Panes) > 0 {
		pane = &s.Panes[0]
	}
	return pane
}

func automaticSessionName(s model.Session) bool {
	switch s.NameMode {
	case "auto":
		return true
	case "manual":
		return false
	}
	// Older state has no naming provenance. Recognize prior default
	// names and keep labels that differ from the default.
	return originalNameOrdinal(s) != 0
}

func originalNameOrdinal(s model.Session) int {
	command := model.Command{Kind: model.Shell}
	if len(s.Panes) > 0 {
		command = s.Panes[0].Command
	}
	base := model.DefaultSessionName(s.Dir, command, nil)
	if s.Name == base {
		return 1
	}
	suffix, ok := strings.CutPrefix(s.Name, base+" ")
	number, err := strconv.Atoi(suffix)
	if ok && err == nil && number >= 2 && strconv.Itoa(number) == suffix {
		return number
	}
	return 0
}

func (w *Window) prepareSessionTitles() {
	if w.sessionTitles != nil && w.sessionTitleSelection == w.view {
		return
	}
	w.readSidebarProjects()
	type entry struct {
		id, base, directory string
		ordinal             int
	}
	names := make(map[string]string, len(w.state.Sessions))
	taken := make(map[string]bool, len(w.state.Sessions))
	var automatic []entry
	locations := make(map[string]map[string]bool)
	for _, s := range w.state.Sessions {
		if !automaticSessionName(s) {
			names[s.ID], taken[s.Name] = s.Name, true
			continue
		}
		base, dir := w.automaticSidebarTitle(s)
		automatic = append(automatic, entry{s.ID, base, dir, originalNameOrdinal(s)})
		if locations[base] == nil {
			locations[base] = make(map[string]bool)
		}
		locations[base][dir] = true
	}
	// Prefer stored creation ordinals. Use stable IDs for collisions that
	// arise later from a directory or foreground program change.
	slices.SortFunc(automatic, func(a, b entry) int {
		if result := cmp.Compare(a.ordinal, b.ordinal); result != 0 {
			return result
		}
		return strings.Compare(a.id, b.id)
	})
	for _, s := range automatic {
		base := s.base
		if dirs := locations[base]; len(dirs) > 1 {
			base += " · " + sidebarPathSuffix(s.directory, dirs)
		}
		title := base
		for i := 2; taken[title]; i++ {
			title = fmt.Sprintf("%s · #%d", base, i)
		}
		names[s.id], taken[title] = title, true
	}
	w.sessionTitles = names
	w.sessionTitleSelection = w.view
}

func sidebarPathSuffix(dir string, locations map[string]bool) string {
	path := filepath.ToSlash(dir)
	parts := strings.Split(path, "/")
	for count := 1; count <= len(parts); count++ {
		suffix := strings.Join(parts[len(parts)-count:], "/")
		unique := true
		for other := range locations {
			otherPath := filepath.ToSlash(other)
			if other != dir && (otherPath == suffix || strings.HasSuffix(otherPath, "/"+suffix)) {
				unique = false
				break
			}
		}
		if unique {
			return suffix
		}
	}
	return path
}

func (w *Window) sessionTitle(s model.Session) string {
	if name := w.sessionTitles[s.ID]; name != "" {
		return name
	}
	return s.Name
}

func (w *Window) rememberPane(id string) {
	if w.lastPanes == nil {
		w.lastPanes = make(map[string]string)
	}
	w.lastPanes[w.view.session] = id
}

func (w *Window) sessionBranch(s model.Session) string {
	if branch := w.sidebarProjects[w.sidebarProject(s)]; branch != "" {
		return branch
	}
	if branch := w.branches[s.ID]; branch != "" {
		return branch
	}
	for _, tab := range s.Tabs {
		if branch := w.gitSummaries[tab.ID].branchLabel(); tab.Kind == model.GitTab && branch != "" {
			return branch
		}
	}
	return ""
}

func homePath(home, path string) string {
	if home == "" {
		return path
	}
	rel, err := filepath.Rel(home, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	if rel == "." {
		return "~"
	}
	return "~" + string(filepath.Separator) + rel
}

func homePathForPane(dir string) string {
	home, _ := os.UserHomeDir()
	if home != "" && filepath.Clean(home) == filepath.Clean(dir) {
		return "~"
	}
	return filepath.Base(dir)
}
