package window

import (
	"fmt"

	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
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
	priority           int
}

func paneAppearance(p model.Pane, activity activityState) statusAppearance {
	switch activity {
	case activityApproval:
		return statusAppearance{label: "等审批", tag: "error", attention: true, waiting: true, priority: 100}
	case activityAnswer:
		return statusAppearance{label: "等回答", tag: "warning", attention: true, waiting: true, priority: 90}
	case activityInferred:
		return statusAppearance{label: "可能在等审批", tag: "purple", attention: true, waiting: true, priority: 80}
	case activityDone:
		return statusAppearance{label: "跑完", tag: "success", attention: true, priority: 70}
	case activityIdle:
		return statusAppearance{label: "空闲"}
	}
	switch p.Status {
	case model.Running:
		return statusAppearance{label: "运行中", tag: "processing", priority: 30}
	case model.Interrupted:
		return statusAppearance{label: "已中断", shape: markerRing, priority: 40}
	case model.Exited:
		if p.ExitCode != 0 {
			return statusAppearance{label: fmt.Sprintf("失败 · 退出 %d", p.ExitCode), tag: "error", shape: markerSquare, priority: 50}
		}
		return statusAppearance{label: "已退出", priority: 10}
	default:
		return statusAppearance{label: "空闲"}
	}
}

func (w *Window) sessionAppearance(s model.Session) statusAppearance {
	best := paneAppearance(model.Pane{}, 0)
	for _, pane := range s.Panes {
		candidate := w.appearance(pane)
		if candidate.priority > best.priority {
			best = candidate
		}
	}
	return best
}

func (a statusAppearance) color(th *theme.Theme) theme.Color {
	switch a.tag {
	case "processing":
		return th.Primary.Base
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
	color := a.color(c.Theme)
	ui.Row(c, func() {}, layout.Size(8, 8), layout.Shrink(0)).A11yHidden().Paint(func(l *paint.List, r geom.Rect) {
		if a.shape == markerRing {
			l.Stroke(r, geom.Rad(4), 1, color)
			return
		}
		radius := float32(4)
		if a.shape == markerSquare {
			radius = 2
		}
		l.Fill(r, geom.Rad(radius), color)
	})
}

func (a statusAppearance) badge(c *ui.Context) {
	ui.Tag(c, a.label).Color(a.tag).Size(ui.Small).Variant("filled")
}
