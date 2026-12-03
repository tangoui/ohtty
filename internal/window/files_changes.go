package window

import (
	"cmp"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/icon"
	"github.com/tangoui/tango/ui/icon/lucide"
	"github.com/tangoui/tango/ui/theme"
)

type fileChangeRows struct {
	query, createIn string
	rows            []fileTreeRow
	valid           bool
}

func (f *fileInspection) changesOnlyAvailable() bool {
	return f.git.index.repository && !f.git.limited
}

func (f *fileInspection) showingOnlyChanges() bool {
	return f.changesOnly && f.changesOnlyAvailable()
}

func (w *Window) setFilesChangesOnly(enabled bool) {
	f := &w.inspection.files
	if enabled && !f.changesOnlyAvailable() || enabled == f.changesOnly {
		return
	}
	f.changesOnly = enabled
	filter := &f.workspaceSearch.filter
	w.inspection.cancelCalls("files:name-filter")
	filter.resetMatches()
	if !enabled {
		if strings.TrimSpace(filter.query) != "" {
			filter.due = time.Now()
		}
		w.loadFileTreeDirectories()
	}
	w.invalidate()
}

func (w *Window) loadFileTreeDirectories() {
	w.loadDirectory(".")
	for _, dir := range w.inspection.files.expanded {
		w.loadDirectory(dir)
	}
}

func (f *fileInspection) applyGitStatus(reply inspectionReply) {
	f.git.apply(reply)
	f.changedRows = fileChangeRows{}
}

func (f *fileInspection) changedFileRows(query string) []fileTreeRow {
	query = strings.ToLower(strings.TrimSpace(query))
	createIn := ""
	if f.edit.newEntry() {
		createIn = f.edit.target
	}
	cache := &f.changedRows
	if cache.valid && cache.query == query && cache.createIn == createIn {
		return cache.rows
	}
	children := make(map[string][]ui.TreeNode)
	directories := make(map[string]struct{})
	addParents := func(name string) {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if _, seen := directories[dir]; seen {
				break
			}
			directories[dir] = struct{}{}
			parent := path.Dir(dir)
			children[parent] = append(children[parent], ui.TreeNode{Key: dir, Title: inspectLabel(path.Base(dir))})
		}
	}
	for name := range f.git.index.files {
		base := path.Base(name)
		if query != "" && !strings.Contains(strings.ToLower(base), query) {
			continue
		}
		parent := path.Dir(name)
		children[parent] = append(children[parent], ui.TreeNode{Key: name, Title: inspectLabel(base), IsLeaf: true})
		addParents(name)
	}
	if createIn != "" && createIn != "." {
		addParents(path.Join(createIn, "placeholder"))
	}

	rows := make([]fileTreeRow, 0, len(f.git.index.files)+len(directories))
	var visit func(string, int)
	visit = func(parent string, depth int) {
		if parent == createIn {
			rows = append(rows, fileTreeRow{ui.TreeNode{Key: fileEditPlaceholder}, depth})
		}
		nodes := children[parent]
		slices.SortFunc(nodes, func(a, b ui.TreeNode) int {
			if a.IsLeaf != b.IsLeaf {
				if a.IsLeaf {
					return 1
				}
				return -1
			}
			return cmp.Compare(a.Key, b.Key)
		})
		for _, node := range nodes {
			rows = append(rows, fileTreeRow{node, depth})
			if !node.IsLeaf {
				visit(node.Key, depth+1)
			}
		}
	}
	visit(".", 0)
	*cache = fileChangeRows{query: query, createIn: createIn, rows: rows, valid: true}
	return rows
}

func fileTypeIcon(name string, th *theme.Theme) (*icon.Icon, theme.Color) {
	switch strings.ToLower(path.Base(name)) {
	case "go.mod", "go.sum", "dockerfile", "makefile", ".gitignore":
		return lucide.FileCog, fileIconTint(th.Dark, "#a34d0a", "#fbbf24")
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".go", ".py", ".js", ".jsx", ".ts", ".tsx", ".rs", ".c", ".h", ".cpp", ".cs", ".java", ".rb", ".css", ".html", ".swift", ".kt", ".lua", ".php":
		return lucide.FileCode, fileIconTint(th.Dark, "#1d4ed8", "#60a5fa")
	case ".sh", ".bash", ".zsh", ".fish":
		return lucide.FileTerminal, fileIconTint(th.Dark, "#047857", "#34d399")
	case ".md", ".markdown", ".rst":
		return lucide.BookOpen, fileIconTint(th.Dark, "#15803d", "#4ade80")
	case ".svg", ".png", ".jpeg", ".jpg", ".gif", ".webp", ".bmp", ".ico":
		return lucide.FileImage, fileIconTint(th.Dark, "#7c3aed", "#c084fc")
	case ".json", ".yaml", ".yml", ".toml", ".ini", ".xml", ".conf":
		return lucide.FileCog, fileIconTint(th.Dark, "#a34d0a", "#fbbf24")
	default:
		return lucide.FileText, th.TextSecondary
	}
}

func fileIconTint(dark bool, light, night string) theme.Color {
	if dark {
		return theme.Hex(night)
	}
	return theme.Hex(light)
}
