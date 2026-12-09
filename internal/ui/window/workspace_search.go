package window

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
)

type workspaceSearchQuery struct {
	query                    string
	matches                  []ipc.FileMatch
	due                      time.Time
	loading, limited, submit bool
	problem                  string
}

type workspaceSearchView struct {
	filter, content               workspaceSearchQuery
	quick                         quickOpenView
	directory                     string
	quickOpen, fullOpen, focus    bool
	respectCase, wholeWord, regex bool
}

func (w *Window) hasWorkspaceSearch() bool {
	return w.client != nil && w.client.Welcome.Capabilities&ipc.WorkspaceSearchV1 != 0
}

func (w *Window) workspaceSearchRequest(key string, query *workspaceSearchQuery, request ipc.InspectionRequest, names bool) {
	f := &w.inspection.files
	query.matches, query.problem, query.limited = nil, "", false
	query.loading = request.Query != ""
	query.due = time.Time{}
	w.inspection.cancelCalls(key)
	if !query.loading {
		return
	}
	request.Root, request.UsePinnedRoot = f.root.Path, f.source.pinned
	request.UseSessionDir, request.HideDotfiles = !f.source.follow, !f.source.showHidden
	op := "findInFiles"
	if names {
		op = "findFileNames"
	}
	w.requestInspectionProgress(key, ipc.Control{Op: op, PaneID: f.source.pane, Inspect: request}, func(matches []ipc.FileMatch) {
		query.matches = append(query.matches, matches...)
		if names {
			rankWorkspaceNames(query.matches, request.Query)
		}
	}, func(reply inspectionReply) {
		query.loading = false
		if reply.err != nil {
			query.problem = i18n.Text("fileWorkspace.searchFailed", "error", reply.err)
		} else if result := reply.data.Search; result != nil {
			query.matches, query.limited = result.Matches, result.Limited
			if names {
				rankWorkspaceNames(query.matches, request.Query)
			}
		}
	})
}

func rankWorkspaceNames(matches []ipc.FileMatch, query string) {
	query = strings.ToLower(query)
	score := func(match ipc.FileMatch) int {
		name := strings.ToLower(match.Text)
		switch {
		case name == query:
			return 0
		case strings.HasPrefix(name, query):
			return 1
		case strings.Contains(name, query):
			return 2
		}
		return 3
	}
	slices.SortStableFunc(matches, func(a, b ipc.FileMatch) int {
		if result := cmp.Compare(score(a), score(b)); result != 0 {
			return result
		}
		return cmp.Compare(len(a.Path), len(b.Path))
	})
}

func (w *Window) workspaceNameInput(c *ui.Context, key, label string, state *workspaceSearchQuery, focus bool, opts ...layout.Option) *ui.InputW {
	f := &w.inspection.files
	if len(opts) == 0 {
		opts = []layout.Option{layout.Self(layout.AlignStretch), layout.Shrink(0), layout.MinW(0)}
	}
	field := workspaceNameField(c, label, state, opts...)
	if focus {
		field.Focus()
	}
	w.updateWorkspaceNameSearch(c, key, state, field.Changed(), f)
	return field
}

func (w *Window) updateWorkspaceNameSearch(c *ui.Context, key string, state *workspaceSearchQuery, changed bool, f *fileInspection) {
	if changed {
		w.inspection.cancelCalls(key)
		state.resetMatches()
		if strings.TrimSpace(state.query) != "" {
			state.due = c.Now().Add(120 * time.Millisecond)
		}
	}
	if !state.due.IsZero() && f.root.Path != "" {
		if c.Now().Before(state.due) {
			c.WakeAt(state.due)
		} else {
			w.workspaceSearchRequest(key, state, ipc.InspectionRequest{
				Query: strings.TrimSpace(state.query), RespectIgnore: f.source.ignore,
			}, true)
		}
	}
}

// workspaceFilterHeight matches the 28 pt "View" trigger and icon buttons of
// the files header, so the filter does not stand taller than its row.
const workspaceFilterHeight = 28

func workspaceNameField(c *ui.Context, label string, state *workspaceSearchQuery, opts ...layout.Option) *ui.InputW {
	return ui.Input(c, &state.query).Prefix(lucide.Search).Size(ui.Small).Placeholder(label).
		A11yLabel(label).Layout(opts...)
}

// compactFilter draws body with inputs at the header's control height and
// the small UI font.
func compactFilter(c *ui.Context, body func()) {
	th := *c.Theme
	th.ControlHeightSM = workspaceFilterHeight
	th.Components.Input.InputFontSizeSM = c.Theme.FontSizeSM
	ui.ConfigProvider(c).Theme(&th).Body(body)
}

func (s *workspaceSearchQuery) resetMatches() {
	s.matches, s.problem, s.limited, s.loading, s.submit, s.due = nil, "", false, false, false, time.Time{}
}

func (s *workspaceSearchQuery) submittedMatch(submitted bool) (ipc.FileMatch, bool) {
	s.submit = s.submit || submitted
	if !s.submit || s.loading || !s.due.IsZero() {
		return ipc.FileMatch{}, false
	}
	s.submit = false
	if len(s.matches) == 0 {
		return ipc.FileMatch{}, false
	}
	return s.matches[0], true
}

// workspaceFileFilterInput renders the name filter in the files header.
func (w *Window) workspaceFileFilterInput(c *ui.Context) {
	f := &w.inspection.files
	if !w.hasWorkspaceSearch() && !f.showingOnlyChanges() {
		return
	}
	state := &f.workspaceSearch.filter
	label := i18n.Text("fileWorkspace.filter")
	opts := []layout.Option{layout.W(200), layout.Shrink(1), layout.MinW(120)}
	compactFilter(c, func() { w.drawWorkspaceFileFilter(c, f, state, label, opts) })
}

func (w *Window) drawWorkspaceFileFilter(c *ui.Context, f *fileInspection, state *workspaceSearchQuery, label string, opts []layout.Option) {
	if f.showingOnlyChanges() {
		if workspaceNameField(c, label, state, opts...).Submitted() {
			for _, row := range f.changedFileRows(state.query) {
				if row.node.IsLeaf {
					w.openFileTreeItem(row.node.Key)
					break
				}
			}
		}
		return
	}
	field := w.workspaceNameInput(c, "files:name-filter", label, state, false, opts...)
	if match, ok := state.submittedMatch(field.Submitted()); ok {
		w.openWorkspaceSearchMatch(match)
	}
}

// workspaceFileFilter shows filter results in place of the tree while a
// filter is typed.
func (w *Window) workspaceFileFilter(c *ui.Context) bool {
	if !w.hasWorkspaceSearch() {
		return false
	}
	state := &w.inspection.files.workspaceSearch.filter
	if strings.TrimSpace(state.query) == "" {
		return false
	}
	workspaceSearchStatus(c, state)
	ui.Scroll(c, func() {
		w.workspaceNameResults(c, state.matches)
	}, layout.Fill(), layout.MinW(0), layout.MinH(0))
	return true
}

func (w *Window) workspaceNameResults(c *ui.Context, matches []ipc.FileMatch) bool {
	for _, match := range matches {
		var activated bool
		ui.Key(c, string(match.Path), func() {
			activated = workspaceSearchRow(c, inspectLabel(string(match.Path)), func() {
				ui.RichText(c, workspaceHighlight(match)...).Size(c.Theme.FontSizeSM).Layout(layout.MinW(0))
				if match.Text != string(match.Path) {
					ui.Text(c, inspectLabel(string(match.Path))).Size(c.Theme.FontSizeSM).Secondary().Ellipsis().NoWrap()
				}
			})
		})
		if activated {
			w.openWorkspaceSearchMatch(match)
			return true
		}
	}
	return false
}

func (w *Window) showWorkspaceFullSearch(directory string) {
	f := &w.inspection.files
	w.inspection.cancelCalls("files:full-search")
	f.workspaceSearch.fullOpen, f.workspaceSearch.focus = true, true
	f.workspaceSearch.directory = directory
	f.workspaceSearch.content = workspaceSearchQuery{}
	w.invalidate()
}

func (w *Window) workspaceFullSearch(c *ui.Context) {
	s := &w.inspection.files.workspaceSearch
	state := &s.content
	closeSearch := func() {
		w.inspection.cancelCalls("files:full-search")
		s.fullOpen = false
		c.Invalidate()
	}
	run := func() {
		w.workspaceSearchRequest("files:full-search", state, ipc.InspectionRequest{
			Path: []byte(s.directory), Query: state.query, RespectIgnore: true,
			SearchCase: s.respectCase, SearchWholeWord: s.wholeWord, SearchRegex: s.regex,
		}, false)
	}
	label := i18n.Text("fileWorkspace.fullSearch")
	scope := s.directory
	if scope == "." {
		scope = i18n.Text("fileWorkspace.rootScope")
	}
	ui.Text(c, i18n.Text("fileWorkspace.searchScope", "path", inspectLabel(scope))).Secondary().NoWrap().Ellipsis()
	ui.Row(c, func() {
		field := ui.Input(c, &state.query).Prefix(lucide.Search).Placeholder(label).A11yLabel(label).
			Size(ui.Small).Layout(layout.Fill(), layout.MinW(0))
		if s.focus {
			field.Focus()
			s.focus = false
		}
		if field.Submitted() {
			run()
		}
		if state.loading {
			if ui.Button(c, i18n.Text("fileWorkspace.stopSearch")).Small().Clicked() {
				w.inspection.cancelCalls("files:full-search")
				state.loading = false
			}
		} else if ui.Button(c, i18n.Text("fileWorkspace.search")).Small().Clicked() {
			run()
		}
		if ui.IconButton(c, lucide.X, i18n.Text("fileWorkspace.closeSearch")).Size(24, 14).Clicked() || field.Focused() && c.Escape() {
			closeSearch()
		}
	}, layout.Middle(), layout.Gap(6))
	ui.Row(c, func() {
		workspaceSearchToggle(c, "Aa", i18n.Text("fileWorkspace.matchCase"), &s.respectCase)
		workspaceSearchToggle(c, "ab", i18n.Text("fileWorkspace.wholeWord"), &s.wholeWord)
		workspaceSearchToggle(c, ".*", i18n.Text("fileWorkspace.regex"), &s.regex)
	}, layout.Gap(4))
	workspaceSearchStatus(c, state)
	ui.Scroll(c, func() {
		var previous string
		for _, match := range state.matches {
			name := string(match.Path)
			if name != previous {
				ui.Text(c, inspectLabel(name)).Secondary().NoWrap().Ellipsis().Layout(layout.PadVH(5, 4))
				previous = name
			}
			number := strconv.Itoa(match.Line)
			if workspaceSearchRow(c, inspectLabel(name)+":"+number+" "+inspectLabel(match.Text), func() {
				ui.Row(c, func() {
					ui.Text(c, number).Secondary().Size(c.Theme.FontSizeSM).NoWrap().Layout(layout.MinW(30))
					ui.RichText(c, workspaceHighlight(match)...).Size(c.Theme.FontSizeSM).Layout(layout.MinW(0))
				}, layout.Gap(6), layout.AlignItems(layout.AlignStart))
			}) {
				closeSearch()
				w.openWorkspaceSearchMatch(match)
				break
			}
		}
	}, layout.Fill(), layout.MinH(0), layout.MinW(0))
}

func workspaceSearchToggle(c *ui.Context, text, label string, value *bool) {
	button := ui.Button(c, text).Small().A11yLabel(label)
	if *value {
		button.Primary()
	}
	if button.Clicked() {
		*value = !*value
		c.Invalidate()
	}
}

func workspaceSearchRow(c *ui.Context, label string, body func()) bool {
	box := ui.Column(c, body, layout.Self(layout.AlignStretch), layout.MinW(0), layout.PadVH(5, 8)).
		Semantics(a11y.RoleButton, label).A11yKeyboard().Radius(5)
	action := box.Focusable(input.CursorPointer)
	if action.Hovered || action.Focused {
		box.Bg(c.Theme.ItemHoverBg)
	}
	return action.Clicked
}

func workspaceHighlight(match ipc.FileMatch) []ui.Span {
	var spans []ui.Span
	offset := 0
	for _, bound := range match.Ranges {
		if bound.Start < offset || bound.End <= bound.Start || bound.End > len(match.Text) {
			continue
		}
		if bound.Start > offset {
			spans = append(spans, ui.Span{Text: inspectLabel(match.Text[offset:bound.Start])})
		}
		spans = append(spans, ui.Span{Text: inspectLabel(match.Text[bound.Start:bound.End]), Mark: true, Bold: true})
		offset = bound.End
	}
	if offset < len(match.Text) {
		spans = append(spans, ui.Span{Text: inspectLabel(match.Text[offset:])})
	}
	return spans
}

func workspaceSearchStatus(c *ui.Context, query *workspaceSearchQuery) {
	switch {
	case query.problem != "":
		ui.Text(c, query.problem).Secondary().Ellipsis().Layout(layout.PadVH(4, 4))
	case query.loading:
		ui.Text(c, i18n.Text("fileWorkspace.searching")).Secondary().Layout(layout.PadVH(4, 4))
	case query.limited:
		ui.Text(c, i18n.Text("fileWorkspace.searchLimit")).Secondary().Layout(layout.PadVH(4, 4))
	case query.query != "" && len(query.matches) == 0 && query.due.IsZero():
		ui.Text(c, i18n.Text("fileWorkspace.noMatches")).Secondary().Layout(layout.PadVH(4, 4))
	}
}

func (w *Window) openWorkspaceSearchMatch(match ipc.FileMatch) {
	name := string(match.Path)
	w.chooseWorkspaceFile(name, match.Line)
}
