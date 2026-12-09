package window

import (
	"context"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
)

func terminalSplitMinimum(node *model.Node, direction model.Direction) float32 {
	if node == nil || node.PaneID != "" {
		if direction == model.Down {
			return 76
		}
		return 112
	}
	first := terminalSplitMinimum(node.First, direction)
	second := terminalSplitMinimum(node.Second, direction)
	if node.Direction == direction {
		return first + dividerSize + second
	}
	return max(first, second)
}

func (w *Window) resizeTerminalSplit(session string, node *model.Node, ratio float32) {
	if w.manager == nil {
		node.Ratio = float64(ratio)
		return
	}
	if w.splitResizes == nil {
		w.splitResizes = make(map[string]ipc.Control)
	}
	w.splitResizes[node.ID] = ipc.Control{Op: "resizeSplit", SessionID: session, NodeID: node.ID, Ratio: float64(ratio)}
	if w.manager.app != nil {
		// Let the terminal views observe the final layout before flushing PTY sizes.
		w.post(func() {
			if w.view.session == session {
				for _, pane := range w.terms {
					pane.source.flushResize()
				}
			}
			w.sendTerminalSplitResize()
		})
	}
}

func (w *Window) sendTerminalSplitResize() {
	if w.client == nil || w.splitResizeRunning || len(w.splitResizes) == 0 {
		return
	}
	var request ipc.Control
	for _, request = range w.splitResizes {
		break
	}
	remote := w.client
	w.splitResizeRunning = true
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 8*time.Second)
		defer cancel()
		var result ipc.Result
		err := remote.Call(ctx, request, &result)
		w.post(func() {
			w.splitResizeRunning = false
			if w.client == remote {
				if w.splitResizes[request.NodeID].Ratio == request.Ratio {
					delete(w.splitResizes, request.NodeID)
				}
				switch {
				case err != nil:
					w.reportProblem(err.Error())
				case result.Error != "":
					w.reportProblem(result.Error)
				case result.State != nil:
					w.update(*result.State)
				}
			}
			w.sendTerminalSplitResize()
		})
	}()
}
