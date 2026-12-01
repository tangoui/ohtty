package window

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui/icon/lucide"
)

func TestSidebarFormatsStoredCodexCompletion(t *testing.T) {
	dir := t.TempDir()
	session := model.Session{Dir: dir, Panes: []model.Pane{{ID: "p", Command: model.Command{Kind: model.Codex}}}}
	w := Window{}
	w.attention.Latest = map[string]model.AttentionEvent{
		"p": {Reason: model.Done, Source: "codex", Unread: true, Summary: `{"title":"Reply with OK"}`},
	}
	short, _, _ := w.sidebarMetadata(session, statusAppearance{attention: true}, time.Now())
	if short != "Reply with OK" {
		t.Fatalf("sidebar title = %q", short)
	}
	w.attention.Latest["p"] = model.AttentionEvent{Reason: model.Done, Source: "codex", Unread: true, Summary: `{"title":"truncated`}
	short, _, _ = w.sidebarMetadata(session, statusAppearance{attention: true}, time.Now())
	if short != filepath.Base(dir) {
		t.Fatalf("sidebar fallback = %q, want the directory", short)
	}
}

func TestSidebarProjectBranchWithoutGitTab(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "workspace")
	gitdir := filepath.Join(root, "gitdir")
	for _, dir := range []string{project, gitdir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for file, contents := range map[string]string{filepath.Join(project, ".git"): "gitdir: ../gitdir\n", filepath.Join(gitdir, "HEAD"): "ref: refs/heads/feature/demo\n"} {
		if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	w := Window{state: model.State{Groups: []model.Group{{ID: "repo", Auto: true, Key: project}}}}
	s := model.Session{ID: "s", GroupID: "repo", NameMode: "auto", Dir: filepath.Join(project, "internal")}
	w.state.Sessions = []model.Session{s}
	w.prepareSessionTitles()
	if got := w.sessionTitle(s); got != "workspace · Shell" {
		t.Errorf("project name = %q", got)
	}
	if got := w.sessionBranch(s); got != "feature/demo" {
		t.Errorf("project branch = %q", got)
	}
}

func TestSidebarIdentityAndStableNames(t *testing.T) {
	home := t.TempDir()
	api := filepath.Join(home, "project", "api")
	w := Window{home: home, state: model.State{Sessions: []model.Session{
		{ID: "1", Dir: home, Name: "~", NameMode: "auto", Panes: []model.Pane{{LastCommand: "zsh"}}},
		{ID: "2", Dir: home, Name: "~ 2", NameMode: "auto", Panes: []model.Pane{{LastCommand: "zsh"}}},
		{ID: "3", Dir: api, NameMode: "auto", Panes: []model.Pane{{LastCommand: "zsh", RecentProgram: "pnpm dev"}}},
		{ID: "4", Dir: home, NameMode: "auto", Panes: []model.Pane{{Command: model.Command{Kind: model.Claude}}}},
		{ID: "5", Dir: home, NameMode: "auto", Panes: []model.Pane{{Foreground: "codex"}}},
		{ID: "6", Dir: home, NameMode: "auto", Tabs: []model.Tab{{ID: "ssh", Kind: model.SSHTab, HostID: "host", Panes: []model.Pane{{CurrentDir: "/srv/api"}}}}},
		{ID: "7", Dir: home, Name: "文件与 Git", NameMode: "manual", Tabs: []model.Tab{{Kind: model.FilesTab}, {Kind: model.GitTab}}},
		{ID: "8", Dir: home, NameMode: "auto", Panes: []model.Pane{{Foreground: "opencode"}}},
		{ID: "9", Dir: home, NameMode: "auto", Tabs: []model.Tab{{Kind: model.SFTPTab, HostID: "host", Directory: "/srv/assets"}}},
	}, SSHHosts: []model.SSHHost{{ID: "host", Name: "staging"}}}}
	cases := []struct {
		name string
		icon string
	}{
		{"主目录 · zsh", lucide.Terminal.Name},
		{"主目录 · zsh · #2", lucide.Terminal.Name},
		{"api · pnpm dev", lucide.CirclePlay.Name},
		{"主目录 · claude", lucide.Asterisk.Name},
		{"主目录 · codex", lucide.CodeXml.Name},
		{"api · staging", lucide.Server.Name},
		{"文件与 Git", lucide.Layers.Name},
		{"主目录 · opencode", lucide.Bot.Name},
		{"assets · staging", lucide.Folder.Name},
	}
	for range 2 {
		w.prepareSessionTitles()
		for _, session := range w.state.Sessions {
			want := cases[session.ID[0]-'1']
			if got := w.sessionTitle(session); got != want.name {
				t.Errorf("session %s title = %q, want %q", session.ID, got, want.name)
			}
			if got := w.sidebarIdentity(session).glyph.Name; got != want.icon {
				t.Errorf("session %s icon = %q, want %q", session.ID, got, want.icon)
			}
		}
		slices.Reverse(w.state.Sessions)
		w.sessionTitles = nil
	}
}
