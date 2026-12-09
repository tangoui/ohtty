# Local File Watching Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The local Git page and Files page follow the disk on their own: Git changes, file-tree additions/removals, and external edits to open files show up within about half a second.

**Architecture:** A new package `internal/core/fswatch` wraps the native recursive watchers (FSEvents via purego, ReadDirectoryChangesW, inotify) behind one `Watch` call that delivers coalesced `Batch`es. The window process owns the watchers: each frame it computes which local roots the visible Git/Files page needs, starts/stops watchers, and routes each Batch into the existing refresh paths. A failed watcher degrades to polling while the page is visible; regaining window focus always refreshes once.

**Tech Stack:** Go 1.27, `github.com/ebitengine/purego` (macOS), `golang.org/x/sys/windows`, `golang.org/x/sys/unix`, Tango UI (`ui.NewDriver` for headless tests).

**Spec:** `docs/superpowers/specs/2026-12-07-local-fs-watch-design.md` (Chinese). Read it before starting; this plan argues from it.

## Global Constraints

- No new module dependencies. macOS code uses purego, never `import "C"`; Windows/Linux build with `CGO_ENABLED=0`.
- Local tabs only: never watch when `w.isRemoteInspectionTab()` is true.
- Coalescing window 300 ms (trailing); a Batch keeps at most 512 dirs and 2048 files, beyond that `Overflow = true`.
- Linux: at most 8192 inotify watches per root; exceeding it or `ENOSPC` makes `Watch` fail (caller falls back to polling).
- Noise (never counts as Git-affecting; Linux does not register these dirs): `.git/objects/`, `.git/logs/`, any `*.lock` file, any `node_modules/` segment, `.DS_Store`.
- Git metadata = any non-noise path under `.git/` (e.g. `HEAD`, `index`, `refs/…`, `packed-refs`, `MERGE_HEAD`), or anything from a separate gitdir watch.
- Git refresh throttle: base delay 250 ms (`gitRefreshDelay`); after 5 consecutive watch-triggered refreshes the interval stretches to 3 s; the streak resets after 2 s with no events.
- Watcher linger after it stops being needed: 750 ms. Polling fallback: every 3 s while the page is visible and the window focused; retry `Watch` every 60 s.
- Existing 1.2 s active-document polling stays as is.
- Commits: author/committer `tango <903300326@qq.com>`, no trailers. Run `gofmt -l .` (must print nothing) and `go vet ./...` before each commit.
- No tests that open real desktop windows. Headless `ui.NewDriver` tests are fine.
- Cross-platform runs: the maintainers' `xtest` helper runs the tests on a Windows machine (`xtest`) and its WSL Ubuntu (`xtest --linux`); pass go test args after `--`, e.g. `xtest --all -- ./internal/core/fswatch/...`.

## Review Focus

1. **Symlinked or non-canonical root** (macOS `/tmp` → `/private/tmp`, `/var` → `/private/var`; a project under a symlinked folder): FSEvents reports real paths, so relative paths must be computed against `filepath.EvalSymlinks(root)`, otherwise every event is dropped. Test in Task 2 (temp dirs on macOS are exactly this case).
2. **Large bursts** (`npm install`, checkout of a big branch, a build writing thousands of files): one `Overflow` batch, one full refresh — not thousands of `listDir` calls or `git status` runs. Tests in Task 1 (caps) and Task 6 (overflow routes to a single refresh of loaded dirs).
3. **Root deleted, renamed or unmounted while watched**: no panic, Batch with `Err`, page falls back to polling and recovers when the root reappears. Tests in Task 2/3/4 (`TestWatchRootRemoved`) and Task 6.
4. **Open file with unsaved edits changed on disk**: the existing conflict UI appears; the edit is never overwritten. Task 6 routes to `checkFileTab`, which already does this; test asserts the route, not a new merge path.
5. **Quick tab/page switching and remote tabs**: no watcher leak, no watcher at all for SSH tabs, no double watcher for the same root. Tests in Task 6.

Paths with spaces and non-ASCII (`中文 目录/文件.txt`) must survive every backend: include one in each backend test.

---

### Task 1: `fswatch` core — Batch, classification, coalescing

**Files:**
- Create: `internal/core/fswatch/fswatch.go` (public API, `Watch` dispatch, doc comment)
- Create: `internal/core/fswatch/coalesce.go`
- Create: `internal/core/fswatch/watch_other.go` (`//go:build !darwin && !windows && !linux`, returns `ErrUnsupported`)
- Test: `internal/core/fswatch/coalesce_test.go`

**Interfaces:**
- Produces:
  ```go
  var ErrUnsupported = errors.New("fswatch: unsupported platform")
  type Options struct {
      Delay      time.Duration // 0 → 300ms
      MaxDirs    int           // 0 → 512
      MaxFiles   int           // 0 → 2048
      MaxWatches int           // 0 → 8192 (Linux only)
      GitDir     bool          // root is a git directory: every non-noise change is GitMeta
  }
  type Batch struct {
      Dirs     []string // slash-separated, relative to root, "." for root; parent dir of each changed path; sorted, unique
      Files    []string // changed paths relative to root, sorted, unique
      Worktree bool     // some non-noise change outside .git
      GitMeta  bool     // some non-noise change inside .git (or any non-noise change when GitDir)
      Overflow bool     // caps exceeded or the OS dropped events: treat everything as changed
      Err      error    // watcher stopped working; no further batches follow
  }
  type Stopper interface{ Stop() }
  func Watch(root string, opts Options, onChange func(Batch)) (Stopper, error)
  // internal, used by backends:
  type rawEvent struct{ rel string; overflow bool; err error } // rel slash-separated relative to the canonical root
  func classify(rel string) (noise, gitMeta bool)
  type coalescer struct{ /* … */ }
  func newCoalescer(opts Options, after func(time.Duration, func()) stopTimer, emit func(Batch)) *coalescer
  func (c *coalescer) add(ev rawEvent)
  func (c *coalescer) stop()
  type stopTimer interface{ Stop() bool }
  ```
- `onChange` may be called from any goroutine; callers post to their own thread.

- [ ] **Step 1: Write failing tests** in `coalesce_test.go` with a fake `after` (manual clock that records the callback and lets the test fire it):
  - `TestClassify`: table — `"src/a.go"` → (false,false); `".git/HEAD"` → (false,true); `".git/refs/heads/main"` → (false,true); `".git/index"` → (false,true); `".git/objects/ab/cd"` → (true,false); `".git/logs/HEAD"` → (true,false); `".git/index.lock"` → (true,false); `"web/node_modules/x/y.js"` → (true,false); `"a/.DS_Store"` → (true,false); `"中文 目录/文件.txt"` → (false,false).
  - `TestCoalesceMergesWithinDelay`: add `a/b.txt`, `a/c.txt`, `d.txt` before firing → exactly one Batch with `Dirs == ["." "a"]`, `Files == ["a/b.txt" "a/c.txt" "d.txt"]`, `Worktree && !GitMeta && !Overflow`; nothing emitted before the timer fires.
  - `TestCoalesceTrailing`: event, fire, event → two Batches.
  - `TestCoalesceNoiseOnly`: only `node_modules/x.js` → Batch emitted with `Files == ["node_modules/x.js"]`, `Dirs == ["node_modules"]`, `Worktree == false`, `GitMeta == false` (file tree may still show it).
  - `TestCoalesceGitMeta`: `.git/HEAD` → `GitMeta && !Worktree`.
  - `TestCoalesceGitDirOption`: `Options{GitDir:true}`, event `refs/heads/x` → `GitMeta && !Worktree`.
  - `TestCoalesceCaps`: `Options{MaxDirs:2, MaxFiles:3}`, add 5 files in 5 dirs → one Batch with `Overflow == true` (Dirs/Files may be truncated).
  - `TestCoalesceOverflowAndErr`: `rawEvent{overflow:true}` → `Overflow`; `rawEvent{err: e}` → Batch emitted immediately (no timer) with `Err == e`, and later `add` calls emit nothing.
- [ ] **Step 2: Run** `go test ./internal/core/fswatch/` — expected FAIL (undefined symbols).
- [ ] **Step 3: Implement** `classify`, `coalescer`, `Options` defaults, `Watch` (dispatches to per-OS `watch(root string, opts Options, c *coalescer) (Stopper, error)`; `Watch` canonicalises `root` with `filepath.EvalSymlinks` + `filepath.Abs` before calling the backend), and `watch_other.go`.
- [ ] **Step 4: Run** `go test ./internal/core/fswatch/` — PASS; `GOOS=windows go vet ./internal/core/fswatch/ && GOOS=linux go vet ./internal/core/fswatch/ && GOOS=freebsd go vet ./internal/core/fswatch/` — clean (temporary stubs for darwin/windows/linux backends that return `ErrUnsupported` are fine until Tasks 2–4).
- [ ] **Step 5: Commit** `feat(fswatch): batch coalescing and change classification`.

### Task 2: macOS backend (FSEvents via purego)

**Files:**
- Create: `internal/core/fswatch/watch_darwin.go`
- Test: `internal/core/fswatch/watch_test.go` (shared, no build tag; runs on every OS with a real backend)

**Interfaces:**
- Consumes: `coalescer`, `rawEvent`, `Options` (Task 1).
- Produces: `func watch(root string, opts Options, c *coalescer) (Stopper, error)` for darwin.

- [ ] **Step 1: Write failing shared tests** in `watch_test.go` (skip with `t.Skip` when `Watch` returns `ErrUnsupported`; use real time, wait up to 5 s per expectation by draining a channel of Batches and merging them):
  - `TestWatchCreateModifyRemove`: in `t.TempDir()` (on macOS this is under the `/var` → `/private/var` symlink — that is Review Focus 1), create `sub/中文 目录/a.txt` after `Watch` starts → merged batches contain file `sub/中文 目录/a.txt` and dir `sub/中文 目录`; then append to it → file reported again; then remove it → reported again.
  - `TestWatchDirectoryCreatedAfterStart`: `mkdir new/deep/er` then write `new/deep/er/x.txt` → `new/deep/er/x.txt` reported (on Linux this proves new dirs are registered).
  - `TestWatchRename`: rename `a.txt` → `b.txt` → both reported.
  - `TestWatchGitMeta`: write `.git/HEAD` → a batch with `GitMeta`.
  - `TestWatchStop`: after `Stop()`, writes produce no batches within 1 s, and `Stop()` twice does not panic.
  - `TestWatchRootRemoved`: `os.RemoveAll(root)` → a batch with `Err != nil` within 5 s (on macOS via `kFSEventStreamEventFlagRootChanged`).
- [ ] **Step 2: Run** `go test ./internal/core/fswatch/ -run TestWatch -v` — FAIL (darwin stub returns `ErrUnsupported` → tests must not silently skip on darwin; add `if runtime.GOOS == "darwin" && errors.Is(err, ErrUnsupported) { t.Fatal(...) }` and the same for windows/linux).
- [ ] **Step 3: Implement** with purego: `Dlopen` `/System/Library/Frameworks/CoreServices.framework/CoreServices`, `CoreFoundation`, and `/usr/lib/libSystem.B.dylib`; register `FSEventStreamCreate`, `FSEventStreamSetDispatchQueue`, `FSEventStreamStart`, `FSEventStreamStop`, `FSEventStreamInvalidate`, `FSEventStreamRelease`, `CFStringCreateWithCString`, `CFArrayCreate`, `CFRelease`, `dispatch_queue_create`, `dispatch_release`. Flags `kFSEventStreamCreateFlagFileEvents|NoDefer|WatchRoot` (0x10|0x2|0x4), `sinceWhen = kFSEventStreamEventIdSinceNow` (0xFFFFFFFFFFFFFFFF), latency 0.05 s (coalescing is ours). Callback via `purego.NewCallback` (one global callback that looks up the stream by its `info`/context pointer in a mutex-guarded map — `NewCallback` slots are limited, never create one per watch). Map event flags: `MustScanSubDirs|UserDropped|KernelDropped` (0x1|0x2|0x4) → `rawEvent{overflow:true}`; `RootChanged` (0x20) → `rawEvent{err: …}`; otherwise convert the absolute path to a slash-separated path relative to the canonical root (drop events outside it). `Stop` stops, invalidates and releases the stream on the queue, then `c.stop()`.
- [ ] **Step 4: Run** `go test ./internal/core/fswatch/ -count=1 -v` on the Mac — PASS (all of Task 1 + `TestWatch*`). Run it 5 times (`-count=5`) to check flakiness.
- [ ] **Step 5: Commit** `feat(fswatch): macOS FSEvents backend`.

### Task 3: Windows backend (ReadDirectoryChangesW)

**Files:**
- Create: `internal/core/fswatch/watch_windows.go`

**Interfaces:** same `watch` signature as Task 2, for windows.

- [ ] **Step 1:** The shared tests from Task 2 are the failing tests; confirm with `xtest -- ./internal/core/fswatch/ -run TestWatch -v` — FAIL (stub).
- [ ] **Step 2: Implement:** `CreateFile` on the root with `FILE_LIST_DIRECTORY`, `FILE_SHARE_READ|WRITE|DELETE`, `FILE_FLAG_BACKUP_SEMANTICS|FILE_FLAG_OVERLAPPED`; loop `ReadDirectoryChanges(…, watchSubTree=true, FILE_NOTIFY_CHANGE_FILE_NAME|DIR_NAME|SIZE|LAST_WRITE|CREATION, …)` with a 64 KiB buffer and an event handle, `WaitForMultipleObjects` on it plus a stop event. Zero bytes returned → `rawEvent{overflow:true}`. `ERROR_ACCESS_DENIED`/`ERROR_NOTIFY_ENUM_DIR` handling: the former (root deleted) → `rawEvent{err}`, the latter → overflow. Convert names with `filepath.ToSlash`. `Stop` signals the stop event, `CancelIoEx`, waits for the goroutine, closes handles.
- [ ] **Step 3: Run** `xtest -- ./internal/core/fswatch/ -count=3 -v` — PASS. Also `GOOS=windows go vet ./internal/core/fswatch/` on the Mac.
- [ ] **Step 4: Commit** `feat(fswatch): Windows ReadDirectoryChangesW backend`.

### Task 4: Linux backend (inotify)

**Files:**
- Create: `internal/core/fswatch/watch_linux.go`
- Test: `internal/core/fswatch/watch_linux_test.go`

**Interfaces:** same `watch` signature, for linux.

- [ ] **Step 1: Write failing Linux-only tests:** `TestWatchLinuxSkipsNoiseDirs` (tree with `node_modules/a/b` and `.git/objects/xx` → watch count equals the number of other dirs; expose the count through an unexported `watchCount(s Stopper) int`); `TestWatchLinuxLimit` (`Options{MaxWatches: 3}` on a tree with 5 dirs → `Watch` returns an error, no leaked fd: `inotify` fd closed — check `/proc/self/fd` count before/after).
- [ ] **Step 2: Run** `xtest --linux -- ./internal/core/fswatch/ -v` — FAIL.
- [ ] **Step 3: Implement:** `unix.InotifyInit1(IN_CLOEXEC|IN_NONBLOCK)`; walk with `filepath.WalkDir`, skipping noise dirs (`node_modules`, `.git/objects`, `.git/logs`) and not following symlinks; add `IN_CREATE|IN_DELETE|IN_MODIFY|IN_CLOSE_WRITE|IN_MOVED_FROM|IN_MOVED_TO|IN_DELETE_SELF|IN_MOVE_SELF|IN_ONLYDIR` per dir; `ENOSPC` or count > `MaxWatches` → close fd, return error. Read loop with `unix.Poll` on the inotify fd and an `eventfd`/pipe for stop. New dir (`IN_CREATE|IN_ISDIR` or `IN_MOVED_TO|IN_ISDIR`) → walk and add it (same limit; exceeding it at runtime → `rawEvent{err}`). `IN_Q_OVERFLOW` → overflow. `IN_DELETE_SELF`/`IN_MOVE_SELF` on the root wd → `rawEvent{err}`. Keep `wd → relative dir` map; drop on `IN_IGNORED`.
- [ ] **Step 4: Run** `xtest --linux -- ./internal/core/fswatch/ -count=3 -v` — PASS (shared + Linux tests). `GOOS=linux go vet ./internal/core/fswatch/` on the Mac — clean.
- [ ] **Step 5: Commit** `feat(fswatch): Linux inotify backend`.

### Task 5: Git status-only refresh and watch throttle

**Files:**
- Modify: `internal/ui/window/git.go` (split `refreshGit`, around lines 172–220)
- Create: `internal/ui/window/git_watch.go`
- Test: `internal/ui/window/git_watch_test.go`

**Interfaces:**
- Produces:
  ```go
  // refreshGitStatus reloads only the status; it keeps the selected row, open diffs and history.
  // When the selected file's path is in changed, the selected diff is reloaded.
  func (w *Window) refreshGitStatus(changed map[string]bool)
  type gitWatchThrottle struct{ /* due, last time.Time; streak int; meta bool; changed map[string]bool */ }
  func (t *gitWatchThrottle) request(now time.Time, meta bool, files []string)
  // take returns whether to refresh now, whether it is a metadata (full) refresh, and the changed files collected since the last take.
  func (t *gitWatchThrottle) take(now time.Time, busy bool) (run, meta bool, changed map[string]bool)
  func (t *gitWatchThrottle) dueAt() time.Time // zero when nothing pending
  ```
- `refreshGit(history bool)` keeps its current behaviour; extract the shared status-reply handling into a helper both use, so `refreshGitStatus` differs only by not calling `cancelCalls("git:all:")`, `closeAllDiffs()`, `loadGitHistory`, `loadCommit`. Both use the same `"git:status"` request key, so a watch refresh and a `GitUpdates` refresh never run in parallel.

- [ ] **Step 1: Write failing tests:**
  - `TestGitWatchThrottleBase`: `request(t0,false,["a"])`; `take(t0+100ms,false)` → no run; `take(t0+250ms,false)` → run, `meta==false`, changed == {"a"}.
  - `TestGitWatchThrottleMetaWins`: two requests, one with `meta=true` → `take` returns `meta==true`, changed is the union.
  - `TestGitWatchThrottleBusy`: `take(due, busy=true)` → no run and the request stays pending; next non-busy take runs.
  - `TestGitWatchThrottleBackoff`: 5 cycles of request+take spaced 300 ms apart run at 250 ms delay; the 6th request (still <2 s since the last run) is not due before `last+3s`; after a 2 s quiet gap the delay is back to 250 ms.
  - `TestRefreshGitStatusKeepsDiffs` (headless, follow the setup style of `git_tree_align_test.go`): with an open diff state and a selected path, calling the status-reply helper in status-only mode leaves `g.diffs`/open diff untouched; full mode clears them (assert on whatever field `closeAllDiffs` resets).
- [ ] **Step 2: Run** `go test ./internal/ui/window/ -run 'GitWatch|RefreshGitStatus'` — FAIL.
- [ ] **Step 3: Implement** the throttle (base `gitRefreshDelay`, stretched 3 s after streak ≥ 5, streak reset after 2 s without requests) and the `refreshGit` split.
- [ ] **Step 4: Run** `go test ./internal/ui/window/` — PASS (whole package, nothing else regressed).
- [ ] **Step 5: Commit** `feat(git): status-only refresh and watch throttle`.

### Task 6: Window watch manager, routing, fallback, focus refresh

**Files:**
- Create: `internal/ui/window/fs_watch.go`
- Modify: `internal/ui/window/page.go` (call `w.syncFSWatch(c)` once per frame, next to `w.pollAIWorkspace()`)
- Modify: `internal/ui/window/window.go` (field on `Window`: `fsWatch fsWatchManager`; stop all watchers where the window tears down its client/context)
- Test: `internal/ui/window/fs_watch_test.go`

**Interfaces:**
- Consumes: `fswatch.Watch`, `fswatch.Options`, `fswatch.Batch` (Task 1); `refreshGit`, `refreshGitStatus`, `gitWatchThrottle` (Task 5); existing `requestFileDirectory(relative string, refresh bool)`, `queueFileGitRefresh()`, `checkFileTab(group, tab)`, `activeFileGroup()`, `isRemoteInspectionTab()`, `w.post`.
- Produces:
  ```go
  type fsWatchKind uint8 // bit set
  const (fsWatchGit fsWatchKind = 1 << iota; fsWatchGitDir; fsWatchFiles)
  type fsWatchTarget struct{ root string; kind fsWatchKind }
  type fsWatchManager struct {
      start   func(root string, opts fswatch.Options, onChange func(fswatch.Batch)) (fswatch.Stopper, error) // nil → fswatch.Watch; tests inject a fake
      roots   map[string]*fsWatchRoot // keyed by root path
      focused bool                    // last seen c.WindowFocused()
      git     gitWatchThrottle
  }
  func (w *Window) fsWatchTargets() []fsWatchTarget
  func (w *Window) syncFSWatch(c *ui.Context)
  func (w *Window) applyFSBatch(t fsWatchTarget, b fswatch.Batch)
  func (w *Window) refreshWatchedAll(kind fsWatchKind) // "everything may have changed" refresh used by Overflow, polling and focus
  func gitDirFor(worktree string) (gitDir, commonDir string) // reads <worktree>/.git when it is a file ("gitdir: …"), and <gitDir>/commondir; empty when .git is a directory
  ```
- Targets (only when not `isRemoteInspectionTab()`):
  - Git page visible (`w.inspection.page == gitPage`), `g.status != nil && g.status.Repository`, `g.root.Path` absolute → `{g.root.Path, fsWatchGit}`; plus `{gitDir, fsWatchGitDir}` and `{commonDir, fsWatchGitDir}` from `gitDirFor` when non-empty (started with `Options{GitDir:true}`).
  - Files page visible, `f.root.Path` absolute → `{f.root.Path, fsWatchFiles}`.
  - Same root from two kinds → one watcher, kinds OR-ed.
- Routing in `applyFSBatch` (runs on the UI thread; the watcher callback does `w.post(func(){ w.applyFSBatch(t, b) })`; ignore batches for a root that is no longer current):
  - `b.Err != nil` → mark the root failed (polling mode, retry after 60 s).
  - Git kinds: `b.Worktree || b.GitMeta || b.Overflow` → `fsWatch.git.request(now, b.GitMeta || b.Overflow, b.Files)`; `syncFSWatch` calls `take` each frame (busy = `w.inspection.requests["git:status"] != nil`) and runs `refreshGit(false)` when `meta`, else `refreshGitStatus(changed)`; it `c.WakeAt(dueAt())` while pending. Also `refreshGitTabs(session, true)` on meta refreshes only.
  - Files kind: `b.Overflow` → refresh every key of `f.directories`; else for each `d` in `b.Dirs` with `f.directories[d] != nil` → `requestFileDirectory(d, true)`. `b.Worktree || b.Overflow` → `queueFileGitRefresh()`. If the active file tab's `path` is in `b.Files` (or `b.Overflow`) → `checkFileTab(group, group.active)`; without a file-tab group, set the legacy document's next watch to now (`workspaceWatch` path).
- Lifecycle in `syncFSWatch`: start missing targets; a root no longer wanted is stopped 750 ms after it was last wanted (`c.WakeAt` for that); failed roots poll every 3 s only while wanted and `c.WindowFocused()` via `refreshWatchedAll(kind)`, and retry `start` every 60 s. Focus transition false→true → `refreshWatchedAll` for every wanted root.

- [ ] **Step 1: Write failing tests** (fake `start` records calls and returns a fake Stopper counting `Stop`; drive frames with `ui.NewDriver` like `git_tree_align_test.go`, or call `syncFSWatch`/`applyFSBatch` directly with a test `ui.Context` if simpler; replace `requestInspection` effects by observing `w.inspection.requests` keys or by a test hook on the methods — pick one and use it consistently):
  - `TestFSWatchTargetsLocalOnly`: Git page, repository, local → one Git target; same state on a tab with `HostID != ""` → no targets.
  - `TestFSWatchSharedRoot`: Git root == Files root → `start` called once.
  - `TestFSWatchLinger`: target disappears → `Stop` not called at +500 ms, called at +800 ms; reappearing within 750 ms keeps the same watcher (no second `start`).
  - `TestFSWatchGitDirForLinkedWorktree`: temp worktree whose `.git` file says `gitdir: <tmp>/main/.git/worktrees/w` with `commondir` `../..` → `gitDirFor` returns both absolute paths; normal repo → empty strings.
  - `TestFSWatchFilesRouting`: `f.directories` has `"."` and `"src"`; Batch `Dirs ["src","other"]` → only `"src"` re-requested; Batch `Overflow` → both re-requested exactly once each.
  - `TestFSWatchOpenFileRouting`: active tab path `src/a.go`; Batch `Files ["src/a.go"]` → `checkFileTab` issued for it; Batch `Files ["src/b.go"]` → not issued.
  - `TestFSWatchGitRouting`: Worktree batch → status-only refresh (no history request key `git:log` started); GitMeta batch → full refresh (`git:log` requested).
  - `TestFSWatchErrFallsBackToPolling`: Batch `Err` → after 3 s with page visible and focus → one full refresh; while unfocused → none; after 60 s `start` called again.
  - `TestFSWatchFocusRegain`: focused false→true → one full refresh per wanted root.
- [ ] **Step 2: Run** `go test ./internal/ui/window/ -run FSWatch` — FAIL.
- [ ] **Step 3: Implement** `fs_watch.go`, wire `syncFSWatch` into `page()`, stop all watchers on teardown.
- [ ] **Step 4: Run** `CGO_ENABLED=1 go test ./... -count=1` on the Mac — PASS; `GOOS=windows CGO_ENABLED=0 go vet ./internal/... && GOOS=linux CGO_ENABLED=0 go vet ./internal/...` — clean; `xtest --all -- ./internal/core/fswatch/ ./internal/ui/window/ -count=1` — PASS (known unrelated flakes listed in the xtest memory: `TestNotificationReadWithdrawal` hang on Windows full runs, PTY timeouts in WSL — scope the run to these packages).
- [ ] **Step 5: Build the app** `GOWORK=off tan build -o /tmp/ohtty-fswatch-build` and `codesign --verify --deep --strict /tmp/ohtty-fswatch-build/darwin-arm64/ohtty.app` — succeeds. Do not install it and do not launch it.
- [ ] **Step 6: Commit** `feat(window): follow local disk changes on the Git and Files pages`.

### Task 7: Docs

**Files:**
- Modify: `docs/changelog.md`, `docs/en/changelog.md` (new `## 2026-12-07` bullet under the existing date heading if present: 「Git 页和文件页自动跟随本机磁盘变化：Git 变更列表、文件树和打开的文件会自动更新。」 / "The Git and Files pages follow local disk changes: the Git changes list, file tree and open files update on their own.")
- Modify: the user docs page that describes the Files page and the Git page under `docs/` (search for `刷新` in `docs/*.md` and `docs/en/*.md`): one sentence each that local pages update automatically and SSH pages still need the refresh button.

- [ ] **Step 1:** Edit the files above.
- [ ] **Step 2:** `git diff --stat` shows only docs files; no machine paths (`/Users/`) added.
- [ ] **Step 3: Commit** `docs: automatic refresh of local Git and Files pages`.
