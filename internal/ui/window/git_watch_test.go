package window

import (
	"maps"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestGitWatchThrottleBase(t *testing.T) {
	var throttle gitWatchThrottle
	now := time.Unix(10, 0)
	throttle.request(now, false, []string{"a"})
	if run, _, _ := throttle.take(now.Add(100*time.Millisecond), false); run {
		t.Fatal("ran before the debounce deadline")
	}
	run, meta, changed := throttle.take(now.Add(250*time.Millisecond), false)
	if !run || meta || !maps.Equal(changed, map[string]bool{"a": true}) {
		t.Fatalf("take = %t, %t, %v", run, meta, changed)
	}
}

func TestGitWatchThrottleMetaWins(t *testing.T) {
	var throttle gitWatchThrottle
	now := time.Unix(10, 0)
	throttle.request(now, false, []string{"a"})
	throttle.request(now.Add(100*time.Millisecond), true, []string{"b"})
	run, meta, changed := throttle.take(now.Add(250*time.Millisecond), false)
	if !run || !meta || !maps.Equal(changed, map[string]bool{"a": true, "b": true}) {
		t.Fatalf("take = %t, %t, %v", run, meta, changed)
	}
}

func TestGitWatchThrottleBusy(t *testing.T) {
	var throttle gitWatchThrottle
	now := time.Unix(10, 0)
	throttle.request(now, false, []string{"a"})
	due := throttle.dueAt()
	if run, _, _ := throttle.take(due, true); run || throttle.dueAt() != due {
		t.Fatal("a busy status request should leave the update pending")
	}
	if run, _, changed := throttle.take(due, false); !run || !changed["a"] || !throttle.dueAt().IsZero() {
		t.Fatalf("pending update not taken: %t, %v", run, changed)
	}
}

func TestGitWatchThrottleBackoff(t *testing.T) {
	var throttle gitWatchThrottle
	now := time.Unix(10, 0)
	for range 5 {
		throttle.request(now, false, nil)
		if run, _, _ := throttle.take(now.Add(250*time.Millisecond), false); !run {
			t.Fatal("first five refreshes should use the base delay")
		}
		now = now.Add(300 * time.Millisecond)
	}
	throttle.request(now, false, nil)
	last := now.Add(-50 * time.Millisecond)
	if run, _, _ := throttle.take(last.Add(3*time.Second-time.Nanosecond), false); run {
		t.Fatal("sixth refresh did not back off")
	}
	if run, _, _ := throttle.take(last.Add(3*time.Second), false); !run {
		t.Fatal("sixth refresh did not run after backoff")
	}
	now = last.Add(3*time.Second + 2100*time.Millisecond)
	throttle.request(now, false, nil)
	if run, _, _ := throttle.take(now.Add(250*time.Millisecond), false); !run {
		t.Fatal("quiet period did not reset the delay")
	}
}

func TestRefreshGitStatusKeepsDiffs(t *testing.T) {
	w := Window{view: selection{tab: "tab"}}
	sel := gitSelection{Kind: ipc.WorktreeDiff, Path: []byte("open.go")}
	w.inspection.prefs = map[string]inspectionPreference{"tab": {Git: sel}}
	g := &w.inspection.git
	g.root.Path = "repo"
	g.diff = &ipc.GitDiff{After: []byte("open")}
	open := &gitInspection{diff: g.diff}
	g.allDiffs = map[string]*gitInspection{gitRowKey(sel): open}
	g.commits = []ipc.GitCommit{{ID: "abc"}}
	reply := inspectionReply{data: &ipc.InspectionResult{
		Root:   g.root,
		Status: &ipc.GitStatus{Repository: true, Changes: []ipc.GitChange{{Path: []byte("other.go")}}},
	}}

	w.applyGitStatusReply(reply, false, false, map[string]bool{"other.go": true})
	if g.count != 1 || g.allDiffs[gitRowKey(sel)] != open || g.diff != open.diff || len(g.commits) != 1 ||
		string(w.inspectionPreference().Git.Path) != "open.go" {
		t.Fatal("status-only refresh discarded the selection, history, or an unrelated diff")
	}

	w.applyGitStatusReply(reply, true, false, nil)
	if g.allDiffs != nil || open.diff != nil {
		t.Fatal("full refresh did not clear cached diffs")
	}
}
