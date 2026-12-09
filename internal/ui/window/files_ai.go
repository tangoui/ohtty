package window

import (
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/layout"
)

func (w *Window) hasFilesAICapability() bool {
	const required = ipc.GitV1 | ipc.FilesWorkbenchV1 | ipc.FilesWorkbenchAIV1
	return w.client != nil && w.client.Welcome.Capabilities&required == required
}

func (w *Window) hasFileWorkbenchAI() bool {
	return w.hasFilesAICapability() && !w.isRemoteInspectionTab()
}

func isAIFileMark(mark *ipc.FileAttribution) bool {
	return mark != nil && (mark.Source == "exact" || mark.Source == "window")
}

func (index *fileGitIndex) buildRecentAI() {
	for name, mark := range index.files {
		if isAIFileMark(mark.attribution) {
			index.recentAI = append(index.recentAI, name)
		}
	}
	slices.SortFunc(index.recentAI, func(a, b string) int {
		if order := index.files[b].attribution.At.Compare(index.files[a].attribution.At); order != 0 {
			return order
		}
		return strings.Compare(a, b)
	})
	index.recentAI = index.recentAI[:min(3, len(index.recentAI))]
}

func (index *fileGitIndex) clearAttribution() {
	index.recentAI = nil
	for name, mark := range index.files {
		if mark.attribution != nil {
			mark.attribution = nil
			index.files[name] = mark
		}
	}
}

func fileAIStatusText(mark *ipc.FileAttribution, now time.Time) string {
	if mark != nil && mark.Source == "user" {
		return i18n.Text("fileWorkspace.userAttribution")
	}
	if !isAIFileMark(mark) {
		return ""
	}
	name := string(mark.Agent)
	if item, ok := agent.Lookup(agent.ID(mark.Agent)); ok {
		name = item.Name
	}
	return i18n.Text("fileWorkspace.aiAttribution", "agent", name, "minutes", max(0, int(now.Sub(mark.At)/time.Minute)))
}

func filesAIChip(c *ui.Context) {
	ink := fileIconTint(c.Theme.Dark, "#8250df", "#d8b4fe")
	fill := fileIconTint(c.Theme.Dark, "#fbefff", "#352047")
	ui.Row(c, func() {
		ui.Text(c, i18n.Text("fileWorkspace.aiChip")).Size(9).Color(ink)
	}, layout.Shrink(0), layout.PadVH(1, 4)).Bg(fill).Radius(4)
}

func (w *Window) fileRecentAI(c *ui.Context) {
	index := &w.inspection.files.git.index
	prompt := i18n.Text("remote.selectFileToPreview")
	if len(index.recentAI) == 0 {
		inspectionPlaceholder(c, lucide.Eye, prompt)
		return
	}
	ui.Column(c, func() {
		ui.Icon(c, lucide.Eye).Size(28).Color(c.Theme.TextQuaternary)
		ui.Text(c, prompt).Size(c.Theme.FontSizeSM).Secondary()
		ui.Text(c, i18n.Text("fileWorkspace.recentAI")).Size(c.Theme.FontSizeSM).Secondary()
		for _, name := range index.recentAI {
			ui.Key(c, name, func() {
				display := inspectLabel(name)
				if ui.Button(c, display).Small().A11yLabel(display).Clicked() {
					if index.files[name].code == "D" {
						w.openFileGitChange(name)
					} else {
						w.openFileTreeItemMode(name, filePreviewTab)
					}
				}
			})
		}
	}, layout.Fill(), layout.MinH(0), layout.MinW(0), layout.Center(), layout.Gap(8))
}
