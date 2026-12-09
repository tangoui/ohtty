package window

import (
	"regexp"
	"slices"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/editor"
	"github.com/tangoui/tango/ui/editor/buffer"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

type workspaceFind struct {
	open, replace, focus, changed bool
	query, replacement            string
	version                       uint64
	matches                       [][]int
}

func (w *Window) showWorkspaceFind(replace bool) {
	f := &w.inspection.files
	if f.doc().text == nil || f.doc().name == "" || f.doc().diffOpen || f.workspaceSearch.fullOpen || f.workspaceSearch.quickOpen {
		return
	}
	if replace && !f.documentWritable() {
		return
	}
	f.doc().markdown = false
	find := &f.doc().find
	find.open, find.replace, find.focus, find.changed = true, replace, true, true
	w.invalidate()
}

func (w *Window) workspaceFindWidget(c *ui.Context, view *editor.ViewW) {
	f := &w.inspection.files
	find := &f.doc().find
	if !find.open {
		return
	}
	view.MountFind(func() {
		ui.Column(c, func() {
			ui.Row(c, func() {
				label := i18n.Text("fileWorkspace.find")
				input := ui.Input(c, &find.query).A11yLabel(label).Placeholder(label).Size(ui.Small).
					Layout(layout.Fill(), layout.MinW(0))
				if find.focus {
					input.Focus()
					find.focus = false
				}
				if input.Changed() {
					find.changed = true
				}
				find.refresh(f.doc().text)
				if input.Submitted() {
					find.selectMatch(f.doc().text, 1)
				}
				if ui.IconButton(c, lucide.ChevronUp, i18n.Text("fileWorkspace.previousMatch")).Size(24, 14).Clicked() {
					find.selectMatch(f.doc().text, -1)
				}
				if ui.IconButton(c, lucide.ChevronDown, i18n.Text("fileWorkspace.nextMatch")).Size(24, 14).Clicked() {
					find.selectMatch(f.doc().text, 1)
				}
				if ui.IconButton(c, lucide.X, i18n.Text("fileWorkspace.closeFind")).Size(24, 14).Clicked() || input.Focused() && c.Escape() {
					find.open = false
					f.doc().text.SetDecorations("workspace-find", nil)
					c.SetFocus(view.Box().ID())
				}
			}, layout.Middle(), layout.Gap(4))
			if find.replace && f.documentWritable() {
				ui.Row(c, func() {
					label := i18n.Text("fileWorkspace.replacement")
					input := ui.Input(c, &find.replacement).Placeholder(label).A11yLabel(label).Size(ui.Small).
						Layout(layout.Fill(), layout.MinW(0))
					replaceOne := ui.Button(c, i18n.Text("fileWorkspace.replace")).Small().Disabled(len(find.matches) == 0).Clicked()
					if replaceOne || input.Submitted() {
						find.replaceMatches(f.doc().text, false)
						c.Invalidate()
					}
					if ui.Button(c, i18n.Text("fileWorkspace.replaceAll")).Small().Disabled(len(find.matches) == 0).Clicked() {
						find.replaceMatches(f.doc().text, true)
						c.Invalidate()
					}
				}, layout.Middle(), layout.Gap(4))
			}
			if find.query != "" {
				ui.Text(c, i18n.Text("fileWorkspace.findCount", "count", len(find.matches))).Secondary().Size(c.Theme.FontSizeSM)
			}
		}, layout.Self(layout.AlignStretch), layout.Pad(7), layout.Gap(5))
	})
}

func (f *workspaceFind) refresh(state *editor.State) {
	snapshot := state.Snapshot()
	if !f.changed && f.version == snapshot.Version() {
		return
	}
	f.changed, f.version, f.matches = false, snapshot.Version(), nil
	if f.query != "" {
		expression := regexp.MustCompile("(?i:" + regexp.QuoteMeta(f.query) + ")")
		f.matches = expression.FindAllStringIndex(snapshot.Slice(0, snapshot.Len()), -1)
	}
	color, _ := state.Theme.Color("editor.findMatchHighlightBackground")
	highlight := &editor.DecorationOptions{Background: color}
	decorations := make([]editor.Decoration, 0, min(len(f.matches), 3000))
	for _, match := range f.matches[:cap(decorations)] {
		decorations = append(decorations, editor.Decoration{Start: match[0], End: match[1], Options: highlight})
	}
	state.SetDecorations("workspace-find", decorations)
}

func (f *workspaceFind) selectMatch(state *editor.State, direction int) []int {
	if len(f.matches) == 0 {
		return nil
	}
	caret := state.Primary()
	offset := caret.Head
	if direction < 0 {
		offset = min(caret.Anchor, caret.Head)
	}
	index := slices.IndexFunc(f.matches, func(match []int) bool { return match[0] >= offset })
	if index < 0 {
		index = len(f.matches)
	}
	if direction < 0 {
		index--
	}
	match := f.matches[(index+len(f.matches))%len(f.matches)]
	state.SetSelections([]editor.Selection{{Anchor: match[0], Head: match[1]}})
	state.RevealLine(state.Snapshot().LineOf(match[0]), editor.RevealCenter)
	return match
}

func (f *workspaceFind) replaceMatches(state *editor.State, all bool) {
	f.refresh(state)
	matches := f.matches
	if !all {
		caret := state.Primary()
		index := slices.IndexFunc(matches, func(match []int) bool { return match[0] == caret.Anchor && match[1] == caret.Head })
		if index >= 0 {
			matches = matches[index : index+1]
		} else if next := f.selectMatch(state, 1); next != nil {
			matches = [][]int{next}
		}
	}
	if len(matches) == 0 {
		return
	}
	edits := make([]buffer.Edit, 0, len(matches))
	for _, match := range matches {
		edits = append(edits, buffer.Edit{Start: match[0], End: match[1], Text: f.replacement})
	}
	caret := matches[0][0] + len(f.replacement)
	_ = state.Edit(edits, editor.Selection{Anchor: caret, Head: caret})
	f.refresh(state)
}
