package window

import (
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/paint"
	"github.com/tangoui/tango/ui/theme"
)

type activityState uint8

const (
	activityApproval activityState = iota + 1
	activityAnswer
	activityDone
	activityInferred
	activityIdle
)

type markerShape uint8

const (
	markerDot markerShape = iota
	markerRing
	markerSquare
)

type statusAppearance struct {
	label, tag         string
	shape              markerShape
	attention, waiting bool
	exited             bool
	working            bool // the agent is in the middle of a turn
	priority           int
}

func paneAppearance(p model.Pane, activity activityState) statusAppearance {
	switch activity {
	case activityApproval:
		return statusAppearance{label: i18n.Text("sidebar.awaitingApproval"), tag: "error", attention: true, waiting: true, priority: 100}
	case activityAnswer:
		return statusAppearance{label: i18n.Text("sidebar.awaitingReply"), tag: "warning", attention: true, waiting: true, priority: 90}
	case activityInferred:
		return statusAppearance{label: i18n.Text("sidebar.possiblyAwaitingApproval"), tag: "purple", attention: true, waiting: true, priority: 80}
	case activityDone:
		return statusAppearance{label: i18n.Text("sidebar.done"), tag: "success", attention: true, priority: 70}
	case activityIdle:
		return statusAppearance{label: i18n.Text("sidebar.idle")}
	}
	switch p.Status {
	case model.Running:
		return statusAppearance{label: i18n.Text("sidebar.running"), tag: "processing", priority: 30}
	case model.Interrupted:
		return statusAppearance{label: i18n.Text("sidebar.interrupted"), shape: markerRing, priority: 40}
	case model.Exited:
		if p.ExitCode != 0 {
			return statusAppearance{label: i18n.Text("sidebar.exitCode", "code", p.ExitCode), tag: "error", shape: markerSquare, priority: 50}
		}
		return statusAppearance{label: i18n.Text("sidebar.exited"), exited: true, priority: 10}
	default:
		return statusAppearance{label: i18n.Text("sidebar.idle")}
	}
}

// workingAppearance marks an agent in the middle of a turn. It ranks below
// unread results and requests, and above a plain running process.
func workingAppearance() statusAppearance {
	return statusAppearance{label: i18n.Text("sidebar.working"), tag: "processing", working: true, priority: 60}
}

func (w *Window) sessionAppearance(s model.Session) statusAppearance {
	best := paneAppearance(model.Pane{}, 0)
	for _, pane := range s.AllPanes() {
		candidate := w.appearance(pane)
		if candidate.priority > best.priority {
			best = candidate
		}
	}
	if w.attention.Latest[model.HookTestKey(s.ID)].Unread {
		if !best.attention {
			best = paneAppearance(model.Pane{}, activityDone)
		}
	}
	return best
}

func (a statusAppearance) color(th *theme.Theme) theme.Color {
	switch a.tag {
	case "processing":
		return th.TextSecondary
	case "error":
		return th.Error.Base
	case "warning":
		return th.Warning.Base
	case "success":
		return th.Success.Base
	case "purple":
		return theme.AntPalette(theme.Hex("#722ed1"), th.Dark, th.BgContainer).Base
	default:
		return th.TextTertiary
	}
}

func (a statusAppearance) marker(c *ui.Context) {
	if a.tag == "processing" {
		return
	}
	color := a.color(c.Theme)
	ui.Row(c, func() {}, layout.Size(12, 12), layout.Shrink(0)).A11yHidden().Paint(func(l *paint.List, r geom.Rect) {
		a.drawMarker(l, r, color)
	})
}

func (a statusAppearance) projectBadge() bool {
	return a.waiting || a.attention || a.tag == "success" || a.shape == markerSquare || a.shape == markerRing
}

func (a statusAppearance) glyph() *icon.Icon {
	switch {
	case a.tag == "purple":
		return lucide.CircleDashed
	case a.tag == "warning":
		return lucide.CircleQuestionMark
	case a.waiting:
		return lucide.ShieldAlert
	case a.tag == "success":
		return lucide.Check
	case a.shape == markerSquare:
		return lucide.X
	case a.tag == "processing":
		return lucide.LoaderCircle
	case a.tag == "default":
		return lucide.Bell
	default:
		return lucide.Circle
	}
}

func (a statusAppearance) drawMarker(l *paint.List, r geom.Rect, color theme.Color) {
	icon.Draw(l, a.glyph(), r, color, 0)
	if a.tag == "purple" {
		inner := r.Inset(geom.All(r.W * .22))
		icon.Draw(l, lucide.CircleQuestionMark, inner, color, 0)
	}
}

func (a statusAppearance) badge(c *ui.Context) {
	style := "secondary"
	switch a.tag {
	case "error":
		style = "destructive"
	case "", "warning", "purple":
		style = "outline"
	}
	ui.Tag(c, a.label).Color(style).Size(ui.Small)
}

func (a statusAppearance) visiblePaneBadge() bool {
	return a.attention || a.waiting || a.shape == markerSquare || a.shape == markerRing
}
