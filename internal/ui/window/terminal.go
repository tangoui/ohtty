package window

import (
	"errors"
	"io"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/terminal"
)

type paneView struct {
	term            *terminal.Terminal
	source          *paneSource
	find, findFocus bool
	query           string
}

func (w *Window) syncPanes() {
	session := w.state.Session(w.view.session)
	tab := w.currentTab(session)
	for id, view := range w.terms {
		pane := (*model.Pane)(nil)
		if session != nil && (tab == nil || session.TabForPane(id) == tab) {
			pane = session.Pane(id)
		}
		if pane == nil || pane.Status == model.Interrupted {
			w.removePane(id)
		} else {
			view.source.setClient(w.client)
		}
	}
	if session == nil || w.client == nil {
		return
	}
	panes := session.Panes
	if tab != nil {
		panes = tab.Panes
	}
	for _, pane := range panes {
		if pane.Status == model.Interrupted || pane.ViewKind != "" || w.terms[pane.ID] != nil {
			continue
		}
		source := newPaneSource(w.ctx, pane.ID)
		source.setClient(w.client)
		term, err := terminal.NewRemote(terminal.Options{
			Conn: &terminalConn{paneSource: source},
			OnExit: func(err error) {
				if err != nil && !errors.Is(err, io.EOF) {
					w.post(func() { w.reportProblem(err.Error()) })
				}
			},
		}, terminal.RemoteOptions{OnReplayError: func(error) { source.retryLive() }})
		if err != nil {
			source.Close()
			w.reportProblem(err.Error())
			continue
		}
		w.terms[pane.ID] = &paneView{term: term, source: source}
		if w.view.pane == pane.ID {
			w.focusPending = true
		}
	}
}

func (w *Window) dropPanes() {
	for id := range w.terms {
		w.removePane(id)
	}
}

func (w *Window) removePane(id string) {
	view := w.terms[id]
	if view == nil {
		return
	}
	_ = view.source.Close()
	go view.term.Close()
	delete(w.terms, id)
}

func (w *Window) renderTerminal(c *ui.Context, id string, view *paneView) {
	prefs := w.terminalAppearance()
	host := w.paneSSHHost(id)
	var widget *terminal.ViewW
	build := func() {
		widget = terminal.View(c, view.term).Scheme(w.terminalViewScheme(c.Theme.Dark, host)).
			FontSize(float32(w.terminalFontSize())).FontFamily(prefs.FontFamily).Cursor(prefs.Cursor, false).
			Layout(layout.Fill(), layout.MinH(0), layout.MinW(0))
	}
	if !w.acceptsLocalPaths(id) {
		build() // local paths mean nothing to a remote shell
	} else {
		// Files dropped on a local terminal paste their paths, as in other
		// terminals; an agent attaches an image whose path it receives.
		drop := ui.DropZone(c, func(bool) { build() }).Layout(layout.Fill(), layout.MinH(0), layout.MinW(0)).
			A11yLabel(i18n.Text("remote.dropPaths"))
		if dropped := drop.Dropped(); len(dropped) != 0 {
			w.setPane(id)
			c.SetFocus(widget.Box().ID())
			widget.Paste(pastePaths(dropped, w.panePathShell(id)))
		}
	}
	widget.OnPasteImage(func() bool { return w.pasteClipboardFiles(id, widget) })
	dir, local := w.terminalLinkDirectory(id)
	home := w.home
	widget.LinkMatcher(func(line string) []terminal.LinkMatch { return linkMatches(line, dir, home, local) }).
		OnOpenLink(func(target string) { w.openLink(target, local) })
	if w.focusPending && w.view.pane == id && !w.agentPicker.open {
		c.SetFocus(widget.Box().ID())
		w.focusPending = false
	}
	// The previous pane can build before the destination. During
	// navigation its focus must not replace the requested pane.
	focused := !w.focusPending && c.Focused() == widget.Box().ID()
	if focused {
		w.terminalFocus = id
	} else if w.terminalFocus == id {
		w.terminalFocus = ""
	}
	if focused && w.view.pane != id {
		w.view.pane = id
		w.rememberPane(id)
		c.Invalidate()
	}
	if focused && id != w.notificationFocus {
		w.notificationFocus = ""
	}
	if focused {
		w.renderedAttentionPane = id
	}
	w.terminalContextMenu(c, id, widget)
	if view.find {
		w.terminalFindBar(c, id, view, widget)
	}
}

func (w *Window) terminalFindBar(c *ui.Context, id string, view *paneView, widget *terminal.ViewW) {
	ui.Row(c, func() {
		field := ui.Input(c, &view.query).Size(ui.Small).Prefix(lucide.Search).Placeholder(i18n.Text("remote.findTerminalOutput")).
			A11yLabel(i18n.Text("remote.findTerminalOutput")).Layout(layout.Fill(), layout.MinW(70), layout.MaxW(240))
		if view.findFocus {
			field.Focus()
			view.findFocus = false
		}
		if field.Changed() {
			if view.query == "" {
				widget.ClearSearch()
			} else {
				widget.Search(view.query, false)
			}
		}
		count, at := widget.SearchInfo()
		submitted := field.Submitted()
		previous := submitted && c.PointerMods().Has(input.ModShift)
		next := submitted && !previous
		closeFind := field.Focused() && c.Escape()
		ui.Disabled(c, count == 0, func() {
			previous = ui.IconButton(c, lucide.ChevronUp, i18n.Text("remote.previousMatch")).Size(24, 15).Clicked() || previous
			next = ui.IconButton(c, lucide.ChevronDown, i18n.Text("remote.nextMatch")).Size(24, 15).Clicked() || next
		})
		if previous {
			count, at = widget.SearchStep(-1)
		}
		if next {
			count, at = widget.SearchStep(1)
		}
		if view.query != "" {
			ui.Text(c, i18n.Text("remote.searchPosition", "match", at, "count", count)).Size(c.Theme.FontSizeSM).Secondary().NoWrap()
		}
		if ui.IconButton(c, lucide.X, i18n.Text("remote.closeTerminalSearch")).Size(24, 15).Clicked() || closeFind {
			widget.ClearSearch()
			view.find = false
			view.query = ""
			w.setPane(id)
			c.Invalidate()
		}
	}, layout.PadVH(4, 0), layout.Middle(), layout.Gap(4))
}

type terminalConn struct {
	*paneSource
	pending []byte
	kind    terminal.UpdateKind
}

var _ terminal.RemoteConn = (*terminalConn)(nil)

func (c *terminalConn) Read([]byte) (int, error) {
	return 0, errors.New("ohtty terminal requires ordered updates")
}

func (c *terminalConn) ReadUpdate(dst []byte) (int, terminal.Update, error) {
	if len(c.pending) > 0 {
		n := copy(dst, c.pending)
		c.pending = c.pending[n:]
		return n, terminal.Update{Kind: c.kind}, nil
	}
	f, err := c.next()
	if err != nil {
		return 0, terminal.Update{}, err
	}
	switch f.Kind {
	case ipc.Output, ipc.ReplayChunk:
		c.kind = terminal.UpdateOutput
		if f.Kind == ipc.ReplayChunk {
			c.kind = terminal.UpdateReplay
		}
		n := copy(dst, f.Payload)
		c.pending = f.Payload[n:]
		return n, terminal.Update{Kind: c.kind}, nil
	case ipc.AttachStart:
		var start ipc.Start
		if err := ipc.Decode(f.Payload, &start); err != nil {
			return 0, terminal.Update{}, err
		}
		update := remoteGrid(terminal.UpdateStart, start.Grid)
		update.Replay = start.Replay
		return 0, update, nil
	case ipc.ReplayEnd:
		return 0, terminal.Update{Kind: terminal.UpdateReplayEnd}, nil
	case ipc.GridResize:
		var grid ipc.Grid
		if err := ipc.Decode(f.Payload, &grid); err != nil {
			return 0, terminal.Update{}, err
		}
		return 0, remoteGrid(terminal.UpdateResize, grid), nil
	default:
		return 0, terminal.Update{}, ipc.ErrProtocol
	}
}

func remoteGrid(kind terminal.UpdateKind, g ipc.Grid) terminal.Update {
	return terminal.Update{Kind: kind, Cols: g.Cols, Rows: g.Rows, WidthPx: g.Width, HeightPx: g.Height}
}
