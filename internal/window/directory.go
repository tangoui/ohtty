package window

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/tangoui/ohssh/internal/model"
)

func (w *Window) sessionLocation(s model.Session) string {
	location := hostLabel(s.HostID) + " · " + homePath(w.home, s.Dir)
	if branch := w.sessionBranch(s); branch != "" {
		location += " · ⎇ " + branch
	}
	return location
}

func (w *Window) sessionBranch(s model.Session) string {
	if s.ID == w.view.session && w.branch != "" {
		return w.branch
	}
	return w.branches[s.Dir]
}

func (w *Window) readSidebarBranches(sessions []model.Session) {
	if w.ctx == nil {
		return
	}
	for _, s := range sessions {
		if s.HostID != "" && s.HostID != "local" {
			continue
		}
		dir := s.Dir
		if _, known := w.branches[dir]; known || w.branchPending[dir] {
			continue
		}
		if w.branchPending == nil {
			w.branchPending = make(map[string]bool)
		}
		w.branchPending[dir] = true
		go func() {
			branch := readBranch(dir)
			w.post(func() {
				if w.branches == nil {
					w.branches = make(map[string]string)
				}
				w.branches[dir] = branch
				delete(w.branchPending, dir)
			})
		}()
	}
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

func readBranch(dir string) string {
	for dir != "" {
		git := filepath.Join(dir, ".git")
		info, err := os.Stat(git)
		if err == nil {
			if !info.IsDir() {
				data := readGitLine(git)
				relative, ok := strings.CutPrefix(data, "gitdir: ")
				if !ok {
					return ""
				}
				git = relative
				if !filepath.IsAbs(git) {
					git = filepath.Join(dir, git)
				}
			}
			branch, ok := strings.CutPrefix(readGitLine(filepath.Join(git, "HEAD")), "ref: refs/heads/")
			if !ok || strings.IndexFunc(branch, unicode.IsControl) >= 0 {
				return ""
			}
			return branch
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func readGitLine(path string) string {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return ""
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(file, 4096))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
