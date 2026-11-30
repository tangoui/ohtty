package window

import (
	"errors"
	"io"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/terminal"
)

type paneView struct {
	term   *terminal.Terminal
	source *paneSource
}

func (w *Window) syncPanes() {
	session := w.state.Session(w.view.session)
	for id, view := range w.terms {
		if session == nil || session.Pane(id) == nil || session.Pane(id).Status == model.Interrupted {
			w.removePane(id)
		} else {
			view.source.setClient(w.client)
		}
	}
	if session == nil || w.client == nil {
		return
	}
	for _, pane := range session.Panes {
		if pane.Status == model.Interrupted || w.terms[pane.ID] != nil {
			continue
		}
		source := newPaneSource(w.ctx, pane.ID)
		source.setClient(w.client)
		term, err := terminal.NewRemote(terminal.Options{
			Conn: &terminalConn{paneSource: source},
			OnExit: func(err error) {
				if err != nil && !errors.Is(err, io.EOF) {
					w.post(func() { w.problem = err.Error() })
				}
			},
		}, terminal.RemoteOptions{OnReplayError: func(error) { source.retryLive() }})
		if err != nil {
			source.Close()
			w.problem = err.Error()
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
	widget := terminal.View(c, view.term).Layout(layout.Fill(), layout.MinH(0), layout.MinW(0))
	if w.focusPending && w.view.pane == id {
		c.SetFocus(widget.Box().ID())
		w.focusPending = false
	}
	// The previous pane can build before the destination. During
	// navigation its focus must not replace the requested pane.
	focused := !w.focusPending && c.Focused() == widget.Box().ID()
	if focused {
		w.view.pane = id
	}
	view.source.setFocused(focused && w.inputFocused)
}

type terminalConn struct {
	*paneSource
	pending []byte
	kind    terminal.UpdateKind
}

var _ terminal.RemoteConn = (*terminalConn)(nil)

func (c *terminalConn) Read([]byte) (int, error) {
	return 0, errors.New("ohssh terminal requires ordered updates")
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
