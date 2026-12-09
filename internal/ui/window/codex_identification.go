package window

import (
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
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
	dialog := adaptiveModal(c, &d.open, i18n.Text("codexIdentification.title"), detailWidth).NoFooter()
	scrollModalBody(c, dialog, false, func() {
		ui.Column(c, func() {
			problem := d.problem
			const key = "codexIdentification.noUniqueMatch"
			const backendKey = "backend.codexIdentityProblem"
			switch problem {
			case key, i18n.T(i18n.Chinese, key), backendKey,
				i18n.T(i18n.Chinese, backendKey), i18n.T(i18n.English, backendKey):
				problem = i18n.Text(key)
			}
			ui.Text(c, problem)
			ui.Row(c, func() {
				if ui.Button(c, i18n.Text("chat.identifyAgain")).Small().Primary().Disabled(w.busy).Clicked() {
					d.retry("")
				}
				if ui.Button(c, i18n.Text("chat.pickRecentConversation")).Small().Disabled(w.busy).Clicked() {
					d.showRecent = !d.showRecent
				}
			}, layout.Gap(8))
			if d.showRecent {
				if len(d.recent) == 0 {
					ui.Text(c, i18n.Text("codexIdentification.empty")).Secondary()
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
