# T76 文件工作台 P2 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在本地文件页标出 Agent 改动与用户覆盖，并列出最近三个 AI 改动文件。

**Architecture:** daemon 从已确认的本地终端轮次提取精确路径，结束时检查 Git 和 mtime 以补充归因，再将结果与会话记录的字节偏移原子写入现有 store。文件页沿用 P1a 的 `gitStatus`、Git 版本通知和虚拟树，按能力位显示归因。隐私开关由 daemon 执行。

**Tech Stack:** Go 1.27、标准库、现有原子 JSON store、IPC v2、Tango 自绘 UI 与 macOS Tango Automation。

**Spec:** [设计 §3、§4 P2、§5、§8 和 §9 P2](../specs/2026-12-02-files-workbench-design.md) · [方案 C](../specs/assets/2026-12-02-files-workbench-directions.html) · [P1a](2026-12-02-files-workbench-p1a.md) · [P1b](2026-12-03-files-workbench-p1b.md)

## Global Constraints

- 在 `feat/files-workbench-p2` 从 `3fb9f59` 实现；Task 6 前先 rebase 到最新本地 main（T75 面板样式可能已合入，会碰 file_context/projects/inspection.go），冲突保留双方行为。沿用 P1a/P1b 的本地文件工作台、T69 保存与冲突流程和已有 Agent 钩子配置。
- 新增可见及无障碍文案一律放在 `internal/core/i18n`，中英同步。路径显示用 `inspectLabel`。Git 与 IPC 路径身份沿用原字节。
- 归因范围是 Agent 所在本地 pane 在轮次结束时的当前目录所属仓库。沿用 P1a 的子仓库隔离。外部 notify、SSH、Chat 页轮次和钩子测试事件不进入 P2。
- 会话记录只提取文件路径。校验使用的身份、字节偏移和轮次时刻仅供 daemon 工作。消息、补丁内容、命令和工具参数其余字段不得写入 P2 持久化、日志或 IPC。
- 每仓库最多 500 个归因路径，最多 50 个仓库，超限淘汰最旧。Git 改动消失即失效。旧状态文件默认开启，旧 daemon 支持的 Git 标记照常显示。
- 应用代码放 `internal/{ui,core}/<module>`，Go 单元测试随包，E2E 放 `e2e/`。仓库根保留唯一 Go 文件 `main.go`。实施提交用作者 `tango <903300326@qq.com>`，提交消息无 trailer。
- 测试使用临时 HOME 和临时 Git 仓库，桌面 app 使用独立 `--data-dir`。隔离 `CLAUDE_CONFIG_DIR`、`CODEX_HOME`、SSH 环境与凭据。热升级沿用 README 的 `exec-clean`。桌面 E2E 照 P1a/P1b 的方式在隔离 profile 中直接运行（「不弹窗」约定只针对 MinCode 会话），运行前用 agent-progress note 告知。
- 交付检查包含 `GOWORK=off CGO_ENABLED=1 go test ./...`、`gofmt -l internal e2e main.go`、`GOWORK=off go vet ./...` 和 Linux/Windows 的 `GOWORK=off CGO_ENABLED=0 GOOS=<os> go vet ./...`。

## Review Focus

- 末行只写了一半、会话日志被替换或截短时，游标保持有效记录边界并防止旧轮次重放。任务 2、3。
- 同一轮的终端提交、Prompt hook、Stop 与 notify 有重复或乱序时，保留一个开始和一个结束，热升级前后的完成通知只归因一次。任务 3。
- 两个会话重叠期间，编辑器成功保存与归因写入交错时，保存仍覆盖精确归因，失败或冲突不覆盖。任务 4。
- 文件页固定在子目录，另一个子目录的改动仍在时，局部 Git 状态不能清除范围外的标记。失败的 Git 请求也不能清除记录。任务 4。
- 隐私关闭时仍在读的 P2 任务必须在设置确认前退出，聊天交接不受影响。关闭期间收到的轮次、迟到的 UI 回包和重开后的首轮不能恢复那段时间的归因。任务 3、5。

---

## File Structure

| 文件 | 职责 |
| --- | --- |
| `internal/core/store/{store,files_ai}.go` | 同一 profile store 下的独立原子快照，避免归因进入广播的 `model.State`。 |
| `internal/ui/daemon/files_ai_transcript.go`、`files_ai_transcript_json.go`、`chat_transcript.go` | provider 身份和日志位置、增量偏移、路径提取。 |
| `internal/ui/daemon/files_ai_turn.go`、`daemon.go`、`hooks.go`、`terminal_attention.go` | 本地轮次生命周期、去重、调度、恢复和隐私闸门。 |
| `internal/ui/daemon/files_ai_attribution.go`、`inspection.go` | 一次性 Git/mtime 归因、用户保存覆盖及 Git 状态失效。 |
| `internal/core/model/model.go`、`internal/core/ipc/{frame,inspection}.go` | 可缺省的开关、能力位和可选归因字段。 |
| `internal/ui/window/{files,files_git,files_editor,files_ai,window,settings_view,notifications}.go` | 索引、树 chip、状态栏、最近文件、设置和刷新。 |
| `internal/core/i18n/locales/{fileWorkspace,settings}.{en,zh-CN}.json` | 中英文标签、模板与设置文案。 |
| 各包的 `*_test.go`、`internal/ui/daemon/testdata/files_ai/`、`e2e/files_workbench_ai_darwin_test.go` | 固定样本、协议、热升级、隐私、交互和截图。 |

## Task 1 — 持久化归因和续读状态

**Files**

- Modify `internal/core/store/store.go`。
- Create `internal/core/store/files_ai.go`、`internal/core/store/files_ai_test.go`。

**Interfaces**

- Consumes `(*store.Store).Directory() string` 和 `Store.Save` 的同目录临时文件、sync、原子替换实现。
- Produces `(*store.Store).LoadFilesAI() (store.FilesAIState, error)`、`(*store.Store).SaveFilesAI(store.FilesAIState) error` 和 `(*store.FilesAIState).TrimMarks()`。快照包含 `Repositories map[string][]store.FileAIMark`、`Cursors map[model.ConversationKey]store.FilesAICursor`、`Panes map[string]store.FilesAIPane`。为 cursor map 提供 JSON 键编码或使用排序后的条目列表作为磁盘表示。
- `store.FileAIMark` 包含 `Path []byte`、`Agent model.CommandKind`、`SessionID string`、`At time.Time`、`Sequence uint64`、`Source string`（`exact`、`window` 或 `user`，用户保存的 Agent 为空）。`store.FilesAICursor` 包含 provider 根相对的 `Name string`、`FileID string` 和下一段开始的 `Offset int64`。`store.FilesAIPane` 存 pane instance、ohtty session ID、Agent、关联的 `model.ConversationKey`、最近完成的 turn ID/序号/时刻、当前开始来源和时刻、轮次涉及的本地目录。任务 3 定义生命周期，任务 4 定义标记写入时序。

- [ ] **Step 1 — 写失败测试。** `TestFilesAIStoreRoundTrip` 用第二个 Store 实例打开相同测试 profile，断言 `Offset == 4294967297`、路径字节（含无效 UTF-8）、开始时间与最后一轮 ID 保真。旧 profile 无 P2 文件时得到空快照，主 state JSON 和 State 帧无标记。注入原子发布失败后，重读得到完整旧快照。

  ```go
  if got.Cursors[key].Offset != 4294967297 || !bytes.Equal(got.Repositories[repo][0].Path, rawPath) {
      t.Fatalf("cursor or path changed after reopening: %+v", got)
  }
  ```
- [ ] **Step 2 — 写容量失败测试。** `TestFilesAIStoreEvictsOldest` 插入某仓库的 501 个唯一键及 51 个仓库，断言最多 `500` 和 `50`，最旧路径和最旧仓库被淘汰。重复路径只有一条。仓库以最新条目的时刻判断新旧，同一时刻用序号、路径稳定排序。
- [ ] **Step 3 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/core/store -run '^TestFilesAIStore' -count=1`，预期缺少 P2 store 接口。
- [ ] **Step 4 — 实现持久化。** 抽取 `Store.Save` 的原子 JSON 写入供同一 Store 的 `files-ai.json` 使用，保留原文件的验证与权限。归因、游标和完成轮次一起发布。仓库归因记录按原始路径比较，序号随快照持久化。daemon 维护活跃 pane、仍恢复得了的 pane 及其关联 cursor，移除关闭或实例替换后无引用的轮次状态和游标。损坏的可选快照由 daemon 降级为空，主状态照常打开。
- [ ] **Step 5 — 跑 Green。** 重跑 Step 3，再跑 `GOWORK=off CGO_ENABLED=1 go test ./internal/core/store -count=1`，预期 PASS。
- [ ] **Step 6 — 提交。** 暂存本任务文件，提交 `feat: persist file attribution in daemon store`。

## Task 2 — Claude 与 Codex 会话记录的增量路径提取

**Files**

- Create `internal/ui/daemon/files_ai_transcript.go`、`files_ai_transcript_json.go`、`files_ai_transcript_test.go`、`testdata/files_ai/{claude,codex,unknown}.jsonl`。
- Modify `internal/ui/daemon/chat_transcript.go` 的 Codex 查找与打开边界。

**Interfaces**

- Consumes `terminalConversationIdentity(model.Pane) (model.ConversationKey, error)`、`chatProviderRoot(agent.ID) (string, error)`、`claude.OpenHistory(root, project, id string) (*os.File, error)`、`workspaceFileIdentity(*os.File, os.FileInfo) string` 和任务 1 cursor。
- Produces `findCodexRollout(ctx context.Context, root, id string) (string, error)`，返回在 provider 根内的相对文件名。现有 `openCodexRollout(root, id string) (*os.File, error)` 也复用此查找。`openFilesAITranscript(ctx context.Context, key model.ConversationKey, launchCWD string, cursor store.FilesAICursor) (*os.File, store.FilesAICursor, error)` 返回已校验的普通文件、文件名和文件身份。`readFilesAIPaths(ctx context.Context, file io.ReaderAt, span filesAITranscriptSpan) (paths []string, next int64, usable bool, err error)` 的 span 含 `Key model.ConversationKey`、`From, Through int64`、`Start, End time.Time`、`TurnID, CWD string`。输出为绝对路径，`next` 只跨过完整换行记录。

- [ ] **Step 1 — 写失败测试。** `TestFilesAITranscriptPaths` 用 Claude `assistant.message.content[].tool_use` 的四种工具断言绝对路径和带空格、Unicode、转义字符的路径。用 Codex `response_item.payload` 的 `custom_tool_call`（`input` 字符串）与 `function_call`（`arguments` 内的 patch）各提取 Update、Add、Delete；断言工具结果、提示词、其它工具与补丁正文中的假 header 都没有产出。Claude 侧链按既有识别规则跳过。已知无写入记录得到 `usable && len(paths) == 0`，未知 envelope 或不可解析的完整记录得到 `!usable && len(paths) == 0`。

  ```go
  paths, next, usable, err := readFilesAIPaths(t.Context(), bytes.NewReader(records), span)
  if err != nil || !usable || next != wantOffset || !slices.Equal(paths, wantPaths) {
      t.Fatalf("paths=%q next=%d usable=%t err=%v", paths, next, usable, err)
  }
  ```
- [ ] **Step 2 — 写边界失败测试。** `TestFilesAITranscriptLongAndPartial` 生成超过 1 MiB 的 Claude 工具输入和 Codex 补丁，把路径放在长内容前、后和跨缓冲的位置。断言路径齐全、实际读取从 `from` 开始、尾部半行不推进；补齐后仅返回新增完整行的路径。注入 ReaderAt I/O 错误，断言该批无精确结果。`TestFilesAITranscriptIdentity` 断言 profile/原生 ID 不匹配、找不到记录、截短、同名替换、重定向到 provider 根外时只给 fallback。已经定位且身份相符的 Codex 文件在第二轮不走查找，即使另一个 rollout 更新更晚。
- [ ] **Step 3 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/daemon -run '^TestFilesAITranscript' -count=1`，预期缺少路径读取器。
- [ ] **Step 4 — 实现定位。** Claude 用已绑定的原生 ID 和 Agent 启动目录定位项目记录。Codex 优先用已验证 hook、resume 或 handoff 绑定的 thread ID。无 ID 时，抽取聊天交接的 `terminalTranscriptID` 判定与 `readTerminalChatCandidate` 的 `session_meta` 识别，复用已知启动目录、时刻、原生 ID 与 TUI 来源核对，唯一候选才绑定。P2 的候选发现只读 meta，不读取或生成聊天标题。首次在 `sessions`、`archived_sessions` 查找并缓存 provider 根内的相对路径，后续用 `os.Root` 打开缓存并校验普通文件和对象身份。现有 Codex hook 的 rollout 存在性确认共享定位缓存并只查元数据。profile 与 pane 已绑定 profile 不同、记录内可核对的 session/thread ID 矛盾或无法确认唯一候选时回退本轮。沿用 handoff 的 profile 身份定义（规范化 provider 目录的指纹），凭据文件不参与读取。
- [ ] **Step 5 — 实现提取。** 用 `io.SectionReader` 固定本轮起止字节，流式跳过非目标 JSON 字符串及子树，保留必要的工具名、记录身份和路径。Claude 只收 `Edit`、`Write`、`MultiEdit`、`NotebookEdit` 的 `file_path`，可用记录的 `cwd` 解析相对路径。Codex 只在合法 `apply_patch` 块中按行识别 `*** Update File:`、`*** Add File:`、`*** Delete File:`，用 turn context 的 cwd 或已知 pane cwd 解析相对路径。解码 JSON 转义，逐段过滤大字段，避免 `Scanner` 丢弃长行或者 `json.Decoder.Token` 为整段补丁字符串分配内存。每行经校验后才合并路径，完整但未知的记录令整轮改用时间窗。可信的完整边界仍可推进游标。读取错误、失去文件身份或截断后，由下一轮重新建立可信起点。
- [ ] **Step 6 — 跑 Green。** 重跑 Step 3，再跑 `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/daemon -run 'Transcript|Codex.*Identity' -count=1`，预期 PASS。
- [ ] **Step 7 — 提交。** 暂存本任务文件和固定样本，提交 `feat: extract file paths from agent transcript increments`。

## Task 3 — 轮次、热升级与隐私闸门

**Files**

- Create `internal/ui/daemon/files_ai_turn.go`、`internal/ui/daemon/files_ai_turn_test.go`。
- Modify `internal/ui/daemon/{hooks,terminal_attention,daemon,codex_terminal_identity}.go`（chat/chat_handoff/chat_takeover/agent_fork 仅在需要共享定位缓存时做只读复用，不加隐私闸门）、`internal/core/model/model.go` 中的 Settings 与 Clone。

**Interfaces**

- Consumes 任务 1 的快照、任务 2 的定位/读取接口、`receiveHook` 的 pane instance 校验和 `hookDedup`、本地终端已接受的输入、`sessionOwningPane` 以及托管 daemon 的恢复路径。
- Produces `model.Settings.FilesAIMarks *bool`（`json:"filesAIMarks,omitempty"`）和 `(model.Settings).FileAIMarksEnabled() bool`（缺省为 true）。`(*Daemon).startFilesAIRoundLocked(t *terminal, agent model.CommandKind, turnID string, at time.Time, hook bool)` 和 `(*Daemon).finishFilesAIRoundLocked(t *terminal, agent model.CommandKind, turnID string, at time.Time)` 均在 `d.mu` 下采集事件。`filesAIRound` 传给任务 4，包含 pane instance、session、Agent、轮次序号、起止时间、结束 cwd、可能重叠的其它 session 的轮次与目录，以及可用的精确绝对路径。内部为任务 4 提供 `(*Daemon).commitFilesAIRound(round filesAIRound, cursor *store.FilesAICursor)` 接入点，任务 3 先用测试收集器验证轮次和游标。

- [ ] **Step 1 — 写失败测试。** `TestFilesAIRoundLifecycle` 走真实 Prompt、成功入队的终端输入和已验证 Done hook。断言同一轮的 Enter/Prompt 和 Stop/notify 只形成一对事件，Prompt 优先于终端时间。无开始时第二轮用上一轮结束时间，无可用起点时零时间窗。覆盖 CR、LF，排除 bracketed paste 内换行、审批按键、焦点输入与被 takeover 忽略的字节。断言外部 notify 和 SSH 触发后没有任务。用临时 Git fixture 证明终端切目录后以结束 cwd 判定。
- [ ] **Step 2 — 写恢复和隐私失败测试。** `TestFilesAIRoundResume` 保存首轮及部分下一轮状态，关闭 daemon、用同 profile 和同一 pane instance 恢复，追加样本后断言只读取原 `Offset` 之后的新增行，恢复中的待处理 hook 不重复提交。`TestFilesAIPrivacyGate` 用注入的 provider 查找、打开和 Read 计数器，确认关闭后从启动、Prompt、Done 到 Git 状态请求均为 `0` 次。以阻塞 Reader 验证切换会取消并等待读取退出，关闭确认后无追加读取或发布。重新开启后，关闭期间的 patch 不归因。缺省和旧窗口发送不含此字段的 `settings` 请求不覆盖已保存的 false。

  ```go
  if opens.Load() != 0 || reads.Load() != 0 || len(completedRounds) != 0 {
      t.Fatal("disabled attribution accessed transcripts or completed a round")
  }
  ```
- [ ] **Step 3 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/daemon ./internal/core/model -run '^Test(FilesAIRound|FilesAIPrivacy)' -count=1`，预期缺轮次或隐私逻辑。
- [ ] **Step 4 — 持久化轮次。** `receiveHook` 在身份通过校验后处理 `report.Prompt`，即使无 attention 变更也保存开始；在通过去重的本地 `model.Done` 冻结结束信息，包含托管 Qwen 与 pane 内 Codex notify。使用已绑定 Agent 的真实提交检测，靠现有终端输入路径及 paste/等待审批状态过滤；未获 Prompt 时以终端捕获时刻为起点。第二个开始信号若属于同一活跃轮次只补身份、turn ID 或提升时间来源。上一轮结束提供无 Prompt 的兜底起点。保存 pane instance、完成 ID 和持久序号，未识别 turn ID 时沿用 `hookDedup` 的跨来源窗口和当前活跃轮次边界，丢弃已完成轮次的重播。保留活跃与可能重叠的已完成区间，直到相关轮次都完成。Agent 退出或实例替换结束其活跃区间。
- [ ] **Step 5 — 接入增量读取。** 轮次事件使用有界的后台队列，以接受顺序处理同一 pane。锁内采集生命周期和偏好，Git、日志及目录扫描在 `d.mu` 外。已绑定身份且有有效游标时从相同文件的字节偏移续读。首次定位已有日志时，以本轮开始捕获的记录边界为基线，或使用可信的 provider 轮次边界。只有结束时的文件大小且缺少可信起点时，在末端建立新基线，本轮用时间窗。新建日志有可验证的本轮起点时可从 0 开始。以结束时可见大小为读取上界，用 provider 的时刻或轮次标识排除迟写和下一轮记录。未完成末行保留旧换行边界，后续仅在能证明所属轮次时归因。文件轮转或无法保证连续性时建立新基线。完成 ID、结果及游标原子提交。正常热升级在释放 profile 前收束队列并保留仍活跃的 PTY instance，恢复直接续读持久游标。测试下一轮先写入、上轮末行迟到、热升级中重复 Done，确认均未串轮。
- [ ] **Step 6 — 接入隐私设置。** `settings` 写入时缺省字段沿用 daemon 当前值，Clone 复制非 nil 指针。默认开。关闭后，P2 在发现、打开、读和归因入口都短路，取消并等待读取段结束，旧任务即使回包也按设置世代丢弃。等待路径不能持有 worker 发布所需的锁。令已有标记、活动轮次、游标及上一轮结束兜底失效，重开从新的可信边界采集。
- [ ] **Step 7 — 隐私闸门只管 P2。** 用户已决定：「AI 改动标记」开关只控制 P2 的会话记录发现、打开、读取与归因，不影响聊天交接、分叉、`readTerminalTranscript`、`transcriptComposerState` 等既有入口。补充 `TestFilesAIPrivacyGate`：关闭时 P2 读取计数为 0，同时既有聊天交接读取仍按原行为工作（用计数器区分两类调用方）。
- [ ] **Step 8 — 跑 Green。** 重跑 Step 3，再跑 `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/daemon -run 'FilesAIRound|FilesAIPrivacy|Hook|Recovery|Chat' -count=1`，预期 PASS。
- [ ] **Step 9 — 提交。** 暂存本任务文件，提交 `feat: track local agent turns for file attribution`。

## Task 4 — 归因、保存覆盖与 Git 失效

**Files**

- Create `internal/ui/daemon/files_ai_attribution.go`、`internal/ui/daemon/files_ai_attribution_test.go`。
- Modify `internal/ui/daemon/{files_ai_turn,inspection}.go`。

**Interfaces**

- Consumes `filesAIRound`、`store.FileAIMark`、`openGit(ctx context.Context, dir string) (gitRepository, error)`、`(gitRepository).status(ctx context.Context) (ipc.GitStatus, error)`、`(*Daemon).gitChangedLocked(sessionID string)` 和 `saveWorkspaceDocumentIdentity` 成功分支。
- Produces `(*Daemon).commitFilesAIRound(round filesAIRound, cursor *store.FilesAICursor)` 的生产实现、`(*Daemon).recordFilesAIUserSave(ctx context.Context, root *os.Root, path string, at time.Time)` 和 `(*Daemon).reconcileFilesAIStatus(repoRoot, prefix string, status ipc.GitStatus, snapshot uint64) map[string]store.FileAIMark`。结果键是相对于当前请求根的 Git 路径，供任务 5 投影。

- [ ] **Step 1 — 写归因失败测试。** `TestFilesAIAttributionWindow` 用显式时钟及 `os.Chtimes` 构造秒级边界。断言窗口两端（含端点）+ Git 有改动 + 未保存才得 `window`。同仓库其它 session 活跃或已结束但有重叠时无窗口标记；同一 session 或另一 Git worktree 不抑制。设置精确路径的 mtime 在区间外，断言它仍为 `exact`，并测试同轮两个来源命中同一路径仍只有一个精确条目。覆盖删除的精确路径、无 mtime 的删除兜底、路径前缀相似、根外、symlink 越界和子仓库。

  ```go
  if len(marks) != 1 || marks["exact.go"].Source != "exact" {
      t.Fatalf("overlap must only suppress window attribution: %+v", marks)
  }
  ```
- [ ] **Step 2 — 写保存及失效失败测试。** `TestFilesAIUserSaveWins` 通过 `saveDocument` 成功、冲突、失败和另存路径，断言只有成功写入得到 `user`；模拟 Save→完成通知与完成通知→Save 两种顺序均覆盖。同时断言已完成区间后经 Git 刷新不会重判，且后续新轮的真实 AI 改动可重新归因。`TestFilesAIGitExpiry` 在提交/撤销后查询 Git，断言对应记录从 store 删除，之后同名文件的新用户改动不会继承旧标记。固定子目录查询、Git 输出超限、旧 status 与新提交归因并发都保留相应有效记录。
- [ ] **Step 3 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/daemon -run '^TestFilesAI(Attribution|UserSave|GitExpiry)' -count=1`，预期归因接口未实现。
- [ ] **Step 4 — 实现单次归因。** 按完成事件快照的 pane cwd 找 canonical worktree root（复用 `openGit` 与 `rev-parse --show-toplevel`），从仓库根立即取一次 `repo.status`，并用冻结的开始和结束时刻筛 mtime。取样前已知仓库发生后续写入、无法可靠还原结束时的状态时，跳过时间窗。同一 repo 的活动轮与已结束轮均按区间判定，按 session ID 排除自身，pane 在轮中换仓时用保存过的目录区间保守判定重叠。未知起点的重叠区间以该 session 上一轮完成时刻为起点，证据不足时少标。精确路径在仓库边界内一律收录，投影时与 Git 改动交集，已确认干净的条目同一轮即清除。可确认的 Git 删除允许精确归因，窗口判定仅对能在根内确认普通文件 mtime 的 Git 改动生效。先合并精确，再补窗口。同一轮结果固定，Git 失败仅跳过窗口及清理，精确路径等下次成功的 Git 状态确认可见性。轮中来自外部编辑器或终端的写入可能满足时间窗，这是设计 §8.2 的已知局限。
- [ ] **Step 5 — 接入保存和失效。** 在 `saveDocument` 无 error 且无冲突的普通保存或另存发布后，通过 `fileSaveMu` 保护成功时序，给当前 repo/path 写 `user`。同时为仍活跃、结束待发布或将以上一轮结束兜底的轮次记录保存时刻。Git 清理可见条目后，仍保留这些轮次所需的保存时刻。用户在轮内或轮后已保存时覆盖该轮精确或窗口记录，包含异步采样到提交之间的保存。较新轮次的归因及保存由序号仲裁。成功的本地 Git status 只清理已覆盖范围的缺失路径。子目录请求用 `repo.prefix` 按组件映射，失败或无仓库时保留已有记录。快照记录版本号，拒绝用较早的 Git 响应清除较新的标记。归因发布后通过现有 GitUpdates 更新同仓库的本地 Files 页所在 session，保留原有 Git 刷新和防抖。Git 查询与会话记录读取分开。
- [ ] **Step 6 — 跑 Green。** 重跑 Step 3，并跑 `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/daemon -run 'FilesAI|Document|GitStatus' -count=1`，预期 PASS。
- [ ] **Step 7 — 提交。** 暂存本任务文件，提交 `feat: attribute agent edits and prefer editor saves`。

## Task 5 — Git 状态字段、隐私设置和方案 C

**Files**

- Modify `internal/core/ipc/{frame,frame_test,inspection}.go`、`internal/ui/daemon/{daemon,inspection}.go`、`internal/ui/window/{files,files_git,files_editor,settings_view,notifications,window}.go`、`internal/core/i18n/locales/{fileWorkspace,settings}.{en,zh-CN}.json`。
- Create `internal/ui/window/files_ai.go`、`internal/ui/window/files_ai_test.go`、`internal/ui/daemon/files_ai_ipc_test.go`。

**Interfaces**

- Consumes 任务 3 的 Settings、任务 4 的 `reconcileFilesAIStatus`、`fileGitRefresh`、`indexFileGitStatus`、`openFileTreeItemMode`、`queueSettingsSave` 及 `updateGitVersions`。
- Produces `ipc.FilesWorkbenchAIV1 uint64 = 1 << 34`、`ipc.GitChange.Attribution *ipc.FileAttribution`（`omitempty`）和 `ipc.FileAttribution{Source string, Agent model.CommandKind, At time.Time}`。session ID、provider 记录地址及游标留在 daemon。`(*Window).hasFileWorkbenchAI() bool` 同时检查 `GitV1 | FilesWorkbenchV1 | FilesWorkbenchAIV1` 和本地页。为 `fileGitIndex` 增加 `recentAI []string`，为 `fileGitMark` 增加可选归因。`fileAIStatusText(mark *ipc.FileAttribution, now time.Time) string`、`(*Window).fileRecentAI(c *ui.Context)` 供文件页使用。

- [ ] **Step 1 — 写协议失败测试。** `TestFilesWorkbenchAICapability` 断言能力位数值 `1<<34`、无碰撞、协议仍 v2，旧 peer 的 GitStatus 能解码新版字段且协商后实际帧不带 Attribution。`TestFilesAIGitStatusProjection` 断言新 peer 中 `exact/window/user` 的正确路径、字段缺失时的兼容、SSH 与关闭设置时字段为空。检查 JSON 中无 transcript 文件名、会话 ID 或样本里的私密字串。
- [ ] **Step 2 — 写窗口失败测试。** `TestFilesAIWorkbenchIndex` 断言最近列表仅含当前根内、仍有 Git 改动的 AI 文件，按时间降序、同时间按路径排序，最多 3 个，排除 user 和子仓库。`TestFilesAIWorkbenchLayout` 用 Tango driver 覆盖两主题及 1100、1440 的树行与状态栏，AI chip 和 Git 字母同排，无重叠。普通树与「仅改动」都显示。进入文件后状态栏包含 Agent 与分钟数，用户覆盖后只有「用户改动」，跨语言匹配文案。缺能力、切换根、关闭设置及旧请求迟到均无陈旧标记。点击最近文件打开预览，删除项打开 Git diff。

  ```go
  want := []string{"latest.go", "second.go", "third.go"}
  if !slices.Equal(index.recentAI, want) {
      t.Fatalf("recent AI files = %v, want %v", index.recentAI, want)
  }
  ```
- [ ] **Step 3 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/core/ipc ./internal/ui/daemon ./internal/ui/window -run '^Test(FilesWorkbenchAICapability|FilesAIGitStatusProjection|FilesAIWorkbench)' -count=1`，预期缺少新字段或节点。
- [ ] **Step 4 — 接通 GitStatus。** 已核对 `internal/core/ipc/frame.go` 的能力位目前最高为 P1b 的 `1<<33`。`gitStatus` 将归因附到对应 GitChange，可一次返回同一份 Git 快照与标记，复用分帧和窗口防抖。缺少任一能力时在发送前去除字段。旧 daemon 照常回答 `gitStatus`。仅本地 Git status 成功后合并，保留 3 MiB Git 输出上限与已有错误行为。
- [ ] **Step 5 — 接通设置。** 在「通用」设置以 `settingsRow` 和已有开关控件添加 `settings.filesAIMarks`（「AI 改动标记」/ “AI change markers”）。本地编辑值用 `openSettings` 初始化，随现有设置保存落库，缺能力时隐藏。收到 daemon 确认或另一窗口的设置变更时清除本地归因并刷新。按连接、tab、根和设置世代验收异步回包，关闭时旧回包只能更新普通 Git 标记。
- [ ] **Step 6 — 渲染方案 C。** 在 `fileTreeRow` 的文件名和 Git 字母之间绘制紫色小 chip。用 `fileWorkspace.aiChip`（“AI”/“AI”），放在既有 28 px 虚拟行内。文件名优先省略。方案 C 浅色取 `#8250df` / `#fbefff`，深色取 `#d8b4fe` / `#352047`。复用同一渲染入口覆盖「仅改动」，目录沿用 Git 圆点。`fileEditorStatus` 追加 `fileWorkspace.aiAttribution`（「AI · {agent} · {minutes} 分钟前」/ “AI · {agent} · {minutes} min ago”）或 `fileWorkspace.userAttribution`（「用户改动」/ “User change”）。使用 Agent catalog 显示名称，分钟向下取整并下限为 0，按分钟更新可见标签。空状态保留原提示，下面按索引显示 `fileWorkspace.recentAI`（「最近 AI 改动」/ “Recent AI changes”）及最多三个文件。点击打开预览，已删除文件用现有 `openFileGitChange`。无结果时省略该区。获取新状态时一次算好列表，画树行只查 map。
- [ ] **Step 7 — 跑 Green。** 重跑 Step 3，另跑 `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window ./internal/core/i18n ./internal/core/ipc -count=1`，预期 PASS。
- [ ] **Step 8 — 提交。** 暂存本任务文件，提交 `feat: show file attribution in the workbench`。

## Task 6 — macOS E2E 和全量验收

**Files**

- Create `e2e/files_workbench_ai_darwin_test.go`。
- Test `e2e/{files_workbench,files_workbench_tabs,inspection_perf}_darwin_test.go`，保留 P1 基准。

**Interfaces**

- Consumes `filesWorkbenchHome(t *testing.T) string`、`workspaceFixture(t *testing.T) (string, *daemon.Daemon, *client.Client)`、`launchGitFixtureWindow`、`OHTTY_E2E_WINDOW_WIDTH`、已验证的本地 pane Prompt/Done hook IPC 与 `(*automation.Window).SaveScreenshot(path string)`。
- Produces `TestE2EFilesWorkbenchAI(t *testing.T)`、`OHTTY_FILES_WB_P2_EVIDENCE` 下的截图和可复现验证命令。

- [ ] **Step 1 — 写失败测试。** 每个子测试建临时 HOME（假的 `.claude` 与 `.codex` 记录）、临时 Git 仓库和独立 profile，复用 P1 Go cache 传递。通过受控本地 Agent fixture 发真实 pane identity/Prompt/Done 事件，并在轮次中追加固定格式日志和写入 Git 工作区。以 IPC 观察归因已发布，再用无障碍界面断言普通树和「仅改动」的 AI chip、状态栏、空状态最近三项及点击预览。用 ohtty 编辑器保存覆盖一项，提交或撤销一项后刷新验证清除。关掉设置后追加一轮样本，核对无标记，重开验证可正常采集新轮次。实测宽度和主题，四组组合各留 `recent-<appearance>-<width>.png`、`status-<appearance>-<width>.png`，共 8 张。
  ```go
  win.Find(a11y.RoleText, "最近 AI 改动").Wait()
  win.Find(a11y.RoleButton, "src/agent.go").Click()
  win.Find(a11y.RoleText, "AI · Claude Code · 0 分钟前").Wait()
  ```

- [ ] **Step 2 — 跑 Red。** 在独立临时 `3fb9f59` checkout 放入使用现有 IPC 驱动的 E2E 文件。将 Step 3 的 `-run` 改为 `'^TestE2EFilesWorkbenchAI$/^light-1100$'`。基线直接运行界面断言，预期等待首个 AI chip 或最近列表时失败。可以先用 `TANGO_E2E` 未设置的常规测试验证编译。
- [ ] **Step 3 — 跑 Green 并取证。** 用下面的命令运行浅色/深色 × 1100/1440。截图目录根据主仓库的父目录计算，对当前工作区解析为用户指定的 `outputs/agent-terminal-design/qa/files-wb-p2/`。逐图核对 chip、Git 字母、状态栏和空状态在两档宽度的布局。桌面热升级续读用相同隔离 data-dir，使用 README 的 `exec-clean` 及托管 daemon 的替换流程。验证 pane instance 留存和下一轮追加记录可见。

  ```bash
  t76_common="$(git rev-parse --path-format=absolute --git-common-dir)"
  t76_evidence="$(dirname "$(dirname "$t76_common")")/outputs/agent-terminal-design/qa/files-wb-p2"
  mkdir -p "$t76_evidence"
  OHTTY_FILES_WB_P2_EVIDENCE="$t76_evidence" TANGO_E2E=1 GOWORK=off CGO_ENABLED=1 \
    go test ./e2e -run '^TestE2EFilesWorkbenchAI$' -v -count=1
  ```

- [ ] **Step 4 — 复验 P1 和性能。** 同样隔离地运行 `^TestE2EFilesWorkbench(Tabs|GitLimit)?$`。对 `3fb9f59` 和实现分支串行运行 `TestE2EInspectionPerformance`，使用同一 10,000 文件 fixture、每份 3 次，核对 500 ms 首屏门槛和 P1 的响应表现。
- [ ] **Step 5 — 跑全量检查。** 使用上文隔离 HOME，取消 `TANGO_E2E`，每条命令必须退出 0，`gofmt -l` 输出为空。

  ```bash
  GOWORK=off CGO_ENABLED=1 go test ./...
  gofmt -l internal e2e main.go
  GOWORK=off go vet ./...
  GOWORK=off CGO_ENABLED=0 GOOS=linux go vet ./...
  GOWORK=off CGO_ENABLED=0 GOOS=windows go vet ./...
  git diff --check
  ```

- [ ] **Step 6 — 提交。** 暂存 E2E 文件与本任务所需的修正，提交 `test: verify AI file markers in the workbench`。截图保存在约定的仓库外目录。
