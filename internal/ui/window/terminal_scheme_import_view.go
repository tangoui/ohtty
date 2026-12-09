package window

import (
	"strconv"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/tango/sys/dialog"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

func (w *Window) pickTerminalScheme() {
	w.appearanceView.importError = ""
	w.manager.app.Post(func() {
		paths, err := dialog.Open(w.manager.app, dialog.FileOptions{
			Parent: w.surface, Title: i18n.Text("scheme.importTitle"), ShowHidden: true,
		})
		if err != nil {
			w.appearanceView.importError = err.Error()
			w.invalidate()
			return
		}
		if len(paths) != 1 {
			return
		}
		go func() {
			schemes, err := readTerminalSchemes(paths[0])
			w.post(func() {
				if err != nil {
					w.appearanceView.importError = i18n.ErrorText(i18n.Current(), err)
					return
				}
				if len(schemes) == 1 {
					w.importTerminalScheme(schemes[0], w.appearanceDarkSlot(w.currentTerminalDark()))
					return
				}
				w.appearanceView.imported, w.appearanceView.importIndex = schemes, "0"
				w.appearanceView.importDismiss = draftDismiss{}
			})
		}()
	})
}

func (w *Window) drawTerminalSchemeImport(c *ui.Context, dark bool) {
	panel := &w.appearanceView
	if len(panel.imported) == 0 {
		return
	}
	open := true
	view := adaptiveModal(c, &open, i18n.Text("scheme.chooseImport"), detailWidth).OkText(i18n.Text("scheme.import")).CancelText(i18n.Text("hooks.cancel"))
	scrollModalBody(c, view, true, func() {
		options := make([]ui.Option, 0, len(panel.imported))
		for index, scheme := range panel.imported {
			options = append(options, ui.Option{Label: scheme.Name, Value: strconv.Itoa(index)})
		}
		ui.Column(c, func() {
			dismissibleSelect(c, func() *ui.SelectW {
				return ui.Select(c, &panel.importIndex, options).A11yLabel(i18n.Text("scheme.fileSchemes"))
			})
			index, _ := strconv.Atoi(panel.importIndex)
			if index >= 0 && index < len(panel.imported) {
				terminalSchemePreview(c, panel.imported[index], 1, "")
			}
		}, layout.Gap(8))
	})
	panel.importDismiss.finish(c, &open, view.Cancelled(), panel.importIndex != "0")
	if view.Ok() && !view.Cancelled() {
		index, _ := strconv.Atoi(panel.importIndex)
		if index >= 0 && index < len(panel.imported) {
			w.importTerminalScheme(panel.imported[index], dark)
		}
		panel.imported = nil
	} else if !open {
		panel.imported = nil
	}
}

func (w *Window) importTerminalScheme(scheme terminalScheme, dark bool) {
	prefs := w.terminalAppearance()
	prefs.Custom = putTerminalScheme(prefs.Custom, scheme)
	if dark {
		prefs.DarkID = scheme.ID
	} else {
		prefs.LightID = scheme.ID
	}
	w.appearanceView.filter = ""
	w.setTerminalAppearance(prefs, prefs.WindowFollows)
}
