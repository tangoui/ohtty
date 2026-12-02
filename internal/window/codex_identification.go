package window

import (
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

type codexIdentification struct {
	open, showRecent bool
	problem          string
	recent           []ipc.ChatCandidate
	retry            func(string)
}

func (w *Window) callWithCodexIdentification(request ipc.Control, done func(ipc.Result)) {
	w.call(request, func(result ipc.Result) {
		if result.ChatHandoffProblem == "" {
			w.codexIdentification = codexIdentification{}
			done(result)
			return
		}
		w.codexIdentification = codexIdentification{
			open: true, showRecent: w.codexIdentification.showRecent,
			problem: result.ChatHandoffProblem, recent: result.ChatCandidates,
			retry: func(id string) {
				request.Chat.NativeID = id
				w.callWithCodexIdentification(request, done)
			},
		}
		w.invalidate()
	})
}

func (w *Window) codexIdentificationDialog(c *ui.Context) {
	d := &w.codexIdentification
	dialog := adaptiveModal(c, &d.open, "识别 Codex 对话", detailWidth).NoFooter()
	scrollModalBody(c, dialog, false, func() {
		ui.Column(c, func() {
			ui.Text(c, d.problem)
			ui.Row(c, func() {
				if ui.Button(c, "重新识别").Small().Primary().Disabled(w.busy).Clicked() {
					d.retry("")
				}
				if ui.Button(c, "从最近对话中选择").Small().Disabled(w.busy).Clicked() {
					d.showRecent = !d.showRecent
				}
			}, layout.Gap(8))
			if d.showRecent {
				if len(d.recent) == 0 {
					ui.Text(c, "此目录下暂无已保存的 Codex 对话").Secondary()
				}
				for _, item := range d.recent {
					ui.Key(c, item.ID, func() {
						label := item.Title + " · " + item.Updated.Local().Format("01-02 15:04")
						if ui.Button(c, label).Small().Text().Disabled(w.busy).Clicked() {
							d.retry(item.ID)
						}
					})
				}
			}
		}, layout.Gap(10))
	})
}
