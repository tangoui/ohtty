package window

import (
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
)

func TestFileGitContextActions(t *testing.T) {
	w := Window{client: &client.Client{Welcome: ipc.Welcome{Capabilities: ipc.FilesWorkbenchV1 | ipc.GitV1 | ipc.TypedTabsV1}}}
	f := &w.inspection.files
	f.root.Path = t.TempDir()
	f.changesOnly = true
	f.git.index = indexFileGitStatus(&ipc.GitStatus{Repository: true, Changes: []ipc.GitChange{
		{Path: []byte("gone/file.go"), Worktree: "D"},
	}})
	var target ipc.Control
	for _, tt := range []struct {
		key       string
		dir, want bool
	}{{"gone/file.go", false, true}, {"clean.go", false, false}, {"gone", true, false}} {
		menu := w.fileTreeMenu(tt.key, tt.dir, fileContextItems(tt.dir, false, false))
		has := slices.ContainsFunc(menu, func(item ui.MenuItem) bool { return item.Key == "show-in-git" && !item.Disabled })
		if has != tt.want {
			t.Fatalf("Git action for %q: %v", tt.key, has)
		}
		if tt.want {
			target = fileGitTabRequest(f.root.Path)
		}
	}
	if target.TabKind != model.GitTab || target.Op != "openInspectionTab" || string(target.Inspect.Path) != "." || target.Inspect.Root != f.root.Path {
		t.Fatalf("deleted file should open Git without resolving its parent: %+v", target)
	}
}

func TestFileContextActionsByItemType(t *testing.T) {
	keys := func(directory, git, remote bool) []string {
		var result []string
		for _, item := range fileContextItems(directory, git, remote) {
			if !item.Divider {
				result = append(result, item.Key)
			}
		}
		return result
	}
	for _, tc := range []struct {
		directory, git, remote bool
		want                   []string
	}{
		{true, false, false, []string{"split", "session", "reveal", "copy", "relative", "name", "insert", "pin", "refresh"}},
		{false, false, false, []string{"preview", "open", "reveal", "copy", "relative", "name", "insert", "split"}},
		{false, true, false, []string{"diff", "locate", "copy", "open", "reveal"}},
		{false, true, true, []string{"diff", "locate", "copy", "download"}},
	} {
		if got := keys(tc.directory, tc.git, tc.remote); !slices.Equal(got, tc.want) {
			t.Fatalf("context menu = %v, want %v", got, tc.want)
		}
	}
}

func TestTerminalPathLiteralContainsNoInputControlCharacters(t *testing.T) {
	if runtime.GOOS == "windows" {
		if _, err := terminalPathLiteral("C:\\%NAME%\\bad", "cmd.exe"); err == nil {
			t.Fatal("cmd expansion accepted")
		}
		if s, err := terminalPathLiteral("C:\\foo\\o'connor", "powershell.exe"); err != nil || s != "'C:\\foo\\o''connor'" {
			t.Fatalf("unexpected PowerShell literal %q %v", s, err)
		}
		return
	}
	path := "/tmp/a b'$() && echo"
	if got, err := terminalPathLiteral(path, "zsh"); err != nil || got != "'/tmp/a b'\\''$() && echo'" {
		t.Fatalf("unexpected POSIX literal %q %v", got, err)
	}
	got, err := terminalPathLiteral("/tmp/a\nb\x1b", "bash")
	if err != nil || strings.ContainsAny(got, "\n\x1b") || !strings.Contains(got, "\\x0a") {
		t.Fatalf("control bytes leaked: %q %v", got, err)
	}
	if _, err := terminalPathLiteral("/tmp/a\nb", "fish"); err == nil {
		t.Fatal("shell without ANSI quoting accepted a control byte")
	}
}
