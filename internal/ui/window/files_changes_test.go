package window

import (
	"fmt"
	"slices"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/a11y"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/theme"
)

func TestChangedFileRows(t *testing.T) {
	f := fileInspection{source: fileRootSource{ignore: true}, expanded: []string{"regular"}}
	f.git.index = indexFileGitStatus(&ipc.GitStatus{Repository: true, Changes: []ipc.GitChange{
		{Path: []byte(".config/local.go"), Index: "A"},
		{Path: []byte("src/nested/main.go"), Worktree: "M"},
		{Path: []byte("src/gone/old.go"), Worktree: "D"},
		{Path: []byte("src/old.txt"), Index: "R"},
	}})
	w := Window{}
	w.inspection.files = f
	w.setFilesChangesOnly(true)
	f = w.inspection.files
	keys := func(query string) []string {
		rows := f.changedFileRows(query)
		result := make([]string, 0, len(rows))
		for _, row := range rows {
			result = append(result, row.node.Key)
		}
		return result
	}
	if got := keys(""); !slices.Equal(got, []string{".config", ".config/local.go", "src", "src/gone", "src/gone/old.go", "src/nested", "src/nested/main.go", "src/old.txt"}) {
		t.Fatalf("projected tree: %v", got)
	}
	if got := keys(" MAIN "); !slices.Equal(got, []string{"src", "src/nested", "src/nested/main.go"}) || len(keys("src")) != 0 {
		t.Fatalf("unexpected basename filter: %v", got)
	}
	w.inspection.files = f
	d := ui.NewDriver(func(c *ui.Context) { w.setFileExpanded(c, "src", true) }, ui.DriverOptions{Width: 200, Height: 200})
	d.Frame()
	if !slices.Equal(w.inspection.files.expanded, []string{"regular"}) || len(w.inspection.requests) != 0 {
		t.Fatal("automatic expansion changed or loaded the normal tree")
	}
	w.setFilesChangesOnly(false)
	if w.inspection.files.showingOnlyChanges() || !slices.Equal(w.inspection.files.expanded, []string{"regular"}) {
		t.Fatal("normal tree expansion was lost")
	}
	w.inspection.files.applyGitStatus(inspectionReply{data: &ipc.InspectionResult{Status: &ipc.GitStatus{Repository: true}}})
	if got := w.inspection.files.changedFileRows(""); len(got) != 0 {
		t.Fatalf("rows left after Git update: %v", got)
	}
}

func TestFileWorkbenchTreeLayout(t *testing.T) {
	var w Window
	f := &w.inspection.files
	f.git.index = indexFileGitStatus(&ipc.GitStatus{Repository: true, Changes: []ipc.GitChange{
		{Path: []byte("really-long-file-name-with-no-breakpoints.go"), Worktree: "M"},
		{Path: []byte("old.txt"), Worktree: "D"},
	}})
	w.setFilesChangesOnly(true)
	d := ui.NewDriver(func(c *ui.Context) { w.fileTreeRows(c, 140) }, ui.DriverOptions{Width: 190, Height: 140, Accessibility: true})
	d.Settle()
	rows := d.A11yFindAll(a11y.RoleTreeItem, "")
	if len(rows) != 2 || rows[0].Bounds.H != 28 || rows[1].Bounds.Y-rows[0].Bounds.Y != 28 {
		t.Fatalf("tree row bounds: %v", rows)
	}
	added, ok := d.FindText("M")
	deleted, okD := d.FindText("D")
	if !ok || !okD || added.X != deleted.X || added.X+added.W > 190 {
		t.Fatalf("misaligned status column: %+v, %+v", added, deleted)
	}
	th := &theme.Theme{}
	glyph, _ := fileTypeIcon("main.go", th)
	generic, _ := fileTypeIcon("unknown.zzz", th)
	if glyph != lucide.FileCode || generic != lucide.FileText {
		t.Fatal("source and unknown file types should use distinct icons")
	}
}

func TestFileTypeIconColors(t *testing.T) {
	for _, dark := range []bool{false, true} {
		th := configuredWorkspaceTheme(dark, terminalAppearance{})
		_, generic := fileTypeIcon("notes.txt", th)
		if generic != th.TextSecondary {
			t.Fatalf("dark=%t fallback icon color = %v", dark, generic)
		}
		seen := make(map[theme.Color]string)
		for _, file := range []string{"main.go", "config.json", "README.md", "image.png", "run.sh"} {
			_, color := fileTypeIcon(file, th)
			if color == generic || color == th.Text {
				t.Errorf("dark=%t %s icon uses a neutral text color", dark, file)
			}
			if previous, ok := seen[color]; ok {
				t.Errorf("dark=%t %s and %s have the same icon color", dark, file, previous)
			}
			seen[color] = file
			for _, background := range []theme.Color{th.BgContainer, th.ItemSelectedBg} {
				if ratio := theme.ContrastRatio(color, background); ratio < 3 {
					t.Errorf("dark=%t %s icon contrast = %.2f, want at least 3", dark, file, ratio)
				}
			}
		}
	}
}

func TestChangedFileRowsVirtualized(t *testing.T) {
	var w Window
	f := &w.inspection.files
	status := &ipc.GitStatus{Repository: true}
	for i := range 10000 {
		status.Changes = append(status.Changes, ipc.GitChange{Path: fmt.Appendf(nil, "file-%05d", i), Worktree: "M"})
	}
	f.git.index = indexFileGitStatus(status)
	w.setFilesChangesOnly(true)
	first, second := f.changedFileRows(""), f.changedFileRows("")
	if len(first) != 10000 || &first[0] != &second[0] {
		t.Fatal("expected one cached projection")
	}
	d := ui.NewDriver(func(c *ui.Context) {
		w.inspectionSplit(c, func() { w.fileTree(c) }, func() {})
	}, ui.DriverOptions{Width: 800, Height: 620, Accessibility: true})
	d.Settle()
	for range 3 {
		if d.NeedsFrame() {
			d.Frame()
		}
	}
	nodes := d.A11yFindAll(a11y.RoleTreeItem, "")
	if len(nodes) < 10 || len(nodes) > 30 {
		t.Fatalf("materialized %d rows", len(nodes))
	}
	d.Scroll(geom.Pt(100, 100), 300000)
	last, ok := d.A11yFind(a11y.RoleTreeItem, "file-09999")
	if !ok || last.States.Has(a11y.Offscreen) {
		t.Fatal("last changed file is unreachable")
	}
}

func TestChangedTreeFileReplacedByDirectory(t *testing.T) {
	var w Window
	f := &w.inspection.files
	f.git.index = indexFileGitStatus(&ipc.GitStatus{Repository: true, Changes: []ipc.GitChange{
		{Path: []byte("replaced"), Worktree: "D"},
		{Path: []byte("replaced/new.txt"), Worktree: "?"},
	}})
	f.selected = []string{"replaced"}
	f.selectedFolder = "replaced"
	w.setFilesChangesOnly(true)
	d := ui.NewDriver(func(c *ui.Context) { w.fileTreeRows(c, 150) },
		ui.DriverOptions{Width: 300, Height: 150, Accessibility: true})
	d.Settle()
	rows := d.A11yFindAll(a11y.RoleTreeItem, "replaced")
	if len(rows) != 2 || rows[0].ID == rows[1].ID || !rows[0].States.Has(a11y.Expanded) ||
		!rows[0].States.Has(a11y.Selected) || rows[1].States.Has(a11y.Selected) {
		t.Fatalf("replacement directory and deleted file should be distinct rows: %+v", rows)
	}
}
