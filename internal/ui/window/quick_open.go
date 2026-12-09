package window

import (
	"bytes"
	"path"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
)

const (
	quickOpenRecentLimit   = 10
	quickOpenModifiedLimit = 24
	quickOpenSearchKey     = "files:quick-open"
	quickOpenDefaultsKey   = "files:quick-open-defaults"
)

type quickOpenView struct {
	palette          paletteState
	search           workspaceSearchQuery
	modified         []ipc.FileMatch
	requested, ready bool
}

func (p *inspectionPreference) rememberOpenedFile(root, name string) {
	if root == "" || name == "" {
		return
	}
	previous := p.recentFiles(root, true)
	p.RecentFileRoot = root
	p.RecentFiles = [][]byte{[]byte(name)}
	for _, file := range previous {
		if string(file) != name && len(p.RecentFiles) < quickOpenRecentLimit {
			p.RecentFiles = append(p.RecentFiles, file)
		}
	}
}

func (p inspectionPreference) recentFiles(root string, showHidden bool) [][]byte {
	if root == "" {
		return nil
	}
	files := p.RecentFiles
	if p.RecentFileRoot != root {
		files = nil
		if p.FileRoot == root && len(p.File) != 0 {
			files = [][]byte{p.File}
		}
	}
	if showHidden {
		return files[:min(len(files), quickOpenRecentLimit)]
	}
	return slices.DeleteFunc(slices.Clone(files[:min(len(files), quickOpenRecentLimit)]), func(file []byte) bool {
		return bytes.HasPrefix(file, []byte(".")) || bytes.Contains(file, []byte("/."))
	})
}

func (w *Window) showWorkspaceQuickOpen() {
	if w.hasWorkspaceSearch() {
		w.inspection.files.workspaceSearch.quickOpen = true
		w.invalidate()
	}
}

func (w *Window) workspaceQuickOpen(c *ui.Context) {
	f := &w.inspection.files
	s := &f.workspaceSearch
	if !s.quickOpen {
		w.inspection.cancelCalls(quickOpenSearchKey)
		w.inspection.cancelCalls(quickOpenDefaultsKey)
		s.quick = quickOpenView{}
		return
	}
	showPalette(c, &s.quickOpen, &s.quick.palette, paletteOptions{
		title:       i18n.Text("fileWorkspace.quickOpen"),
		placeholder: i18n.Text("fileWorkspace.quickOpen"),
		shortcut:    paletteShortcut("P"), resultRole: a11y.RoleButton,
		alternate: w.activeFileGroup() != nil,
		results: func(query string, changed bool) paletteResults {
			s.quick.search.query = query
			w.updateWorkspaceNameSearch(c, quickOpenSearchKey, &s.quick.search, changed, f)
			return w.quickOpenResults(c, f)
		},
		choose: func(key string, alternate bool) {
			mode := filePreviewTab
			if alternate {
				mode = fileFixedTab
			}
			w.openWorkspaceFile(key, 0, false, mode)
		},
	})
}

func (w *Window) quickOpenResults(c *ui.Context, f *fileInspection) paletteResults {
	quick := &f.workspaceSearch.quick
	q := &quick.search
	result := paletteResults{status: i18n.Text("fileWorkspace.noMatchingFiles")}
	if strings.TrimSpace(q.query) != "" {
		result.waiting = q.loading || !q.due.IsZero()
		switch {
		case q.problem != "":
			result.status = q.problem
		case result.waiting:
			result.status = i18n.Text("fileWorkspace.searching")
		}
		result.limited = q.limited
		for _, match := range q.matches {
			result.rows = append(result.rows, quickOpenRow(c, match, ""))
		}
		return result
	}
	if !quick.requested && f.root.Path != "" {
		quick.requested = true
		w.requestInspection(quickOpenDefaultsKey, ipc.Control{Op: "findFileNames", PaneID: f.source.pane, Inspect: ipc.InspectionRequest{
			Root: f.root.Path, UsePinnedRoot: f.source.pinned, UseSessionDir: !f.source.follow,
			RespectIgnore: f.source.ignore, HideDotfiles: !f.source.showHidden, RecentFiles: true, Limit: quickOpenModifiedLimit,
		}}, func(reply inspectionReply) {
			quick.ready = true
			if reply.err == nil && reply.data.Search != nil {
				quick.modified = reply.data.Search.Matches
				if quick.modified == nil {
					quick.modified = []ipc.FileMatch{}
				}
			}
		})
	}
	seen := map[string]bool{}
	add := func(match ipc.FileMatch, group string) {
		if !seen[string(match.Path)] {
			seen[string(match.Path)] = true
			result.rows = append(result.rows, quickOpenRow(c, match, group))
		}
	}
	for _, name := range w.inspectionPreference().recentFiles(f.root.Path, f.source.showHidden) {
		add(ipc.FileMatch{Path: name, Text: path.Base(string(name))}, i18n.Text("fileWorkspace.recentlyOpened"))
	}
	for _, match := range quick.modified {
		add(match, i18n.Text("fileWorkspace.recentlyModified"))
	}
	// Older daemons reject the empty search. Their directory listing is
	// still available and respects the same visibility preferences.
	if quick.ready && quick.modified == nil {
		if directory := f.directories["."]; directory != nil {
			for _, entry := range directory.Entries {
				if !entry.Dir {
					add(ipc.FileMatch{Path: entry.Name, Text: string(entry.Name)}, i18n.Text("fileWorkspace.currentDirectory"))
				}
				if len(result.rows) >= quickOpenModifiedLimit {
					break
				}
			}
		}
	}
	result.waiting = !quick.ready && f.directoryErrors["."] == ""
	if result.waiting {
		result.status = i18n.Text("fileWorkspace.searching")
	}
	return result
}

func quickOpenRow(c *ui.Context, match ipc.FileMatch, group string) paletteRow {
	name := string(match.Path)
	glyph, color := fileTypeIcon(name, c.Theme)
	directory := path.Dir(name)
	if directory == "." {
		directory = ""
	}
	row := paletteRow{value: name, label: inspectLabel(path.Base(name)), description: inspectLabel(directory),
		accessible: inspectLabel(name), group: group, icon: glyph, color: color, strong: true}
	if len(match.Ranges) != 0 {
		row.spans = workspaceHighlight(match)
	}
	return row
}
