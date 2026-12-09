package window

import (
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/theme"
)

type sidebarIdentity struct {
	program, host, remoteDir, topic string
	glyph                           *icon.Icon
	tint                            string
	brand                           agent.ID
}

func (w *Window) sidebarIdentity(s model.Session) sidebarIdentity {
	identity := sidebarIdentity{glyph: lucide.Terminal}
	if len(s.Tabs) > 0 {
		tab := s.Tabs[0]
		switch tab.Kind {
		case model.SSHTab, model.SFTPTab:
			host := tab.HostID
			if entry := w.state.SSHHost(host); entry != nil {
				host = entry.Name
			}
			dir := tab.Directory
			if len(tab.Panes) != 0 && tab.Panes[0].CurrentDir != "" {
				dir = tab.Panes[0].CurrentDir
			}
			if tab.Kind == model.SFTPTab {
				return sidebarIdentity{glyph: lucide.Folder, program: i18n.Text("sidebar.remoteFiles"), host: host, remoteDir: dir, tint: "#287477"}
			}
			return sidebarIdentity{glyph: lucide.Server, program: host, host: host, remoteDir: dir, tint: "#287477"}
		case model.FilesTab, model.GitTab, "chat":
			if len(s.Tabs) > 1 && tab.Kind != "chat" {
				return sidebarIdentity{glyph: lucide.Layers, program: i18n.Text("sidebar.mixed"), tint: "#77588e"}
			}
			switch tab.Kind {
			case model.FilesTab:
				return sidebarIdentity{glyph: lucide.Folder, program: i18n.Text("sidebar.files")}
			case model.GitTab:
				return sidebarIdentity{glyph: lucide.GitBranch, program: "Git"}
			default:
				return sidebarIdentity{glyph: lucide.MessageSquare, program: i18n.Text("sidebar.chat"), topic: model.SafeSummary(tab.Name), tint: "#77588e", brand: w.tabBrandAgent(s, tab)}
			}
		}
	}
	panes := s.Panes
	if len(s.Tabs) > 0 {
		panes = s.Tabs[0].Panes
	}
	if len(panes) != 0 {
		pane := panes[0]
		identity.program = sidebarProgram(pane)
		identity.brand = pane.BrandAgent()
	}
	if identity.program == "" {
		identity.program = "Shell"
	}
	switch identity.program {
	case "claude":
		identity.glyph, identity.tint = lucide.Asterisk, "#a15135"
	case "codex":
		identity.glyph, identity.tint = lucide.CodeXml, "#6953a9"
	case "opencode", "gemini", "aider", "cursor-agent", "copilot":
		identity.glyph, identity.tint = lucide.Bot, "#46699b"
	case "ssh":
		identity.glyph, identity.tint = lucide.Server, "#287477"
	default:
		if model.DevelopmentCommand(identity.program) != "" {
			identity.glyph, identity.tint = lucide.CirclePlay, "#38724d"
		}
	}
	if s.HostID != "" && s.HostID != "local" {
		identity.host, identity.glyph, identity.tint = s.HostID, lucide.Server, "#287477"
	}
	return identity
}

func sidebarProgram(pane model.Pane) string {
	switch pane.Command.Kind {
	case model.Claude, model.Codex:
		return string(pane.Command.Kind)
	}
	switch pane.Agent {
	case model.Claude, model.Codex:
		return string(pane.Agent)
	}
	if pane.RecentProgram != "" {
		return model.SafeSummary(pane.RecentProgram)
	}
	if pane.Foreground != "" {
		return model.SafeSummary(pane.Foreground)
	}
	if pane.Command.Kind == model.Custom {
		if dev := model.DevelopmentCommand(pane.Command.Text); dev != "" {
			return dev
		}
		if words := strings.Fields(pane.Command.Text); len(words) != 0 {
			return model.SafeSummary(filepath.Base(words[0]))
		}
	}
	return model.SafeSummary(pane.LastCommand)
}

func (i sidebarIdentity) drawIcon(c *ui.Context) {
	if i.brand != "" {
		agentBadge(c, i.brand, 15)
		return
	}
	ui.Icon(c, i.glyph).Size(15).Color(i.color(c.Theme))
}

func (i sidebarIdentity) color(th *theme.Theme) theme.Color {
	if i.tint == "" {
		return th.TextSecondary
	}
	return theme.AntPalette(theme.Hex(i.tint), th.Dark, th.BgContainer).Base
}

func (w *Window) automaticSidebarTitle(s model.Session) (title, directory string) {
	identity := w.sidebarIdentity(s)
	dir := w.sessionDirectory(s)
	base := filepath.Base(dir)
	if identity.host != "" && identity.remoteDir != "" {
		dir = identity.remoteDir
		base = path.Base(dir)
	} else if homePath(w.home, dir) == "~" {
		base = i18n.Text("sidebar.home")
	} else if project := w.sidebarProject(s); project != "" && identity.glyph != lucide.CirclePlay {
		base = filepath.Base(project)
	}
	if identity.topic != "" {
		base = identity.topic
	}
	if base == "." || base == "" || base == "/" {
		base = i18n.Text("sidebar.session")
	}
	program := identity.program
	if identity.host != "" {
		program = identity.host
	}
	return base + " · " + program, dir
}

func (w *Window) sidebarMetadata(s model.Session, state statusAppearance, now time.Time) (short, full, status string) {
	id := w.sidebarIdentity(s)
	var latest model.AttentionEvent
	var activity time.Time
	for _, pane := range s.AllPanes() {
		if pane.LastActivity.After(activity) {
			activity = pane.LastActivity
		}
		event := w.attention.Latest[pane.ID]
		if event.At.After(activity) {
			activity = event.At
		}
		if event.Unread && (event.Reason.Priority() > latest.Reason.Priority() ||
			event.Reason == latest.Reason && event.Sequence > latest.Sequence) {
			latest = event
		}
	}
	location := w.sessionLocation(s)
	if id.host != "" {
		location = id.host
		if id.remoteDir != "" {
			location += " · " + id.remoteDir
		}
	}
	meta := ""
	if !activity.IsZero() {
		meta = sidebarActivityTime(now.Sub(activity))
		location += " · " + meta
	}
	summary := model.SafeSummary(latest.SummaryFor(i18n.Current()))
	if latest.Source == "codex" && latest.Reason == model.Done {
		summary = model.CodexCompletionSummary(latest.Summary)
	}
	status = state.label
	if state.tag == "" && !state.projectBadge() {
		status = ""
	}
	full = location + " · " + id.program + " · " + state.label
	if summary != "" {
		full += " · " + summary
	}
	if event := w.attention.Latest[model.HookTestKey(s.ID)]; event.Unread {
		full += " · " + event.SummaryFor(i18n.Current())
	}
	return meta, full, status
}

func (w *Window) sidebarTabTitle(session model.Session, tab model.Tab) string {
	title := w.tabTitle(session, tab)
	if tab.Name != "" || tab.Kind == model.ChatTab {
		return title
	}
	dir := w.tabDirectory(session, tab)
	if tab.Kind == "" || tab.Kind == model.TerminalTab {
		pane := w.tabCaptionPane(session, tab)
		if pane == nil || pane.Name != "" {
			return title
		}
		dir = pane.CurrentDir
		if !filepath.IsAbs(dir) || pane.CurrentDirRemote {
			dir = session.Dir
		}
	}
	if dir == "" {
		return title
	}
	if tab.HostID != "" {
		if len(session.Tabs) != 0 && tab.HostID == session.Tabs[0].HostID && dir == w.sidebarIdentity(session).remoteDir {
			return strings.TrimSuffix(title, " · "+inspectLabel(dir))
		}
		return title
	}
	if !w.sameSidebarDirectory(dir, session.Dir) {
		return title
	}
	if tab.Kind == model.GitTab && w.gitSummaries[tab.ID].branchLabel() != "" {
		return title
	}
	suffix := homePathForPane(dir)
	switch tab.Kind {
	case model.FilesTab:
		suffix = filepath.Base(dir)
		if homePath(w.home, dir) == "~" {
			suffix = "~"
		}
		suffix = inspectLabel(suffix)
	case model.GitTab:
		suffix = inspectLabel(filepath.Base(dir))
	}
	return strings.TrimSuffix(title, " · "+suffix)
}

func (w *Window) sameSidebarDirectory(dir, root string) bool {
	if !filepath.IsAbs(dir) || !filepath.IsAbs(root) {
		return false
	}
	dir, root = filepath.Clean(dir), filepath.Clean(root)
	if dir == root {
		return true
	}
	if w.sidebarResolvedDirs == nil || len(w.sidebarResolvedDirs) >= 128 {
		w.sidebarResolvedDirs = make(map[string]string)
	}
	resolve := func(name string) string {
		if resolved, ok := w.sidebarResolvedDirs[name]; ok {
			return resolved
		}
		resolved, err := filepath.EvalSymlinks(name)
		if err != nil {
			resolved = name
		}
		w.sidebarResolvedDirs[name] = resolved
		return resolved
	}
	return resolve(dir) == resolve(root)
}

func sidebarActivityTime(age time.Duration) string {
	switch {
	case age < time.Minute:
		return i18n.Text("sidebar.justNow")
	case age < time.Hour:
		return i18n.Count("sidebar.minutesAgo", int(age/time.Minute))
	case age < 24*time.Hour:
		return i18n.Count("sidebar.hoursAgo", int(age/time.Hour))
	default:
		return i18n.Count("sidebar.daysAgo", int(age/(24*time.Hour)))
	}
}
