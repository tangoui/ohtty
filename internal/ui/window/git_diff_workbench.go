package window

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"mime"
	"path/filepath"
	"strings"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/editor"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/input"
	"github.com/tangoui/tango/ui/layout"
)

type gitRawChangedRow struct {
	id   ipc.GitPatchLine
	text string
}

func gitRawChangedRows(patch []byte) [][]gitRawChangedRow {
	var hunks [][]gitRawChangedRow
	index := 0
	for line := range bytes.SplitSeq(patch, []byte{'\n'}) {
		if bytes.HasPrefix(line, []byte("@@ -")) {
			hunks = append(hunks, nil)
			index = 0
			continue
		}
		if len(hunks) == 0 || len(line) == 0 {
			continue
		}
		if bytes.HasPrefix(line, []byte("diff --git ")) {
			break
		}
		if line[0] == '+' || line[0] == '-' {
			n := len(hunks) - 1
			hunks[n] = append(hunks[n], gitRawChangedRow{id: ipc.GitPatchLine{Hunk: n, Line: index}, text: string(line)})
		}
		index++
	}
	return hunks
}

type gitWorkbenchEdit struct {
	state    *editor.State
	token    string
	conflict string
}

func (e *gitWorkbenchEdit) close() {
	if e.state != nil {
		e.state.Close()
	}
	*e = gitWorkbenchEdit{}
}

func (w *Window) gitWorkbenchDiff(c *ui.Context, sel gitSelection, g *gitInspection) {
	b := &g.workbench
	if b.edit.state != nil {
		w.gitWorkbenchEditor(c, sel)
		return
	}
	d := g.diff
	partial := d.PatchToken != "" && len(g.hunks) > 0 && len(sel.Previous) == 0 && !d.Truncated && !d.Binary
	staged := sel.Kind == ipc.StagedDiff
	canWrite := b.mode != "" && !b.busy
	ui.Row(c, func() {
		w.gitDiffLayout(c, sel)
		ui.Div(c, layout.Grow(1), layout.MinW(0))
		if !staged {
			if ui.Button(c, gitText("edit")).Icon(lucide.Pencil).Small().Text().Disabled(!canWrite || d.Binary).Clicked() {
				w.openGitWorkbenchEditor(sel)
			}
			if ui.Button(c, gitText("discard")).Small().Text().Disabled(!canWrite).Clicked() {
				w.discardGitChange(gitFileWrite(sel, ipc.GitDiscardFile))
			}
		}
	}, layout.Middle(), layout.Gap(6), layout.MinW(0), layout.Shrink(0))
	if d.Binary || d.Truncated {
		w.gitWorkbenchPreview(c, sel, d)
		return
	}
	if partial && b.mode != "" {
		w.gitPartialActions(c, sel, d, g)
	}
	if b.lineSelect && partial {
		w.gitLineSelection(c, g)
		return
	}
	w.showGitDiff(c, sel, g)
}

func (w *Window) gitPartialActions(c *ui.Context, sel gitSelection, diff *ipc.GitDiff, g *gitInspection) {
	b := &g.workbench
	stage := ipc.GitStageSelection
	if sel.Kind == ipc.StagedDiff {
		stage = ipc.GitUnstageSelection
	}
	ui.Row(c, func() {
		if ui.Button(c, gitText("selectLines")).Small().Text().Clicked() {
			b.lineSelect = !b.lineSelect
		}
		req := func(action ipc.GitWriteAction, lines bool) ipc.GitWriteRequest {
			r := gitFileWrite(sel, action)
			r.Token, r.Hunk = diff.PatchToken, g.hunkIndex
			if lines {
				for id := range b.selectedLines {
					r.Lines = append(r.Lines, id)
				}
			}
			return r
		}
		if ui.Button(c, gitActionLabel(stage)).Small().Text().Disabled(b.busy).Clicked() {
			w.requestGitWrite(req(stage, false), nil, nil)
		}
		if stage != ipc.GitUnstageSelection && ui.Button(c, gitText("discardSelection")).Small().Text().Disabled(b.busy).Clicked() {
			w.discardGitChange(req(ipc.GitDiscardSelection, false))
		}
		if len(b.selectedLines) > 0 {
			if ui.Button(c, gitText("applyLines")).Small().Text().Disabled(b.busy).Clicked() {
				w.requestGitWrite(req(stage, true), nil, nil)
			}
			if stage != ipc.GitUnstageSelection && ui.Button(c, gitText("discardLines")).Small().Text().Disabled(b.busy).Clicked() {
				w.discardGitChange(req(ipc.GitDiscardSelection, true))
			}
		}
	}, layout.H(29), layout.MinW(0), layout.Middle(), layout.Gap(3), layout.Shrink(0)).Clip()
}

func (w *Window) gitLineSelection(c *ui.Context, g *gitInspection) {
	b := &g.workbench
	var rows []gitRawChangedRow
	for _, hunk := range gitRawChangedRows(g.diff.Patch) {
		rows = append(rows, hunk...)
	}
	ui.VirtualList(c, len(rows), 26, func(i int) {
		row := rows[i]
		selected := b.selectedLines[row.id]
		ui.Row(c, func() {
			if ui.Checkbox(c, "", &selected).A11yLabel(inspectLabel(row.text)).Changed() {
				if selected {
					if b.selectedLines == nil {
						b.selectedLines = make(map[ipc.GitPatchLine]bool)
					}
					b.selectedLines[row.id] = true
				} else {
					delete(b.selectedLines, row.id)
				}
			}
			color := c.Theme.Success.Text
			if strings.HasPrefix(row.text, "-") {
				color = c.Theme.Error.Text
			}
			ui.Text(c, inspectLabel(row.text)).Color(color).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		}, layout.H(26), layout.Fill(), layout.Middle(), layout.PadVH(0, 6), layout.Gap(8)).Clip()
	}, layout.Fill(), layout.MinW(0), layout.MinH(0)).A11yLabel(gitText("selectLines"))
}

func (w *Window) openGitWorkbenchEditor(sel gitSelection) {
	key := gitRowKey(sel)
	w.requestGitWrite(gitFileWrite(sel, ipc.GitReadWorktree), nil, func(result ipc.GitWriteResult) {
		if key != gitRowKey(w.inspectionPreference().Git) || result.Status != ipc.GitWriteSuccess || !result.Exists {
			return
		}
		e := &w.inspection.git.workbench.edit
		e.close()
		e.state = editor.NewState(string(result.Data), string(sel.Path), nil)
		e.token = result.Token
	})
}

func (w *Window) gitWorkbenchEditor(c *ui.Context, sel gitSelection) {
	b := &w.inspection.git.workbench
	e := &b.edit
	e.state.Theme = inspectionEditorTheme(c)
	save := func(token string) {
		msg := e.state.Snapshot().TextWithEOL()
		w.requestGitWrite(ipc.GitWriteRequest{Action: ipc.GitSaveWorktree, Paths: [][]byte{sel.Path}, Token: token, Confirmed: e.conflict != ""}, []byte(msg), func(result ipc.GitWriteResult) {
			if e.state == nil || gitRowKey(w.inspectionPreference().Git) != gitRowKey(sel) {
				return
			}
			if result.Status == ipc.GitWriteConflict {
				e.conflict = result.Token
			} else if result.Status == ipc.GitWriteSuccess {
				e.close()
				w.loadDiff(sel)
			}
		})
	}
	ui.Row(c, func() {
		ui.Text(c, inspectLabel(string(sel.Path))).NoWrap().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
		if ui.Button(c, gitText("cancel")).Small().Text().Clicked() {
			e.close()
		}
		if ui.Button(c, gitText("save")).Small().Primary().Disabled(b.busy).Clicked() && e.state != nil {
			save(e.token)
		}
	}, layout.Middle(), layout.Gap(4), layout.Shrink(0))
	if e.state == nil {
		return
	}
	if e.conflict != "" {
		ui.Row(c, func() {
			ui.Text(c, gitText("fileChanged")).Secondary().Ellipsis().Layout(layout.Grow(1), layout.MinW(0))
			if ui.Button(c, gitText("reload")).Small().Disabled(b.busy).Clicked() {
				w.openGitWorkbenchEditor(sel)
			}
			if ui.Button(c, gitText("overwrite")).Small().Disabled(b.busy).Clicked() {
				save(e.conflict)
			}
		}, layout.Middle(), layout.Gap(6), layout.Shrink(0))
	}
	box := editor.View(c, e.state).Layout(layout.Fill(), layout.MinH(0)).Box().Semantics(a11y.RoleTextbox, gitText("editor"))
	for _, event := range c.KeysFor(box.ID()) {
		if event.Down && event.Key == input.KeyS && (event.Mods.Has(input.ModMeta) || event.Mods.Has(input.ModCtrl)) && !b.busy {
			save(e.token)
		}
	}
}

type gitWorkbenchPreviewSide struct {
	data        []byte
	size        int64
	token, mime string
	image       image.Image
	started     bool
	done        bool
}

type gitWorkbenchPreview struct {
	before, after gitWorkbenchPreviewSide
	overlay       bool
}

func (w *Window) gitWorkbenchPreview(c *ui.Context, sel gitSelection, diff *ipc.GitDiff) {
	ui.Text(c, inspectLabel(string(sel.Path))).NoWrap().Ellipsis().Layout(layout.MinW(0))
	preview := &w.inspection.git.workbench.preview
	ui.Text(c, gitText("size", "before", diff.BeforeSize, "after", diff.AfterSize)).Size(c.Theme.FontSizeSM).Secondary()
	isImage := strings.HasPrefix(mime.TypeByExtension(filepath.Ext(string(sel.Path))), "image/")
	if diff.Binary && !isImage {
		inspectionPlaceholder(c, lucide.File, gitText("binary"))
		return
	}
	if isImage && preview.before.image != nil && preview.after.image != nil {
		ui.Checkbox(c, gitText("overlay"), &preview.overlay)
		if preview.overlay {
			combined := overlayGitImages(preview.before.image, preview.after.image)
			ui.Image(c, combined).Fit("contain").Layout(layout.Fill(), layout.MinH(0), layout.MinW(0))
			return
		}
	}
	ui.Row(c, func() {
		w.gitWorkbenchPreviewSide(c, sel, "before", diff.BeforeSize, &preview.before, isImage)
		w.gitWorkbenchPreviewSide(c, sel, "after", diff.AfterSize, &preview.after, isImage)
	}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.Gap(8))
}

func overlayGitImages(before, after image.Image) image.Image {
	size := before.Bounds().Intersect(after.Bounds())
	dst := image.NewRGBA(size)
	draw.Draw(dst, size, before, size.Min, draw.Src)
	draw.DrawMask(dst, size, after, size.Min, image.NewUniform(color.Alpha{A: 128}), image.Point{}, draw.Over)
	return dst
}

func (w *Window) gitWorkbenchPreviewSide(c *ui.Context, sel gitSelection, side string, size int64, preview *gitWorkbenchPreviewSide, isImage bool) {
	ui.Column(c, func() {
		ui.Text(c, gitText(side)).Secondary()
		if size <= 0 {
			return
		}
		if !preview.done && ui.Button(c, gitText("preview")).Small().
			Disabled(w.inspection.requests["git:preview:"+side] != nil).Clicked() {
			w.loadGitWorkbenchPreview(sel, side, preview, isImage)
		}
		if img := preview.image; img != nil {
			ui.Image(c, img).Fit("contain").Layout(layout.Fill(), layout.MinW(0), layout.MinH(0))
		} else if preview.started && !isImage {
			ui.Scroll(c, func() {
				ui.Text(c, string(preview.data)).Layout(layout.MinW(0))
			}, layout.Fill(), layout.MinH(0))
		}
	}, layout.W(0), layout.Grow(1), layout.MinW(0), layout.MinH(0), layout.Gap(4)).Clip()
}

func (w *Window) loadGitWorkbenchPreview(sel gitSelection, side string, preview *gitWorkbenchPreviewSide, isImage bool) {
	req := ipc.InspectionRequest{Diff: sel.Kind, Path: sel.Path, Previous: sel.Previous, Commit: sel.Commit,
		GitPreviewSide: side, GitPreviewOffset: int64(len(preview.data)), GitPreviewToken: preview.token}
	w.requestInspection("git:preview:"+side, w.gitControl("gitDiff", req), func(reply inspectionReply) {
		if gitRowKey(sel) != gitRowKey(w.inspectionPreference().Git) {
			return
		}
		if reply.err != nil || reply.data.Diff == nil || reply.data.Diff.Preview == nil {
			*preview = gitWorkbenchPreviewSide{}
			w.inspection.git.workbench.problem = gitText("diffChanged")
			return
		}
		page := reply.data.Diff.Preview
		if !preview.started {
			preview.mime, preview.token, preview.size = page.MIME, page.Token, page.Size
			preview.started = true
		}
		if preview.token != page.Token {
			*preview = gitWorkbenchPreviewSide{}
			return
		}
		const previewBudget = 8 << 20
		preview.data = append(preview.data, page.Data...)
		preview.done = len(page.Data) == 0 || int64(len(preview.data)) >= preview.size || len(preview.data) >= previewBudget
		if isImage && preview.done {
			preview.image = decodeFileImage(&ipc.FilePreview{Data: preview.data, Binary: true, MIME: preview.mime})
		} else if isImage {
			w.loadGitWorkbenchPreview(sel, side, preview, true)
		}
	})
}

func (w *Window) gitDiffLayout(c *ui.Context, sel gitSelection) {
	g := &w.inspection.git
	value := "unified"
	if g.parallel {
		value = "splitDiff"
	}
	options := []ui.Option{{Value: "unified", Label: gitText("unified")}, {Value: "splitDiff", Label: gitText("splitDiff")}}
	if ui.Segmented(c, &value, options).Size(ui.Small).A11yLabel(gitText("diffLayout")).Changed() {
		g.parallel = value == "splitDiff"
	}
	if ui.Checkbox(c, gitText("whitespace"), &g.ignoreWhitespace).Changed() {
		w.loadDiff(sel)
	}
}

func (w *Window) findGitDiff() {
	g := &w.inspection.git
	ed := g.patch
	if g.inline != nil {
		ed = g.inline.Modified
	}
	if ed == nil || g.workbench.findQuery == "" {
		return
	}
	content := ed.Snapshot().String()
	offset := strings.Index(strings.ToLower(content), strings.ToLower(g.workbench.findQuery))
	if offset >= 0 && offset <= len(content) {
		ed.RevealLine(strings.Count(content[:offset], "\n"), editor.RevealTop)
	}
}
