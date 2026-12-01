package window

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/theme"
)

type sidebarIdentity struct {
	program, host, remoteDir, topic string
	glyph                           *icon.Icon
	tint                            string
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
				return sidebarIdentity{glyph: lucide.Folder, program: "远程文件", host: host, remoteDir: dir, tint: "#287477"}
			}
			return sidebarIdentity{glyph: lucide.Server, program: host, host: host, remoteDir: dir, tint: "#287477"}
		case model.FilesTab, model.GitTab, "chat":
			if len(s.Tabs) > 1 && tab.Kind != "chat" {
				return sidebarIdentity{glyph: lucide.Layers, program: "混合", tint: "#77588e"}
			}
			switch tab.Kind {
			case model.FilesTab:
				return sidebarIdentity{glyph: lucide.Folder, program: "文件"}
			case model.GitTab:
				return sidebarIdentity{glyph: lucide.GitBranch, program: "Git"}
			default:
				return sidebarIdentity{glyph: lucide.MessageSquare, program: "聊天", topic: model.SafeSummary(tab.Name), tint: "#77588e"}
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
		base = "主目录"
	} else if project := w.sidebarProject(s); project != "" && identity.glyph != lucide.CirclePlay {
		base = filepath.Base(project)
	}
	if identity.topic != "" {
		base = identity.topic
	}
	if base == "." || base == "" || base == "/" {
		base = "会话"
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
	meta := id.host
	if branch := w.sessionBranch(s); branch != "" {
		if meta != "" {
			meta += " · "
		}
		meta += "⎇ " + branch
	}
	if meta == "" {
		dir := homePath(w.home, w.sessionDirectory(s))
		if dir != "" {
			meta = filepath.Base(dir)
		}
	}
	if !activity.IsZero() {
		recent := sidebarActivityTime(now.Sub(activity))
		if meta != "" {
			meta += " · "
		}
		meta += recent
		location += " · " + recent
	}
	summary := model.SafeSummary(latest.Summary)
	if latest.Source == "codex" && latest.Reason == model.Done {
		summary = model.CodexCompletionSummary(latest.Summary)
	}
	if summary != "" && state.attention {
		meta = summary
	}
	status = state.label
	if state.tag == "" && !state.projectBadge() {
		status = ""
	}
	full = location + " · " + id.program + " · " + state.label
	if summary != "" {
		full += " · " + summary
	}
	return meta, full, status
}

func sidebarActivityTime(age time.Duration) string {
	switch {
	case age < time.Minute:
		return "刚刚"
	case age < time.Hour:
		return fmt.Sprintf("%d 分钟前", age/time.Minute)
	case age < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", age/time.Hour)
	default:
		return fmt.Sprintf("%d 天前", age/(24*time.Hour))
	}
}
