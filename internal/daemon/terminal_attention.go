package daemon

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui/terminal/vt"
)

func (d *Daemon) handleTerminalEvents(t *terminal, events []vt.Event) {
	if len(events) == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.terminals[t.paneID] != t {
		return
	}
	now := time.Now()
	for _, e := range events {
		if e.Kind == vt.EventDirectory && e.Directory.Host == "" && filepath.IsAbs(e.Directory.Path) && e.Directory.Path != t.cwd {
			next := d.state.Clone()
			pane := next.Session(t.sessionID).Pane(t.paneID)
			pane.CurrentDir = e.Directory.Path
			if d.saveState(next) == nil {
				t.cwd = e.Directory.Path
			}
		}
		if result := t.command.observe(e, now, d.state.Settings.Notifications); result.Reason != "" {
			result.SessionID, result.PaneID = t.sessionID, t.paneID
			_ = d.publishAttentionLocked(result)
		}
	}
}

func (d *Daemon) scanApproval(t *terminal) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.terminals[t.paneID] != t {
		return
	}
	if t.agentKind != model.Codex && t.command.agent != model.Codex {
		return
	}
	settings := d.state.Settings.Notifications
	t.mu.Lock()
	if t.retired || t.stopped || time.Since(t.lastOutput) < settings.Idle() {
		t.mu.Unlock()
		return
	}
	var text strings.Builder
	screen := t.emulator.Screen()
	_, rows := screen.Size()
	for row := 0; row < rows; row++ {
		for _, cell := range screen.BufferLine(screen.ScrollbackLen() + row).Cells {
			if cell.Rune == 0 {
				if cell.Width != 0 {
					text.WriteByte(' ')
				}
			} else {
				text.WriteRune(cell.Rune)
			}
		}
		text.WriteByte('\n')
	}
	t.mu.Unlock()
	current := text.String()
	latest := d.state.Attention.Latest[t.paneID]
	if !approvalScreen(current, settings.ApprovalPatterns) {
		t.lastApproval = ""
		if latest.Reason == model.Inferred {
			next := d.state.Clone()
			next.Attention.Forget(t.paneID)
			_ = d.saveAttention(next, true)
		}
		return
	}
	if t.lastApproval == current || latest.Reason == model.Approval {
		return
	}
	t.lastApproval = current
	_ = d.publishAttentionLocked(model.AttentionEvent{SessionID: t.sessionID, PaneID: t.paneID, Reason: model.Inferred, Source: "codex", Summary: "Codex 画面似乎停在审批提示"})
}

func (d *Daemon) watchApproval(t *terminal) {
	timer := time.NewTicker(500 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-d.stopping:
			return
		case <-t.reaped:
			return
		case <-timer.C:
			d.scanApproval(t)
		}
	}
}
