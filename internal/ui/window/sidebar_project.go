package window

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
)

func (w *Window) readSidebarProjects() {
	projects := make(map[string]string)
	for _, group := range w.state.Groups {
		if group.Auto && filepath.IsAbs(group.Key) {
			if branch := sidebarProjectBranch(group.Key); branch != "" {
				projects[group.Key] = branch
			}
		}
	}
	w.sidebarProjects = projects
}

func (w *Window) sidebarProject(s model.Session) string {
	group := w.state.Group(s.GroupID)
	if group == nil || w.sidebarProjects[group.Key] == "" {
		return ""
	}
	relative, err := filepath.Rel(group.Key, w.sessionDirectory(s))
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return ""
	}
	return group.Key
}

// Worktrees and submodules use a gitdir pointer instead of a .git directory.
func sidebarProjectBranch(root string) string {
	gitDir := filepath.Join(root, ".git")
	info, err := os.Stat(gitDir)
	if err != nil {
		return ""
	}
	if !info.IsDir() {
		pointer, ok := strings.CutPrefix(readGitMetadata(gitDir), "gitdir: ")
		if !ok || pointer == "" {
			return ""
		}
		gitDir = pointer
		if !filepath.IsAbs(gitDir) {
			gitDir = filepath.Join(root, gitDir)
		}
	}
	head := readGitMetadata(filepath.Join(gitDir, "HEAD"))
	if branch, ok := strings.CutPrefix(head, "ref: refs/heads/"); ok {
		return model.SafeSummary(branch)
	}
	if len(head) == 40 || len(head) == 64 {
		if _, err := hex.DecodeString(head); err == nil {
			return i18n.Text("sidebar.detachedHead")
		}
	}
	return ""
}

func readGitMetadata(path string) string {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 4096 {
		return ""
	}
	return strings.TrimSpace(string(data))
}
