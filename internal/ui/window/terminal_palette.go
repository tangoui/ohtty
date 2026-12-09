package window

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui/terminal"
	"github.com/tangoui/tango/ui/theme"
)

type terminalPaletteSync struct {
	client   *client.Client
	revision uint64
	palette  ipc.TerminalPalette
	panes    map[string]ipc.TerminalPalette
	legacy   map[string]bool
	sending  bool
}

func wireTerminalPalette(scheme terminal.Scheme) ipc.TerminalPalette {
	pack := func(c theme.Color) uint32 { return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B) }
	palette := ipc.TerminalPalette{Foreground: pack(scheme.Foreground), Background: pack(scheme.Background), Cursor: pack(scheme.Cursor)}
	for i, color := range scheme.Palette {
		palette.ANSI[i] = pack(color)
	}
	return palette
}

func (w *Window) currentTerminalDark() bool {
	if w.runner != nil {
		return w.runner.Context().Theme.Dark
	}
	return w.appearanceSetting == "dark"
}

func (w *Window) stampTerminalPalette(request *ipc.Control) {
	switch request.Op {
	case "create", "createTab", "createSSHTab", "remoteAgentTerminal", "duplicateTab", "split", "restartPane", "chatToTerminal", "reopenChatTerminal":
		host := ""
		switch request.Op {
		case "createSSHTab":
			host = request.Name
		case "split", "restartPane", "remoteAgentTerminal":
			session := w.state.Session(request.SessionID)
			if tab := session.TabForPane(request.PaneID); tab != nil {
				host = tab.HostID
			} else if tab := session.Tab(request.TabID); tab != nil {
				host = tab.HostID
			}
		}
		palette := wireTerminalPalette(w.terminalViewScheme(w.currentTerminalDark(), host))
		request.TerminalPalette = &palette
	}
}

func (w *Window) paneSSHHost(pane string) string {
	if tab := w.state.Session(w.view.session).TabForPane(pane); tab != nil {
		return tab.HostID
	}
	return ""
}

func (w *Window) terminalViewScheme(dark bool, host string) terminal.Scheme {
	prefs := w.terminalAppearance()
	if profile := w.state.SSHHost(host); profile != nil {
		if scheme, ok := prefs.findScheme(profile.TerminalScheme); ok {
			return scheme.rendered(prefs.contrast())
		}
	}
	return prefs.effectiveScheme(dark)
}

func (w *Window) syncTerminalPalettes(dark bool) {
	if w.client == nil || w.manager == nil || w.ctx == nil || w.manager.active != w {
		return
	}
	palette := wireTerminalPalette(w.terminalAppearance().effectiveScheme(dark))
	sync := &w.paletteSync
	if sync.sending || sync.client == w.client && sync.revision == w.state.Revision && sync.palette == palette {
		return
	}
	sameClient := sync.client == w.client
	sync.client, sync.revision, sync.palette = w.client, w.state.Revision, palette
	panes := make(map[string]ipc.TerminalPalette)
	groups := make(map[ipc.TerminalPalette][]string)
	for _, session := range w.state.Sessions {
		for _, pane := range session.AllPanes() {
			if pane.Status == model.Running {
				colors := palette
				if tab := session.TabForPane(pane.ID); tab != nil && tab.HostID != "" {
					colors = wireTerminalPalette(w.terminalViewScheme(dark, tab.HostID))
				}
				panes[pane.ID] = colors
				if previous, found := sync.panes[pane.ID]; !sameClient || !found || previous != colors {
					groups[colors] = append(groups[colors], pane.ID)
				}
			}
		}
	}
	if sameClient && maps.Equal(sync.panes, panes) {
		return
	}
	sync.panes = panes
	if len(groups) == 0 {
		return
	}
	sync.sending = true
	remote := w.client
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
		defer cancel()
		legacy := make(map[string]bool)
		checked := make(map[string]bool)
		for colors, ids := range groups {
			for batch := range slices.Chunk(ids, 64) {
				var result ipc.Result
				if err := remote.Call(ctx, ipc.Control{Op: "setTerminalPalette", IDs: batch, TerminalPalette: &colors}, &result); err == nil {
					for _, id := range batch {
						checked[id] = true
					}
					for _, id := range result.LegacyPalettePanes {
						legacy[id] = true
					}
				}
			}
		}
		w.post(func() {
			sync := &w.paletteSync
			sync.sending = false
			if w.client != remote {
				return
			}
			previous := sync.legacy
			sync.legacy = legacy
			for id := range panes {
				if !checked[id] && previous[id] {
					sync.legacy[id] = true
				}
			}
		})
	}()
}

func (w *Window) showLegacyPaletteNotice(pane model.Pane) bool {
	if !w.paletteSync.legacy[pane.ID] || pane.Status != model.Running {
		return false
	}
	switch {
	case pane.Command.AgentKind() == model.Claude || pane.Command.AgentKind() == model.Codex:
		return true
	case pane.Agent == model.Claude || pane.Agent == model.Codex:
		return true
	default:
		return pane.Foreground == "codex" || pane.Foreground == "claude"
	}
}
