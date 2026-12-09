package window

import (
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/pmezard/go-difflib/difflib"
	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/hookconfig"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/editor"
	"github.com/tangoui/tango/ui/editor/diffview"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

type configPreview struct {
	files  []configPreviewFile
	backup string
}

type configPreviewFile struct {
	change                       hookconfig.Change
	path                         string
	added, deleted, visibleLines int
	longestRemovedLine           int
	collapsed                    bool
	diff                         *diffview.State
	oneSide                      *editor.State
}

func newConfigPreview(changes []hookconfig.Change, home, backup string) configPreview {
	p := configPreview{backup: backup}
	for _, change := range changes {
		file := configPreviewFile{change: change, path: shortenPreviewPath(change.Path, home)}
		before := previewLines(change.Before)
		after := previewLines(change.After)
		for _, group := range difflib.NewMatcher(before, after).GetGroupedOpCodes(3) {
			for _, op := range group {
				if op.Tag == 'e' {
					file.visibleLines += op.J2 - op.J1
				} else {
					file.added += op.J2 - op.J1
					file.deleted += op.I2 - op.I1
					for _, line := range before[op.I1:op.I2] {
						file.longestRemovedLine = max(file.longestRemovedLine, utf8.RuneCountInString(line))
					}
				}
			}
		}
		file.visibleLines += file.added + file.deleted
		p.files = append(p.files, file)
	}
	return p
}

func previewLines(content []byte) []string {
	var lines []string
	for line := range strings.SplitAfterSeq(string(content), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func shortenPreviewPath(path, home string) string {
	if home == "" || !filepath.IsAbs(path) {
		return path
	}
	rel, err := filepath.Rel(home, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	if rel == "." {
		return "~"
	}
	return "~/" + filepath.ToSlash(rel)
}

func hookPreviewSummary(lang i18n.Language, id agent.ID, undo bool, paths []string) string {
	item, _ := agent.Lookup(id)
	if len(paths) == 1 {
		key := "hooks.previewInstall"
		switch {
		case id == "kimi" && undo:
			key = "hooks.previewKimiRemove"
		case id == "kimi":
			key = "hooks.previewKimiInstall"
		case undo:
			key = "hooks.previewRemove"
		}
		return i18n.T(lang, key, "agent", item.Name, "path", paths[0])
	}
	key := "hooks.previewInstallFiles"
	if undo {
		key = "hooks.previewRemoveFiles"
	}
	return i18n.T(lang, key, "agent", item.Name, "count", len(paths))
}

func configPreviewSummary(c *ui.Context, id agent.ID, summary, path string) {
	item, _ := agent.Lookup(id)
	ui.Column(c, func() {
		ui.Row(c, func() {
			agentBadge(c, id, 26)
			ui.Text(c, item.Name).Size(15).Weight(text.Semibold)
		}, layout.Middle(), layout.Gap(8))
		label := func() { ui.Text(c, summary).Secondary().Layout(layout.MinW(0)) }
		if path != "" {
			ui.Tooltip(c, path, label).Arrow(true).Box.Style(layout.MinW(0))
		} else {
			label()
		}
	}, layout.Stretch(), layout.Gap(7))
}

func (p *configPreview) close() {
	for _, file := range p.files {
		if file.diff != nil {
			file.diff.Close()
		}
		if file.oneSide != nil {
			file.oneSide.Close()
		}
	}
	*p = configPreview{}
}

func (p *configPreview) body(c *ui.Context, backupKey string) {
	if p.backup != "" {
		home, _ := os.UserHomeDir()
		path := shortenPreviewPath(p.backup, home)
		if path == p.backup {
			path = "…/" + filepath.Base(filepath.Dir(p.backup)) + "/" + filepath.Base(p.backup)
		}
		ui.Tooltip(c, p.backup, func() {
			ui.Text(c, i18n.Text(backupKey, "path", path+"/…")).Size(12).Secondary().Layout(layout.MinW(0))
		}).Arrow(true).Box.Style(layout.MinW(0))
	}
	for i := range p.files {
		file := &p.files[i]
		ui.Key(c, file.change.Path, func() { file.render(c, len(p.files) > 1) })
	}
}

func (f *configPreviewFile) render(c *ui.Context, multiple bool) {
	name := filepath.Base(f.change.Path)
	ui.Column(c, func() {
		ui.Row(c, func() {
			if multiple {
				glyph, label := lucide.ChevronDown, "hooks.previewCollapseFile"
				if f.collapsed {
					glyph, label = lucide.ChevronRight, "hooks.previewExpandFile"
				}
				if ui.IconButton(c, glyph, i18n.Text(label, "file", name)).Size(24, 14).Clicked() {
					f.collapsed = !f.collapsed
				}
			}
			ui.Tooltip(c, f.change.Path, func() {
				ui.Text(c, name).Weight(text.Semibold).NoWrap().Ellipsis()
			}).Arrow(true).Box.Style(layout.MinW(0))
			ui.Div(c, layout.Grow(1))
			gitLineCounts(c, f.added, f.deleted)
		}, layout.Middle(), layout.Gap(8), layout.PadVH(6, 10))
		if f.collapsed {
			return
		}
		if key := f.createsOrRemovesFile(); key != "" || multiple {
			ui.Column(c, func() {
				if key != "" {
					ui.Text(c, i18n.Text(key)).Size(12).Secondary()
				}
				if multiple {
					ui.Tooltip(c, f.change.Path, func() {
						ui.Text(c, f.path).Size(12).Secondary().NoWrap().Ellipsis().Layout(layout.MinW(0))
					}).Arrow(true).Box.Style(layout.MinW(0))
				}
			}, layout.Stretch(), layout.Gap(2), layout.PadVH(3, 10))
		}
		f.renderDiff(c, name)
	}, layout.Stretch()).Bg(c.Theme.BgContainer).Border(1, c.Theme.BorderSecondary).Radius(8).Clip()
}

func (f *configPreviewFile) createsOrRemovesFile() string {
	if f.change.CreatesFile() {
		return "hooks.previewCreatesFile"
	}
	if f.change.RemovesFile() {
		return "hooks.previewRemovesFile"
	}
	return ""
}

func (f *configPreviewFile) renderDiff(c *ui.Context, name string) {
	height := float32(min(260, max(74, 24+f.visibleLines*18)))
	// Tango models contain one row even when empty. Show the populated side
	// directly so creating or emptying a file adds no phantom diff row.
	if len(f.change.Before) == 0 || len(f.change.After) == 0 {
		f.renderOneSide(c, name, height)
		return
	}
	th := inspectionEditorTheme(c)
	if f.diff == nil {
		left := editor.NewModel(name, string(f.change.Before), nil)
		right := editor.NewModel(name, string(f.change.After), nil)
		f.diff = diffview.New(left, right, th)
		f.diff.Options.UseInlineWhenSpaceIsLimited = false
		f.diff.Options.DiffWordWrap = editor.WrapOn
		f.diff.Options.RenderOverviewRuler = false
		f.diff.Options.RenderMarginRevertIcon = false
		f.diff.Options.HideUnchangedRegions.Enabled = true
		previewEditorOptions(f.diff.Modified)
	}
	if _, ready := f.diff.Result(); ready {
		f.diff.Options.IgnoreTrimWhitespace = false
	}
	f.diff.Original.Theme, f.diff.Modified.Theme = th, th
	f.diff.Options.Mode = diffview.Inline
	// Tango's inline deletion rows do not wrap. Give long deleted text its
	// own editor so the entire original remains readable in a narrow dialog.
	const monoAdvance = 8
	if float32(f.longestRemovedLine*monoAdvance) > detailWidth.fit(c.Size().W)-100 {
		f.diff.Options.Mode = diffview.SideBySide
		ui.Row(c, func() {
			ui.Text(c, i18n.Text("git.original")).Size(12).Secondary().Layout(layout.W(0), layout.Grow(1))
			ui.Text(c, i18n.Text("git.modified")).Size(12).Secondary().Layout(layout.W(0), layout.Grow(1))
		}, layout.PadVH(4, 10)).Bg(c.Theme.BgLayout)
	}
	diffview.View(c, f.diff).Labels(i18n.Text("git.original"), i18n.Text("git.modified")).
		Layout(layout.H(height), layout.MinW(0)).
		Box().Semantics(a11y.RoleGroup, i18n.Text("git.diff"))
}

func (f *configPreviewFile) renderOneSide(c *ui.Context, name string, height float32) {
	content, tone, label := f.change.After, c.Theme.Success.Base, "git.addedContent"
	if len(content) == 0 {
		content, tone, label = f.change.Before, c.Theme.Error.Base, "git.original"
	}
	th := inspectionEditorTheme(c)
	if f.oneSide == nil {
		f.oneSide = editor.NewState(strings.TrimSuffix(string(content), "\n"), name, th)
		previewEditorOptions(f.oneSide)
		f.oneSide.Options.WordWrap = editor.WrapOn
	}
	if f.oneSide.Theme != th || len(f.oneSide.Decorations("config-preview")) == 0 {
		f.oneSide.Theme = th
		snapshot := f.oneSide.Snapshot()
		bg := theme.Fade(tone, 0.16)
		f.oneSide.SetDecorations("config-preview", []editor.Decoration{
			editor.LineDecoration(snapshot, 0, snapshot.LineCount()-1, &editor.DecorationOptions{
				WholeLine: true, Background: bg, MarginBackground: bg,
			}),
		})
	}
	editor.View(c, f.oneSide).Layout(layout.H(height), layout.MinW(0)).
		Box().Semantics(a11y.RoleTextbox, i18n.Text(label)).A11yState(a11y.ReadOnly)
}

func previewEditorOptions(state *editor.State) {
	state.Options.ReadOnly = true
	state.Options.FontSize = 12
	state.Options.LineNumbersMinChars = 3
	state.Options.RenderLineHighlight = editor.RenderLineHighlightNone
	state.Options.OverviewRulerLanes = 0
	state.Options.Minimap.Enabled = false
	state.Options.Folding = false
}
