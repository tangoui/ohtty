package window

import (
	"fmt"
	"path"
	"slices"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

type fileSearchView struct {
	directory, query, problem string
	open, focus, running      bool
	result                    *ipc.FileSearch
}

func (w *Window) canSearchFiles() bool {
	return w.client != nil && w.client.Welcome.Capabilities&ipc.FileSearchV1 != 0
}

func (w *Window) beginFileSearch(key string) {
	w.inspection.cancelCalls("files:search")
	w.inspection.files.search = fileSearchView{directory: key, open: true, focus: true}
	w.invalidate()
}

func (w *Window) fileSearchPanel(c *ui.Context) {
	f := &w.inspection.files
	s := &f.search
	closeSearch := func() {
		w.inspection.cancelCalls("files:search")
		*s = fileSearchView{}
		c.Invalidate()
	}
	ui.Text(c, i18n.Text("remote.findInNamedFolder", "path", inspectLabel(s.directory))).Secondary().NoWrap().Ellipsis()
	ui.Row(c, func() {
		field := ui.Input(c, &s.query).Prefix(lucide.Search).Size(ui.Small).A11yLabel(i18n.Text("remote.findFileContents")).Layout(layout.Fill(), layout.MinW(0))
		if s.focus {
			field.Focus()
			s.focus = false
		}
		clicked := ui.Button(c, i18n.Text("remote.find")).Small().Clicked()
		if field.Submitted() || clicked {
			s.running, s.result, s.problem = true, nil, ""
			w.requestInspection("files:search", ipc.Control{Op: "searchFiles", PaneID: f.source.pane, Inspect: ipc.InspectionRequest{
				Path: []byte(s.directory), Query: s.query, Root: f.root.Path, UsePinnedRoot: f.source.pinned,
				UseSessionDir: !f.source.follow, HideDotfiles: !f.source.showHidden,
			}}, func(reply inspectionReply) {
				s.running = false
				if reply.err != nil {
					s.problem = reply.err.Error()
					return
				}
				s.result = reply.data.Search
			})
		}
		if ui.IconButton(c, lucide.X, i18n.Text("remote.closeFileSearch")).Size(24, 14).Clicked() || field.Focused() && c.Escape() {
			closeSearch()
		}
	}, layout.Middle(), layout.Gap(5))
	switch {
	case s.running:
		inspectionEmpty(c, i18n.Text("remote.searching"))
	case s.problem != "":
		inspectionEmpty(c, s.problem)
	case s.result != nil:
		if s.result.Limited {
			inspectionEmpty(c, i18n.Text("remote.searchLimitReached"))
		} else if len(s.result.Matches) == 0 {
			inspectionEmpty(c, i18n.Text("remote.noMatches"))
		}
		ui.Scroll(c, func() {
			for _, match := range s.result.Matches {
				name := string(match.Path)
				label := fmt.Sprintf("%s:%d · %s", inspectLabel(name), match.Line, inspectLabel(match.Text))
				if ui.Button(c, label).Small().Text().Clicked() {
					closeSearch()
					for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
						if !slices.Contains(f.expanded, dir) {
							f.expanded = append(f.expanded, dir)
						}
						w.loadDirectory(dir)
					}
					f.fileRows = nil
					w.previewFileItem(name)
					f.previewLine = match.Line
					break
				}
			}
		}, layout.Fill(), layout.MinH(0))
	}
}
