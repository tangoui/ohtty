package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EInspectionPerformance(t *testing.T) {
	dir := os.Getenv("OHTTY_PERF_REPO")
	if dir == "" {
		t.Skip("set OHTTY_PERF_REPO to a large Git worktree")
	}
	profile, _, remote := workspaceFixture(t)
	create := func(name, root string) string {
		t.Helper()
		var result ipc.Result
		if err := remote.Call(t.Context(), ipc.Control{Op: "create", Name: name, Dir: root,
			Command: model.Command{Kind: model.Shell}}, &result); err != nil {
			t.Fatal(err)
		}
		return result.SessionID
	}
	largeRepo := create("大型仓库", dir)
	large := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", large}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("Git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-b", "main")
	write := func(changed bool) {
		t.Helper()
		var contents strings.Builder
		for i := range 18000 {
			value := "original"
			if changed && i%47 == 0 {
				value = "modified"
			}
			fmt.Fprintf(&contents, "line %05d %s\n", i, value)
		}
		if err := os.WriteFile(filepath.Join(large, "large.txt"), []byte(contents.String()), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(false)
	git("add", "large.txt")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgSign=false", "commit", "-m", "Large fixture")
	write(true)
	create("大型差异", large)
	app := automation.Launch(t, repositoryRoot, "--data-dir", profile, "--appearance", "light")
	win := ohttyWindow(app)
	returnToTerminal := func() {
		tab := win.FindContains(a11y.RoleTab, "zsh · ")
		tab.ClickPointer()
		tab.WaitState(a11y.Selected)
		win.Find(a11y.RoleTextbox, "Terminal").Wait()
	}
	win.Find(a11y.RoleButton, "大型仓库").WaitState(a11y.Selected)
	timings := func(name string, n int, run func() time.Duration) {
		t.Helper()
		durations := make([]time.Duration, n)
		for i := range durations {
			durations[i] = run()
		}
		slices.Sort(durations)
		t.Logf("%s n=%d median=%s p95=%s max=%s", name, n, durations[n/2], durations[(95*n+99)/100-1], durations[n-1])
	}
	for _, op := range []string{"gitStatus", "listDir"} {
		timings(op+" IPC", 15, func() time.Duration {
			start := time.Now()
			var result ipc.Result
			if err := remote.Call(t.Context(), ipc.Control{Op: op, SessionID: largeRepo}, &result); err != nil || result.Inspect == nil {
				t.Fatalf("%s: %v", op, err)
			}
			return time.Since(start)
		})
	}
	win.Press("CmdOrCtrl+Shift+E")
	files := win.FindContains(a11y.RoleTab, "文件 · ")
	files.WaitState(a11y.Selected)
	win.Press("CmdOrCtrl+Shift+G")
	gitTab := win.FindContains(a11y.RoleTab, "Git · ")
	gitTab.WaitState(a11y.Selected)
	timings("status cached tab switch", 15, func() time.Duration {
		returnToTerminal()
		start := time.Now()
		gitTab.Click()
		win.FindContains(a11y.RoleGroup, "未暂存 ·").Wait()
		elapsed := time.Since(start)
		if elapsed > 500*time.Millisecond {
			t.Errorf("Git status took %s", elapsed)
		}
		return elapsed
	})
	timings("directory first screen", 15, func() time.Duration {
		returnToTerminal()
		start := time.Now()
		files.Click()
		win.Locate(automation.Query{Role: "treeitem"}).First().Wait()
		elapsed := time.Since(start)
		if elapsed > 500*time.Millisecond {
			t.Errorf("directory took %s", elapsed)
		}
		return elapsed
	})
	win.Find(a11y.RoleButton, "大型差异").Click()
	win.Press("CmdOrCtrl+Shift+G")
	win.Find(a11y.RoleButton, "worktree M large.txt").Wait()
	timings("18k lines diff first screen", 7, func() time.Duration {
		returnToTerminal()
		gitTab.Click()
		start := time.Now()
		win.Find(a11y.RoleButton, "worktree M large.txt").Click()
		win.Find(a11y.RoleGroup, "Git 差异").WaitState(a11y.ReadOnly)
		return time.Since(start)
	})
	bounds := win.Find(a11y.RoleGroup, "Git 差异").Bounds()
	timings("diff scroll and accessibility round trip", 20, func() time.Duration {
		start := time.Now()
		win.Scroll(float32(bounds.X+bounds.W/2), float32(bounds.Y+bounds.H/2), 0, -460)
		win.Find(a11y.RoleGroup, "Git 差异").Node()
		return time.Since(start)
	})
}
