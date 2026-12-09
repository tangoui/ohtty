# Git 工作台第一期 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 ohtty 的 Git 标签页审查、暂存、撤销和编辑改动，并为本地或支持写协议的 SSH 仓库完成提交。

**Architecture:** Tango 窗口用 A 稿的顶栏、文件与提交栏、差异与详情栏组织工作台。daemon 通过类型化写请求、仓库锁和同一套 Git 执行规则处理本地与 SSH 写入，继续用现有读请求加载状态、历史与差异。「最近撤销」和一次性 AI 生成由本机 daemon 持有。

**Tech Stack:** Go 1.27、现有 Tango UI 和编辑器、Git CLI、ohtty IPC、现有 SSH transport。

**Spec:** [Git 工作台设计](../specs/2026-12-02-git-workbench-design.md) §3–5、§6.1、§6.4、§6.5 的撤回提交和最近撤销、§7 第一期。窗口结构见 [布局 A](../specs/assets/2026-12-02-git-workbench-layouts.html)。基线 `bce9449` 包含 T63 和发现仓库页提示样式修复。

## Global Constraints

- 只读的 Git 命令沿用现有的 `gitRepository.run`，禁用 hooks、禁止联网，单条 3 秒超时。继续使用 `GitV1`、`GitUpdates` 和现有的发现仓库页，保留对齐的扫描状态与上限提示。
- 所有工作台写操作走 `gitWrite`，同仓库串行，读操作可并行。使用 `envscrub` 后的环境，设置 `GIT_TERMINAL_PROMPT=0`。常规写操作保留用户 Git 配置和 hooks。写入完成后通过现有 `gitWatch` 更新，保持文件选择和滚动位置。
- 窗口与 daemon 协商 `GitWriteV1`，SSH 写协议额外协商 `SSHGitWriteV1`。旧版本仍可看 Git 状态、历史和差异。旧 SSH 端提供「在终端中运行」。
- 第一期保留现有历史能力，分支和储藏是占位空状态。拉取、推送、askpass 弹窗、分支操作、三方合并与储藏操作属于第二期。分支图、完整文件历史和 blame 属于第三期。第一期文件菜单「查看文件历史」复用已有按路径查询，提交按钮只展示当前可执行的「提交 N 个文件」或「没有暂存的改动」。
- 左栏默认 280px、最小 220px，宽度按仓库记住。行高统一 28px，数字使用等宽表格字体，状态色固定。浅色、深色及约 1100px 宽且显示应用侧栏时，优先保证差异区和四段视图控件可用，次要操作进入「⋯」。按钮、分组、复选框和树提供正确的可访问角色与状态。
- 「最近撤销」存放在本机 ohtty 数据目录，最多保留 20 条且最多 7 天。远端单文件超过 3 MB 时要求明确确认。未跟踪文件进入本机系统废纸篓或远端 `~/.ohtty/trash/`。本计划将 3 MB 和 200 KB 分别按 `3 << 20`、`200 << 10` 字节实现。
- 产品代码放在 `internal/{ui,core}/<module>`，根目录保留单一 `main.go`。单测放包内，桌面 E2E 用临时 `HOME`、隔离的 `--data-dir` 和临时仓库。测试代理、凭据和 SSH 服务全部使用夹具，截图保存在相邻的 `../outputs/agent-terminal-design/qa/t64/`。提交作者为 `tango <903300326@qq.com>`，提交说明省略 trailer。

## Review Focus

- 同一个文件同时有已暂存和未暂存内容，选择删除行、插入行或无末尾换行时，只有选择的内容写入目标，源差异变动则要求刷新。任务 2。
- 用户撤销后又修改目标，或另一个客户端在编辑期间通过原子替换写入同名文件，恢复和保存都应检测到新内容。任务 3、5。
- 远端提交或撤销得到执行但应答丢失，窗口应提示结果待核实，刷新真实状态，保留可核对的撤销记录。任务 4。
- hook 故意失败、签名失败或提交消息为空时，保留原草稿，只有实际的 hook 拒绝显示跳过入口，跳过请求只用于确认的那一次。任务 7。
- 登录状态变化或停止后仍收到 AI 分片时，停止前已显示的文字保留，晚到分片和其他标签的事件不应覆盖当前草稿。任务 8。

## 文件结构

| 任务 | 文件 | 职责 |
| --- | --- | --- |
| 1 | `internal/core/ipc/git_write.go`、`frame.go`、`control.go`、`internal/core/client/git_write.go`、`client.go` | 类型、协商、请求帧、分块和取消 |
| 1–5、7 | `internal/ui/daemon/git_write.go`、`daemon.go`、`inspection.go` | 写入分发、根目录解析、加锁、输出、Git 刷新 |
| 2 | `internal/ui/daemon/git_patch.go`、`git_diff.go` | 精确差异令牌、文件暂存、部分补丁 |
| 3、5 | `internal/ui/daemon/git_undo.go`、`git_edit.go` | 撤销快照、废纸篓、恢复、编辑保存、`.gitignore` |
| 4 | `internal/ui/daemon/remote_tools.go`、`pty_host.go`、`pty_remote_tools.go`、`internal/core/ssh/transport/git_write.go`、`internal/ui/app/main.go` | SSH 写协议、远端 helper、宿主中转与旧端识别 |
| 6 | `internal/ui/window/git_workbench.go`、`git_workbench_changes.go`、`git_diff_workbench.go`、`git.go`、`git_details.go`、`inspection.go` | 四视图工作台、文件列表、差异、编辑、最近撤销、终端回退 |
| 7 | `internal/ui/daemon/git_commit.go`、`internal/ui/window/git_commit.go` | 提交、修改上次、hook 诊断、撤回提交 |
| 8 | `internal/core/ipc/git_message.go`、`internal/core/client/git_message.go`、`internal/core/agent/git_message.go`、`internal/ui/daemon/git_message.go`、`internal/ui/window/git_message.go`、`internal/core/model/model.go`、`internal/ui/window/settings_view.go` | AI 设置、登录检查、一次性子进程、流式草稿 |
| 9 | `e2e/git_layout_darwin_test.go`、`e2e/git_workbench_darwin_test.go` | 桌面回归、截图和操作验收 |

以下任务按编号执行。测试片段给出夹具输入与关键断言。已有仓库夹具可在同包内复用，实际操作结果以 Git 索引、工作区字节、提交对象和请求应答为准。

### Task 1: Git 写入协议、串行执行与刷新

**Files:** Create `internal/core/ipc/git_write.go`, `internal/core/ipc/git_write_test.go`, `internal/core/client/git_write.go`, `internal/ui/daemon/git_write.go`, `internal/ui/daemon/git_write_test.go`; modify `internal/core/ipc/frame.go`, `internal/core/ipc/control.go`, `internal/core/client/client.go`, `internal/ui/daemon/daemon.go`, `internal/ui/daemon/inspection.go`.

**Interfaces:**

- Consumes `envscrub.Environ() []string`, `ipc.Negotiate(Hello, Hello) (Welcome, error)`, `(*Daemon).openInspectionRoot(ipc.Control)` and `(*Daemon).gitChangedLocked(sessionID string)`.
- Produces `ipc.GitWriteV1 uint64 = 1 << 25`, `ipc.SSHGitWriteV1 uint64 = 1 << 26`, `Control.GitWrite *ipc.GitWriteRequest`, `Result.GitWrite *ipc.GitWriteResult` and `InspectionResult.GitWriteMode ipc.GitWriteMode`. Register flags in `LocalHello` when their server handler lands. `GitWriteMode` values are `local`, `ssh`, `terminal`, with zero value read-only for absent data.
- Produces `GitWriteRequest{Action GitWriteAction, Paths [][]byte, Diff DiffKind, Token string, Lines []GitPatchLine, Hunk int, Message string, Amend bool, SkipHooks bool, Confirmed bool, UndoID string, ContentBytes int64}` and `GitPatchLine{Hunk, Line int}`. `GitWriteResult{Status GitWriteStatus, Code string, ExitCode int, Stdout, Stderr, HookOutput []byte, Truncated bool, Token, Head, Message, UndoID string, Undo []GitUndoEntry}`. Status values are `success`, `failure`, `credentialsRequired`, `hookRejected`, `cancelled`, `conflict`, `readOnly`, `indeterminate`. `GitUndoEntry{ID string, Path []byte, CreatedAt time.Time, Pending bool}`. Task 5 adds `Data`, `Mode` and `Exists` to the result for editor reads.
- Produces `(*client.Client).GitWrite(ctx context.Context, scope ipc.Control, req ipc.GitWriteRequest, content io.Reader) (ipc.GitWriteResult, error)`, `(*Daemon).gitWrite(ctx context.Context, scope ipc.Control, request ipc.GitWriteRequest, content io.Reader) ipc.GitWriteResult` and `(*gitWriteRepo).run(ctx context.Context, stdin io.Reader, args ...string) ipc.GitWriteResult`. The scope uses the selected Git `SessionID`/`TabID` and its resolved root. `gitWriteRepo` owns the canonical worktree identity and the lock for its absolute Git common dir.

- [ ] **Step 1: Write the failing tests.** `TestGitWriteNegotiation` asserts `old × new` in both orders yields `GitV1` without `GitWriteV1`, and an old hello cannot send `gitWrite`. `TestGitWriteSerialAndEnvironment` runs two canonical aliases of one repo plus another repo and checks same-repo maximum active writers `== 1`, different repos overlap, and `readDuration < blockedWriteDuration`. A temporary hook/command fixture asserts `GIT_TERMINAL_PROMPT == "0"`, `CLAUDECODE == ""`, user config and `SSH_AUTH_SOCK` survive, output is bounded, and a failed or canceled operation that started Git refreshes exactly once. `TestGitWriteBody` covers a 3 MiB request split below `ipc.MaxFrame`, an incomplete upload, and cancellation during execution.
- [ ] **Step 2: Run red.** `go test ./internal/core/ipc ./internal/core/client ./internal/ui/daemon -run 'TestGitWrite(Negotiation|SerialAndEnvironment|Body)$' -count=1` must fail for the absent protocol and execution path.
- [ ] **Step 3: Implement.** Use a typed `gitWrite` dispatcher before the existing synchronous inspection switch. Check the negotiated capability before accepting data. Use request-correlated `GitWriteData` frames in `ipc.InspectionChunk` parts, a declared byte length and an `ipc.MaxInspection` transfer bound. Use existing `InspectionFrames` for structured responses, and account for base64 expansion in response-size checks. The client sends `gitWriteCancel` by request ID on cancellation. Peer closure cancels its operations. Parse incrementally with a bounded spool, discard malformed/incomplete bodies before mutation, and keep the peer reader free while a write executes. Keep transport errors separate from structured Git failures. Resolve the root from the selected tab and re-check the canonical Git worktree. Use a context-aware, process-shared advisory lock keyed by canonical common-dir so linked worktrees and independent SSH helpers also serialize. Reuse Unix locking primitives and provide Windows equivalent. Release the lock on every exit. Build argv from typed actions, invoke Git directly, preserve hooks and user configuration, enforce literal pathspecs, and clear inherited Git repository/index redirection variables. Set `GIT_TERMINAL_PROMPT=0`; interactive credential cases return `credentialsRequired` or terminal fallback. Use a 30-second short-operation budget and bounded stdout/stderr with truncation metadata. Notify watchers for affected sessions once per started mutation, even after failure or cancel when a hook could have touched the repo. Before launch, validation and negotiation failures execute no command.
- [ ] **Step 4: Run green.** Repeat Step 2 and run `go test ./internal/core/ipc ./internal/core/client ./internal/ui/daemon -count=1`. Expect both to exit 0.
- [ ] **Step 5: Commit** `feat(git): add negotiated repository write executor`.

### Task 2: 文件暂存和选段、选行补丁

**Files:** Create `internal/ui/daemon/git_patch.go`, `internal/ui/daemon/git_patch_test.go`; modify `internal/ui/daemon/git_write.go`, `internal/ui/daemon/git_diff.go`, `internal/core/ipc/inspection.go`.

**Interfaces:**

- Consumes `(*gitWriteRepo).run`, `ipc.GitWriteRequest`, `ipc.DiffKind` and existing `gitRepository.diff(ctx context.Context, root *os.Root, req ipc.InspectionRequest) (ipc.GitDiff, error)`.
- Produces actions `stage`, `unstage`, `stageAll`, `unstageAll`, `stageSelection`, `unstageSelection`, `discardSelection` and `ipc.GitDiff.PatchToken string`. `selectGitPatch(raw []byte, hunk int, lines []ipc.GitPatchLine, reverse bool) ([]byte, error)` takes zero-based hunk and raw hunk body offsets. Empty `lines` selects one whole `hunk`. `gitApplySelection(ctx context.Context, repo *gitWriteRepo, req ipc.GitWriteRequest) ipc.GitWriteResult` handles the three selection directions. Task 3 wires `discardSelection` through its backup before exposing it.

- [ ] **Step 1: Write the failing tests.** `TestGitStageFile` verifies literal names beginning with `-` or containing `:`/newline where the filesystem permits them, rename old+new, deletion, batched group operations, and undoing a stage in an unborn repo. `TestGitApplySelection` exercises `gitApplySelection` directly and compares `git show :path` and worktree bytes after stage, unstage and discard. Use two hunks, mixed staged/unstaged changes in one file, an untracked text file, one selected insertion or deletion out of adjacent edits, CRLF, a no-final-newline marker, and a truncated/changed token that leaves both sides byte-for-byte unchanged. Task 3 tests discard through the public action with the required backup.

  ```go
  // HEAD has base/old/end, the index has staged/old/end,
  // and the worktree has staged/new/extra/end. Stage the extra line alone.
  if got := git(t, "show", ":path"); got != "staged\nold\nextra\nend\n" {
      t.Fatalf("index = %q", got)
  }
  if got := readWorktree(t, "path"); got != "staged\nnew\nextra\nend\n" {
      t.Fatalf("worktree = %q", got)
  }
  ```
- [ ] **Step 2: Run red.** `go test ./internal/ui/daemon -run 'TestGit(StageFile|ApplySelection)$' -count=1` fails for missing actions or incorrect target bytes.
- [ ] **Step 3: Implement.** Stage via `git add -A` with literal paths. Unstage with `git restore --staged` against `HEAD`, or the Git object-format-specific empty tree for an unborn branch. For group actions derive the requested group from fresh status under the lock, protecting unresolved conflicts and avoiding argv limits with NUL-delimited pathspec input. Keep paths as bytes in IPC and use distinct old/new paths for renames. File buttons operate on the displayed side. Derive `PatchToken` from the exact raw diff, side and paths. Reload and compare it immediately before mutation. Ignore-whitespace and fold views map selections back to the original raw lines, and disable partial actions where mapping is unavailable. For reverse operations, choose the requested edit against the actual reverse preimage before serializing the selected patch in forward order for `-R`. Keep selected deletions/additions and turn unselected preimage lines into context, omit unselected postimage additions, recompute hunk ranges/counts and attach end-of-file markers to the correct line. Use `git apply --cached` for staging, `git apply --cached -R` for unstaging, and `git apply -R` for worktree discard. An untracked text file gets a new-file patch for partial staging and an existing-file edit for partial discard. A request that discards the whole untracked file goes through Task 3's trash action. Reject context-only selections, binary, truncated and structurally unsupported patches with a reason and leave file-level actions available where safe.
- [ ] **Step 4: Run green.** Repeat Step 2 and run `go test ./internal/ui/daemon -run 'TestGit' -count=1`. Expect exit 0 and the index/worktree assertions to pass.
- [ ] **Step 5: Commit** `feat(git): stage files and apply selected diff lines`.

### Task 3: 撤销、废纸篓与本机恢复记录

**Files:** Create `internal/ui/daemon/git_undo.go`, `internal/ui/daemon/git_undo_test.go`; modify `internal/ui/daemon/git_write.go`.

**Interfaces:**

- Consumes `gitApplySelection`, `trashInspectionPath(ctx context.Context, path string) (string, error)`, `ipc.GitUndoEntry` and the repository lock from Task 1.
- Produces actions `discardFile`, `discardSelection`, `listUndo`, `restoreUndo`, `newGitUndoStore(dataDir string, now func() time.Time) *gitUndoStore`, `(*gitUndoStore).prepare(repoKey string, path []byte, before gitFileSnapshot) (string, error)`, `(*gitUndoStore).finish(id string, after gitFileSnapshot) error`, `(*gitUndoStore).list(repoKey string) ([]ipc.GitUndoEntry, error)` and `(*gitUndoStore).restore(ctx context.Context, repo *gitWriteRepo, id string) ipc.GitWriteResult`. `gitFileSnapshot{Exists bool, Mode uint32, Digest string, TrashPath string, Data io.Reader}` represents identity and optional payload. Task 4 uses the same local store for SSH records.

- [ ] **Step 1: Write the failing tests.** `TestGitUndoTracked` asserts discard reverts worktree to index or reverses only selected lines. Restore must recover bytes and mode with the index untouched. Replace the target after discarding and assert `Status == conflict` and the replacement stays intact. `TestGitUndoTrashAndRetention` injects the trash fixture and clock, verifies untracked content can return from trash, preserves an occupied destination, retains 20 of 21 entries and expires an entry at seven days across daemon restart. `TestGitUndoFailure` simulates disk failure before mutation and a failed mutation after prepare. Require original bytes or a durable, recoverable pending entry, with no false success toast.
- [ ] **Step 2: Run red.** `go test ./internal/ui/daemon -run 'TestGitUndo(Tracked|TrashAndRetention|Failure)$' -count=1` fails for the missing recovery path.
- [ ] **Step 3: Implement.** Store per-entry metadata and payload under `<data-dir>/git-undo/v1` with owner-only permissions, atomic publication and durable preimage before any tracked discard. Record path, worktree and host identity, type/mode and before/after fingerprints. Use rooted snapshots, preserve binary and symlink identity without following links outside the worktree, and surface unsupported types safely. Restore tracked files from the index with `git restore --worktree` or apply the selected reverse patch. Keep staged content intact. Use system trash for untracked files and retain its recoverable locator or a protected backup when the OS does not return a locator. For supported renames or multiple paths, prepare every preimage before the first mutation and record per-path outcomes. Compare the postimage and write without clobbering an occupied destination. Retain pending records after ambiguous errors, surface them for reconciliation, and prune expired records and their owned payloads without deleting OS trash. Return `UndoID` once a recoverable discard succeeded. Successful restore consumes the record only after the repository change is durable.
- [ ] **Step 4: Run green.** Repeat Step 2, then `go test ./internal/ui/daemon -run 'TestGitUndo|TestTrash' -count=1`. Expect exit 0.
- [ ] **Step 5: Commit** `feat(git): keep recoverable snapshots before discard`.

### Task 4: SSH 短写协议、远端撤销与旧版回退

**Files:** Create `internal/core/ssh/transport/git_write.go`, `internal/core/ssh/transport/git_write_test.go`, `internal/ui/daemon/git_write_ssh_test.go`; modify `internal/ui/daemon/remote_tools.go`, `internal/ui/daemon/pty_host.go`, `internal/ui/daemon/pty_remote_tools.go`, `internal/ui/daemon/git_write.go`, `internal/core/ipc/remote.go`, `internal/core/ipc/frame.go`, `internal/ui/app/main.go`.

**Interfaces:**

- Consumes `findRemoteHost`, `dialRemoteTool`, `gitWriteRepo.run`, `gitUndoStore`, and `ipc.SSHGitWriteV1` from Tasks 1 and 3.
- Produces `sshTool` names `gitWriteProbe` and `gitWrite`, `RemoteTool.GitWrite *ipc.GitWriteRequest`, `(*transport.Process).GitWriteCapabilities(ctx context.Context) (uint64, error)`, `(*transport.Process).GitWrite(ctx context.Context, directory string, req ipc.GitWriteRequest, content io.Reader, prepare func(ipc.GitUndoPreparation, io.Reader) error) (ipc.GitWriteResult, error)` and `daemon.RunGitWriteHelper(ctx context.Context, input io.Reader, output io.Writer) error`. `ipc.GitUndoPreparation{Path []byte, Size int64, Mode uint32, Exists bool, Token, TrashPath string}` identifies the remote preimage. `InspectionResult.GitWriteMode` is `ssh` only after both the PTY host and actual SSH server negotiate support.

- [ ] **Step 1: Write the failing tests.** `TestSSHGitWriteCapability` covers legacy PTY host, missing/old remote helper, new helper and reconnect to a different helper version. Legacy combinations preserve a working read request and never execute an SSH write. `TestSSHGitWriteRoundTrip` uses an isolated SSH server with two independent clients. Assert argv/path bytes, serialization across helper processes, a fixture clean filter finishing after 3 seconds, output/result preservation, stage/unstage/discard, and cancellation of a queued write. `TestSSHGitUndoDisconnect` disconnects before local backup ack and after executing a write. The first case leaves the worktree untouched. The second returns `indeterminate`, refreshes, retains recoverable metadata and never runs an automatic retry. Include 3 MiB, 3 MiB+1, remote trash and restoration with a conflicting new file.
- [ ] **Step 2: Run red.** `go test ./internal/core/ssh/transport ./internal/ui/daemon -run 'TestSSHGit(WriteCapability|WriteRoundTrip|UndoDisconnect)$' -count=1` fails for missing capability/handlers.
- [ ] **Step 3: Implement.** The existing `sshTool` Git read action uses `Process.GitCommand` and an SSH shell on the server. Add an authenticated host control for the typed write protocol, then open a dedicated SSH exec channel for the fixed `ohtty git-write-helper` command. Negotiate the remote helper's capabilities via a framed hello. Bind probe results to the current SSH connection generation and re-check on write. Send resolved POSIX root and typed request over stdin. Keep Git output separate from protocol stdout. On the daemon-to-PTY-host leg, use Task 1's bounded and correlated frames after `hostAuth`, with a preparation frame and ack routed to the initiating daemon. Reuse the same exchange over SSH and share the repo lock across helper processes. One short request allows preparation, data and ack before one final result within the 30-second execution budget. For tracked discards and partial discards of untracked text up to 3 MiB, the helper waits for durable local snapshot acknowledgment under the same lock and revalidates before mutation. Larger files require fresh explicit confirmation tied to the snapshot token and omit payload backup. For whole-file untracked discard, prepare a unique remote trash locator before the move and keep a local record, including metadata-only above 3 MiB after confirmation. Restore via the same helper with guarded destination and streamed payload or validated trash locator. Mark any lost reply after acceptance as indeterminate and refresh. Cache neither operation authorization nor an old probe across reconnect. Preserve read-only fallback and surface interactive cases via terminal. Long-task progress and askpass forwarding remain second-phase work.
- [ ] **Step 4: Run green.** Repeat Step 2 and run `go test ./internal/core/ssh/... ./internal/ui/daemon -count=1`. Expect exit 0 and exact Git/file state assertions.
- [ ] **Step 5: Commit** `feat(git): add negotiated SSH short writes`.

### Task 5: 差异工作区编辑和 `.gitignore`

**Files:** Create `internal/ui/daemon/git_edit.go`, `internal/ui/daemon/git_edit_test.go`; modify `internal/ui/daemon/git_write.go`, `internal/ui/daemon/git_undo.go`, `internal/core/ipc/git_write.go`, `internal/core/ssh/transport/git_write.go`.

**Interfaces:**

- Consumes the Task 1 request body, Task 3 rooted snapshot and Task 4 SSH short write transport.
- Produces actions `readWorktree`, `saveWorktree`, `ignorePath` and `GitWriteResult.Data []byte`, `Mode uint32`, `Exists bool`. `readWorktree` returns a content fingerprint in `Token` and full editable bytes or an explicit oversized/unsupported result. `saveWorktree` requires that token and a request body. Overwrite uses the current token returned with `conflict`. `gitReadWorktree(root *os.Root, path []byte) ipc.GitWriteResult` and `gitSaveWorktree(root *os.Root, path []byte, expected string, content io.Reader) ipc.GitWriteResult` share the same fingerprinting rule.

- [ ] **Step 1: Write the failing tests.** `TestGitWorktreeEditConflict` loads text, replaces the file externally with a same-length file and preserved mtime, and expects `conflict` and preserved external bytes on save. Test reload and confirmed overwrite, a further edit after the prompt, and that an edited symlink cannot escape the repo. `TestGitWorktreeEditBytes` checks executable mode, CRLF, absence of final newline, index unchanged, and refusal to edit truncated/binary preview bytes. `TestGitIgnoreLiteralPath` checks spaces and Git ignore metacharacters, verifies `git check-ignore` selects exactly the intended path, and verifies repeat invocation adds no duplicate or staged change.
- [ ] **Step 2: Run red.** `go test ./internal/ui/daemon -run 'TestGit(WorktreeEditConflict|WorktreeEditBytes|IgnoreLiteralPath)$' -count=1` fails for the missing edit operations.
- [ ] **Step 3: Implement.** Load real worktree bytes for the editor via the selected repo and validate text eligibility before editing. Use content, existence, file identity and mode in the fingerprint. Recheck under the writer lock immediately before same-directory atomic replacement and use a platform-appropriate rooted rename. Preserve path and mode, issue `conflict` with the current fingerprint, and let the app explicitly request overwrite against that version. Keep the draft until saved or the user requests reload. Share the guarded write for `.gitignore`, escaping literal Git ignore syntax and appending one repository-root-relative entry to the existing file. For nonrepresentable line-delimited names, preserve existing content and show a reason. Apply the same logic on the SSH helper. Existing preview limits still apply until the user opens the large-file view. When a full edit exceeds the negotiated transfer bound, offer terminal editing.
- [ ] **Step 4: Run green.** Repeat Step 2 and run `go test ./internal/ui/daemon ./internal/core/ssh/transport -run 'TestGit|TestSSHGit' -count=1`. Expect exit 0.
- [ ] **Step 5: Commit** `feat(git): save worktree edits with external change checks`.

### Task 6: A 稿工作台、改动操作和最近撤销面板

**Files:** Create `internal/ui/window/git_workbench.go`, `internal/ui/window/git_workbench_changes.go`, `internal/ui/window/git_diff_workbench.go`, `internal/ui/window/git_workbench_test.go`; modify `internal/ui/window/git.go`, `internal/ui/window/git_details.go`, `internal/ui/window/inspection.go`, `internal/ui/daemon/git_diff.go`, `internal/ui/daemon/remote_tools.go`, `internal/core/ipc/inspection.go`, `e2e/git_layout_darwin_test.go`.

**Interfaces:**

- Consumes `(*Window).gitPage`, `gitList`, `gitDiff`, `startFileGitHistory`, existing `gitSelection`, `ipc.GitDiff.PatchToken`, `ipc.GitWriteMode` and `(*client.Client).GitWrite`.
- Produces `gitWorkbenchView` values `changes`, `history`, `branches`, `stash`, `(*Window).gitWorkbench(c *ui.Context)`, `(*Window).gitWorkbenchChanges(c *ui.Context, footer func())`, `(*Window).requestGitWrite(req ipc.GitWriteRequest, content []byte, done func(ipc.GitWriteResult))` and `(*Window).showGitTerminalAction(req ipc.GitWriteRequest)`. `gitWorkbenchChanges` leaves space for the commit footer from Task 7. The preference key combines local/host identity and resolved worktree, plus per-tab selection/scrolling in existing inspection state.
- Extends `gitDiff` with `InspectionRequest.GitPreviewSide string` (`before` or `after`), `GitPreviewOffset int64` and `GitPreviewToken string`. `GitDiff.BeforeSize`, `GitDiff.AfterSize` are `int64`. A preview request returns `GitDiff.Preview *ipc.GitDiffPreview`, where `GitDiffPreview{Data []byte, Size int64, MIME string, Token string}` describes one side and one bounded byte page. Subsequent pages require the same token and reset on a mismatch.

- [ ] **Step 1: Write the failing tests.** `TestGitWorkbenchViews` checks default Changes, four labeled views, history pagination and detail routes, plus minimum 220/default 280 width and repo-specific persisted width. `TestGitWorkbenchChanges` checks the staged/unstaged/rename/conflict row identities, stable counts and selection after refresh, and a 10,000-row projection with bounded visible rendering. `TestGitWorkbenchWriteActions` drives staged/unstaged row and hunk actions, passes raw line IDs, opens recent undo with the returned ID, checks its restore toast and edit conflict choices, and asserts old SSH mode opens a reviewable terminal intent with no `GitWrite` request.
- [ ] **Step 2: Run red.** `go test ./internal/ui/window -run 'TestGitWorkbench(Views|Changes|WriteActions)$' -count=1` fails for the missing projections and routes.
- [ ] **Step 3: Implement the shell and list.** Use the existing split and virtual list primitives. Place repo/branch/ahead-behind, refresh, worktree, and `改动 / 历史 / 分支 / 储藏` in the top bar. Keep current branch display read-only in P1. Keep four segments visible at narrow widths and move secondary actions into `⋯`. Tabs drive left and right bodies. History reuses current paged log/details and T63 alignment. Branches and Stash show a relevant icon and one line of copy. Changes uses staged, unstaged including untracked, and conflict groups, group counts and bulk actions. Support flat or collapsible directory trees, fixed right-aligned line counts, rename arrow, checkbox selection and stable `(path, diff kind)` keys. Wire Files tab, Finder for supported local paths, copy path, `.gitignore`, and the existing file-log action to context menus. Keep conflict display and explicit terminal resolution available. Update the T63 desktop test to open `历史` before locating history controls.
- [ ] **Step 4: Implement the diff and action feedback.** Keep `editor`/`diffview`, syntax highlighting, unified/split, whitespace and context fold controls. Add hunk/line selection actions using raw offsets, supported sides and localized unavailable reasons. Binary displays size changes. Recognized images compare side by side or in overlay. Obtain sizes from blob metadata or worktree stat. Defer payloads over 3 MiB and explicit image preview loads, and load one bounded page at a time on expansion via local rooted reads or the existing SSH read transport. Keep decoded images within Tango's display budget, validate page token and keep large previews outside partial patch selection. Use Tango's editor on the worktree side. `⌘S` saves, with `覆盖` or `重新载入` on external change. Keep the old view available during refresh, restore its scroll anchor, cancel outdated diff requests and scope callbacks to the initiating tab/repo. Implement the `最近撤销` panel under Changes `⋯`, show toast with `恢复` for returnable discards, and offer terminal for credentials, interactive Git or legacy SSH. Reuse the matching repo's local/SSH terminal routing and shell literal escaping. Show a preview of the command or patch instructions to the user for execution. Bind `⌘1–4`, Space, J/K and `⌘F` only where focus permits, preserving text editing and terminal shortcuts.
- [ ] **Step 5: Run green.** Repeat Step 2, then `go test ./internal/ui/window -count=1`. Expect exit 0, with stable rows and no stale callbacks.
- [ ] **Step 6: Commit** `feat(git): show the changes-first workbench`.

### Task 7: 提交、修改上次、hook 失败和撤回提交

**Files:** Create `internal/ui/daemon/git_commit.go`, `internal/ui/daemon/git_commit_test.go`, `internal/ui/window/git_commit.go`, `internal/ui/window/git_commit_test.go`; modify `internal/ui/daemon/git_write.go`, `internal/ui/window/git_workbench.go`.

**Interfaces:**

- Consumes `(*gitWriteRepo).run`, `ipc.GitWriteResult`, `gitWorkbenchChanges`, `requestGitWrite` and `showGitTerminalAction`.
- Produces actions `commit`, `commitMessage`, `softUndoCommit`, `gitCommit(ctx context.Context, repo *gitWriteRepo, req ipc.GitWriteRequest) ipc.GitWriteResult` and `(*Window).gitCommitComposer(c *ui.Context)`. The `commitMessage` action returns `Result.Message` and `Result.Head`. Amend, skip confirmation and soft reset bind to the expected `HEAD` using `Request.Token`. The composer exposes its repo-scoped draft to Task 8.

- [ ] **Step 1: Write the failing tests.** `TestGitCommitHookRetry` rejects with a custom `core.hooksPath`, records real hook output and runs hooks again on retry. An explicit one-shot bypass succeeds without changing repo config. Signing failure is `failure`, absent credentials use `credentialsRequired` when identified, and missing/empty message is validated. `TestGitCommitAmendAndSoftUndo` checks full original message, amend of message alone, stale HEAD refusal, unchanged index/worktree bytes after `reset --soft HEAD~1`, staged changes after reset and an unavailable initial commit. `TestGitCommitSSH` reuses Task 4's fixture to run commit/amend/soft reset, wait for a hook that takes longer than 3 seconds, and assert failed hook output. `TestGitCommitComposer` asserts `⌘↵` submit, rune 72/73 boundary, no ordinary commit while nothing is staged, both retry and skip confirmations per task request, output display and draft retention.
- [ ] **Step 2: Run red.** `go test ./internal/ui/daemon ./internal/ui/window -run 'TestGitCommit(HookRetry|AmendAndSoftUndo|SSH|Composer)$' -count=1` fails for missing actions or UI intent.
- [ ] **Step 3: Implement.** Commit with `git commit -F -`, add `--amend` only on request, and preserve repo signing, config and hooks. Classify hook failure using hook child status from Git Trace2 event output captured privately, with stdout/stderr shown in a localized diagnostic. Distinguish pre-commit, prepare-commit-msg and commit-msg failure from nonblocking post-commit output. Only confirmed skip uses a per-invocation `-c core.hooksPath=<system null device>` override. Never persist it. Retain draft and show `重试`, `跳过 hooks 提交` and `在终端中运行`. The retry dialog repeats the same current intent, and the skip dialog shows the bypass. Hand-interactive Git uses preview in the terminal. Fetch the full previous message on `修改上次`, restore the pre-amend draft if that toggle is cleared, and keep contexts isolated across repos. Commit button uses staged file count and supports message-only amend when `HEAD` exists. Put `撤回上次提交` in `⋯`, confirm the expected commit and verify a parent and the absence of an active merge/rebase before `git reset --soft HEAD~1`. Preserve existing staged and unstaged content and refresh.
- [ ] **Step 4: Run green.** Repeat Step 2 and run `go test ./internal/ui/daemon ./internal/ui/window -run 'TestGit' -count=1`. Expect exit 0.
- [ ] **Step 5: Commit** `feat(git): commit and recover from hook failures`.

### Task 8: 默认 AI 流式生成提交说明

**Files:** Create `internal/core/ipc/git_message.go`, `internal/core/client/git_message.go`, `internal/core/agent/git_message.go`, `internal/core/agent/git_message_test.go`, `internal/ui/daemon/git_message.go`, `internal/ui/daemon/git_message_test.go`, `internal/ui/window/git_message.go`, `internal/ui/window/git_message_test.go`; modify `internal/core/ipc/frame.go`, `internal/core/ipc/control.go`, `internal/core/client/client.go`, `internal/ui/daemon/daemon.go`, `internal/core/model/model.go`, `internal/ui/window/git_commit.go`, `internal/ui/window/settings_view.go`.

**Interfaces:**

- Consumes `Settings.AgentChoices["local"]`, `Settings.AgentPaths`, T61 login-state recognition in `chat_takeover.go`, `gitRepository.run`, the remote staged-diff read runner, `envscrub.Filter` and Task 7's draft.
- Produces `Settings.GitCommitAI model.GitCommitAISettings` with `Provider agent.ID` and `Disabled bool`; zero value follows the app's remembered local AI choice. `ipc.GitMessageEvent{Token string, Text string, Status string, Detail string, Truncated bool}`. Controls `gitMessageStatus`, `gitMessageStart`, `gitMessageCancel` use `GitWriteV1` and request-scoped event frames. `(*client.Client).GenerateGitMessage(ctx context.Context, scope ipc.Control, onEvent func(ipc.GitMessageEvent)) error`. `agent.StreamGitMessage(ctx context.Context, id agent.ID, executable string, prompt io.Reader, emit func(string)) error` receives a bounded input and only yields assistant text. `gitCommitPrompt(files, diff []byte) (prompt []byte, truncated bool)` implements the diff budget.

- [ ] **Step 1: Write the failing tests.** `TestGitMessageProvider` uses fake Claude/Codex executables and verifies streamed assistant fragments, noninteractive auth status, ignored tool/diagnostic events, and clean child env. `TestGitMessagePrompt` probes `200<<10` and `200<<10+1`, checks full staged file names and a bounded UTF-8-safe diff excerpt, and uses a fake provider to assert that unstaged bytes never arrive. `TestGitMessageDraft` checks unauthenticated and unsupported states, stop/cancel, late fragments scoped by token/tab, and an editable retained partial draft. Use an isolated fake provider and assert no conversation, pane or sidebar entry appears.
- [ ] **Step 2: Run red.** `go test ./internal/core/agent ./internal/ui/daemon ./internal/ui/window -run 'TestGitMessage(Provider|Prompt|Draft)$' -count=1` fails for missing generation and UI handling.
- [ ] **Step 3: Implement.** Add settings for provider override and disable. With no override use the remembered local AI. If none is selected, show a reason. Probe supported local Claude and Codex with noninteractive login checks against their configured executable and home. Recognize login-required consistently with T61 and reuse its provider classification where applicable. Use the native structured streaming formats with tool access disabled and a temporary empty working directory. Use the configured provider and scrubbed environment, with no app chat/session creation. Supply only staged paths and a capped staged diff (`git diff --cached`, no external diff/text conversion) through stdin. Above 200 KB send the file list and truncated diff and display the truncation notice. The remote path obtains the staged content via the read channel, then calls the provider locally. Use request-correlated events and cancellation to clean up the process. Display assistant fragments only, keep accumulated text editable after completion or stop, ignore late events and preserve drafts across tab changes. Recheck auth at generation start and project an auth failure back to the disabled state with its reason.
- [ ] **Step 4: Run green.** Repeat Step 2 and run `go test ./internal/core/agent/... ./internal/ui/daemon ./internal/ui/window -run 'TestGitMessage|Test.*Auth' -count=1`. Expect exit 0 without contacting real providers.
- [ ] **Step 5: Commit** `feat(git): stream an AI-generated commit message`.

### Task 9: 桌面验收与截图

**Files:** Create `e2e/git_workbench_darwin_test.go`; use `e2e/git_layout_darwin_test.go` for T63 regression. Keep screenshot artifacts outside the worktree.

**Interfaces:**

- Consumes `workspaceFixture`, `ohttyWindow`, `automation.Launch(t, repositoryRoot, "--data-dir", root, "--appearance", appearance)`, existing SSH and provider fixtures, and accessibility labels from Tasks 6–8.
- Produces `TestE2EGitWorkbench`, fed `OHTTY_T64_EVIDENCE`, and PNGs named `<scene>-<theme>-<width>.png` under `../outputs/agent-terminal-design/qa/t64/` relative to the worktree.

- [ ] **Step 1: Write the acceptance assertions.** Use a repo with mixed index/worktree edits, untracked and conflicted files, long rename and branch names, more commits than one history page, colored diff, image and large file. Assert bounds for four view selectors, split, count columns, selected diff, overflow and composer at 1440px and approximately 1100px with the app sidebar open. Exercise whole-file and selected-line staging, discard and toast restore, edit with external-change conflict, hook failure/retry and explicit skip, amend, soft undo, AI stream/stop/disabled and old/new SSH fallback. Assert Git state from the same fixtures. Check discoverability through accessibility roles and focus handling of global and editor shortcuts. Keep the `bce9449` regression test for progress, errors and scan-limit placement passing.
- [ ] **Step 2: Confirm regression detection.** At a known checkpoint before Task 6, use an isolated build with the new test and shared fixtures. `TANGO_E2E=1 go test ./e2e -run '^TestE2EGitWorkbench$' -count=1` must fail to find the new four-segment control. On the final branch, run the acceptance test first without screenshot export and investigate real failures before taking captures.
- [ ] **Step 3: Run green and capture.** Resolve `qa_dir` to `$(pwd -P)/../outputs/agent-terminal-design/qa/t64`, create it and run `OHTTY_T64_EVIDENCE="$qa_dir" TANGO_E2E=1 go test ./e2e -run '^(TestE2EGitWorkbench|TestE2EGitLayout)$' -count=1`. Set `HOME` per isolated fixture, preserve necessary Go cache paths as in T63, and pass fixture-owned `--data-dir` to every app launch. Save `changes`, `history`, `commit-hook`, `recent-undo`, and `ssh-read-only` scenes in light/dark at 1440 and approximately 1100, plus the Git discovery regression. Inspect PNGs for readability, no clipping or overlap, and correct flat/tree rows, fixed numeric columns, scroll and diff fit. Record actual widths and accessible bounding assertions with the evidence.
- [ ] **Step 4: Run final verification.** `go test ./... -count=1`, `go test -race ./internal/core/ipc ./internal/core/client ./internal/ui/daemon ./internal/core/ssh/transport`, `go vet ./...`, `GOOS=linux go vet ./...`, `GOOS=windows go vet ./...` and `git diff --check` must exit 0. Verify the screenshot files exist, open and cover both themes and widths.
- [ ] **Step 5: Commit** `test(git): cover the changes workbench on desktop`. Include the exterior QA path and results in the review handoff.
