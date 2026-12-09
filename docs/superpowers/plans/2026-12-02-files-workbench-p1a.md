# T72 文件工作台 P1a Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在本地文件页实现方案 C 的顶栏、虚拟文件树、Git 标记和单文件编辑区。

**Architecture:** 文件页用当前本地 Files 标签请求既有 `gitStatus`，在结果到达时构建根目录相对的文件标记和祖先索引。普通树和「仅改动」树共享虚拟行渲染，删除行、菜单和路径栏复用 Git 工作台导航。T69 的单文档、保存和冲突流程继续作为编辑入口。

**Tech Stack:** Go 1.27、Tango 自绘 UI、Lucide、既有 IPC 和 macOS Tango Automation。

**Spec:** [文件工作台设计 §3、§4 P1a、§5.1–§5.3 的 P1a 部分、§6、§9](../specs/2026-12-02-files-workbench-design.md) · [方案 C](../specs/assets/2026-12-02-files-workbench-directions.html)

## Global Constraints

- 使用工作区 `ohtty-fileswb` 的 `feat/files-workbench-p1a`。计划经审阅后进入实现。
- P1a 功能位于本地窗口。共用 `internal/core/ipc` 增加一个握手能力位，沿用协议版本 2、现有 `gitStatus` 请求和数据结构。Git 装饰与入口同时检查 `GitV1` 和新能力位。旧 daemon 保持原文件浏览能力。
- 按 §4 交付单文件编辑，标签管理和 AI 改动属于后续阶段。SFTP 留在原有界面。
- 使用 `fileTreeRows`、`workspaceDocument`、`gitChangedLocked` → `updateGitVersions`。Git 请求只在当前文件页触发，合并突发事件，保留 T69 的 `1200 ms` 文档检查。大仓库上限沿用 `3 MB`。
- 新增可见和无障碍文案在 `internal/core/i18n` 提供中英文。测试包括两种语言和主题；文件名显示使用 `inspectLabel`，操作保留原始路径字节。
- 根目录或标签切换等会重建文档的操作使用现有保存、放弃、取消确认。软换行和「仅改动」切换只修改视图状态。
- `main.go` 是仓库根唯一 Go 文件。单元测试随包，E2E 放 `e2e/`。每个实现提交作者为 `tango <903300326@qq.com>`，提交消息正文无 trailer。
- 桌面验收每次使用独立临时 `HOME`、`--data-dir` 和 Git fixture。将代理配置路径指向临时 HOME 并清除 SSH agent 环境。截图保存在工作区外的 `outputs/agent-terminal-design/qa/files-wb/`。

## Review Focus

- 固定到子目录后，源目录、兄弟目录和仓库根之外的路径不能误标。离开后才返回的旧结果不能覆盖新文件页。任务 1。
- 关闭隐藏文件显示时，已改隐藏文件仍能通过「仅改动」找到。清空状态或切换过滤时清除已消失的行，并保留常规树展开状态。任务 2。
- 已删除文件连同父目录一起消失时，点击仍能在仓库根打开对应 staged 或 worktree diff。任务 3。
- 有未保存草稿时，从顶栏固定到子目录或回会话目录，取消后原根、编辑器和草稿仍可用。任务 4。
- 软换行只影响显示。包含汉字和 CRLF 的未保存文本在切换时保留编辑器身份、光标、撤销和逻辑行列。任务 5。

---

## File Structure

| 文件 | 职责 |
|---|---|
| `internal/core/ipc/frame.go`、`internal/core/ipc/frame_test.go` | 能力位和新旧握手覆盖 |
| `internal/ui/window/files_git.go`、`internal/ui/window/files_git_test.go` | 状态映射、刷新合并、Git 跳转和失败状态 |
| `internal/ui/window/inspection.go` | 接入 Git 版本广播和文件页生命周期 |
| `internal/ui/window/files.go`、`internal/ui/window/files_test.go` | 根加载、常规树与改动树的虚拟行、文件页布局 |
| `internal/ui/window/files_changes.go`、`internal/ui/window/files_changes_test.go` | 改动树、按文件名叠加筛选及缓存 |
| `internal/ui/window/files_toolbar.go`、`internal/ui/window/files_toolbar_test.go` | 面包屑、筛选框、仅改动、视图下拉和图标按钮 |
| `internal/ui/window/file_context.go`、`internal/ui/window/file_context_test.go` | 文件打开、右键入口及软删除行的动作 |
| `internal/ui/window/git_workbench_changes.go` | 在工作台展开并滚动到文件页请求的 diff 行 |
| `internal/ui/window/file_edit.go`、`internal/ui/window/workspace_search.go` | 树写入后的刷新、文件名输入以及普通搜索与改动筛选分派 |
| `internal/ui/window/workspace_document.go`、`internal/ui/window/files_editor.go`、`internal/ui/window/files_editor_test.go` | T69 刷新事件、路径行、软换行和状态栏 |
| `internal/core/i18n/locales/fileWorkspace.{en,zh-CN}.json` | 两套新文案。复用已有菜单项、按钮和未保存提示文案 |
| `e2e/files_workbench_darwin_test.go` | 端到端交互、视觉证据和可复用的大仓库 fixture |

## Task 1 — 文件页 Git 状态、索引和刷新

**Files**

- Create `internal/ui/window/files_git.go`、`internal/ui/window/files_git_test.go`。
- Modify `internal/core/ipc/frame.go`、`internal/core/ipc/frame_test.go`、`internal/ui/window/inspection.go`、`internal/ui/window/files.go`、`internal/ui/window/file_edit.go`、`internal/ui/window/workspace_document.go`、`internal/core/i18n/locales/fileWorkspace.{en,zh-CN}.json`。

**Interfaces**

- Consumes `(*Window).requestInspection(key string, req ipc.Control, ready func(inspectionReply))`、`(*Window).updateGitVersions(versions map[string]uint64)`、`makeGitFileRow(change ipc.GitChange, code string, kind ipc.DiffKind, commit string) gitListRow`、`gitRefreshDelay`。
- Produces `ipc.FilesWorkbenchV1 uint64`。`fileGitIndex{repository bool, files map[string]fileGitMark, ancestors map[string]struct{}}`，其中 `fileGitMark{code string, selection gitSelection}`。`indexFileGitStatus(status *ipc.GitStatus) fileGitIndex`。
- Produces `fileInspection.git fileGitState`，其中至少含 `index fileGitIndex`、`limited bool` 和下一次刷新时间。`(*Window).queueFileGitRefresh()`、`(*Window).fileGitRefresh(c *ui.Context)`、`(*Window).hasFileWorkbenchGit() bool`。每次接受新结果使改动行缓存失效。任务 2 新增该缓存时在同一入口接入。

- [ ] **Step 1 — 写失败测试。** `TestFilesWorkbenchNegotiation` 用 `Negotiate` 检查现有 `GitV1` 握手继续成功，新对新协商出 `GitV1|FilesWorkbenchV1`。`TestFileGitIndex` 用表格断言显示字母、diff 类型、选中路径及祖先集合。

  | 输入 `Index / Worktree` | 显示 | `gitSelection.Kind` |
  |---|---|---|
  | 空 / M | M | `ipc.WorktreeDiff` |
  | A / 空 | A | `ipc.StagedDiff` |
  | 空 / ? | A | `ipc.UntrackedDiff` |
  | M / D | D | `ipc.WorktreeDiff` |
  | D / 空 | D | `ipc.StagedDiff` |
  | R / 空，携带 `Previous` | R | `ipc.StagedDiff` |
  | M / U | U | `ipc.WorktreeDiff` |
  | M / M | M | `ipc.WorktreeDiff` |

  测试输入含 `a/b/raw\xff.go`，断言键保留原字节、祖先精确为 `a` 和 `a/b`，以及 `"."`、`../sibling`、绝对路径、子模块和以 `/` 结束的嵌套仓库条目均被排除。`TestFileGitRefresh` 用确定性时钟和可控回复断言相同或过时版本不发请求、同一窗口的两次事件合并、在途事件保留一次后续请求、同一外部 revision 不反复触发、换源后拒绝旧回复。覆盖 `Repository:false`、仓库干净、上限错误后成功重试、超时，以及分别缺少两种能力位。

  ```go
  raw := "a/b/raw\xff.go"
  index := indexFileGitStatus(&ipc.GitStatus{Repository: true, Changes: []ipc.GitChange{
      {Path: []byte(raw), Index: "M", Worktree: "D"},
  }})
  mark, ok := index.files[raw]
  if !ok || mark.code != "D" || mark.selection.Kind != ipc.WorktreeDiff || string(mark.selection.Path) != raw {
      t.Fatalf("wrong deletion mark: %+v", mark)
  }
  if !maps.Equal(index.ancestors, map[string]struct{}{"a": {}, "a/b": {}}) {
      t.Fatalf("wrong ancestor keys: %v", index.ancestors)
  }
  ```
- [ ] **Step 2 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/core/ipc ./internal/ui/window -run 'Test(FilesWorkbenchNegotiation|FileGit)' -count=1`，预期缺少能力位或映射与调度接口。
- [ ] **Step 3 — 实现状态和刷新。** 在 `LocalHello` 广告 `1 << 32`。本地 `FilesTab` 根确认后请求 `ipc.Control{Op:"gitStatus", Inspect:ipc.InspectionRequest{Root:f.root.Path}}`，使用当前 Files `TabID` 和空 `PaneID`。daemon 已按该 tab 打开根并去除仓库前缀，索引直接使用 `GitChange.Path`，保留该相对根内的 `Previous`，以 `path.Dir` 生成祖先集合，到 `"."` 停止。冲突优先，随后优先 worktree，最后 index。`?` → `A`、`T` → `M`、`C` → `R`，保留 Git 工作台实际 diff 类型及 `makeGitFileRow` 的 rename 处理。Git 颜色由 `gitStatusColor` 决定。只标当前仓库报告的文件，跳过子模块及嵌套仓库目录记录。

  根首次确认、成功保存、检测到新的外部 revision、刷新和成功文件写入（含新建、改名、移至废纸篓）均入同一合并入口。外部 revision 用当前文档快照和已知冲突 revision 去重。`updateGitVersions` 在取代 `versionMap` 前读取当前会话版本，版本增加时把可见文件页也加入队列，原 Git 刷新分支继续处理工作台。文件页用 `c.WakeAt` 和 `250 ms` 的 `gitRefreshDelay` 冲刷队列，进行中的请求结束后才消费后续事件。请求键用 `files:git-status`，按请求身份、当前 client/tab 和已确认根接收结果，随 `reloadFiles` 和 `reset` 取消过期请求。根列表恢复及 Git 查询分别完成，普通树首屏无需等待状态。

  `Git output limit exceeded` 是现有 IPC 错误文本。集中匹配这个错误，清空旧标记，置 `limited`，准备 `fileWorkspace.gitStatusTooLarge`（「改动太多，暂不显示改动标记」/ “Too many changes to show Git markers”）。其它失败清空标记，等待下一次事件重试。无仓库用 `Repository:false` 区分，干净仓库仍是可用状态。
- [ ] **Step 4 — 跑 Green。** 重跑 Step 2，预期 PASS。额外跑 `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window -run 'TestGitRefreshCoalescesAndKeepsNewestSessionVersion' -count=1`。
- [ ] **Step 5 — 格式化、提交。** 对本任务 Go 文件执行 `gofmt`，仅暂存本任务的 Files 清单，提交 `feat: index Git status for the files workbench`。

## Task 2 — 文件类型图标、状态和「仅改动」虚拟树

**Files**

- Create `internal/ui/window/files_changes.go`、`internal/ui/window/files_changes_test.go`。
- Modify `internal/ui/window/files.go`、`internal/ui/window/files_test.go`、`internal/ui/window/files_git.go`、`internal/ui/window/file_context.go`、`internal/ui/window/file_edit.go`、`internal/ui/window/workspace_search.go`、`internal/core/i18n/locales/fileWorkspace.{en,zh-CN}.json`。
- Test `internal/ui/window/files_test.go`、`internal/ui/window/files_changes_test.go`。

**Interfaces**

- Consumes 任务 1 的 `fileInspection.git`、`fileGitIndex`、`fileGitMark`，以及 `(*fileInspection).visibleFileRows() []fileTreeRow`、`(*Window).fileTreeRows(c *ui.Context, height float32)`。
- Produces `(*fileInspection).changesOnlyAvailable() bool`、`(*fileInspection).showingOnlyChanges() bool`、`(*Window).setFilesChangesOnly(enabled bool)`、`(*fileInspection).changedFileRows(query string) []fileTreeRow`。将模式存为当前文件页内存状态，跟随同根的刷新和视图切换，换根或标签时重置。
- Produces `fileTypeIcon(name string, th *theme.Theme) (*icon.Icon, theme.Color)`。扩展 `fileTreeRow` 的命名字段以记录 Git 标记和目录的展开状态（或从已建索引读取）。`(*Window).openFileTreeItem(key string)` 成为普通预览入口，任务 3 加入删除分派。

- [ ] **Step 1 — 写失败测试。** `TestChangedFileRows` 断言样本 `.config/local.go:A`、`src/nested/main.go:M`、`src/gone/old.go:D`、`src/old.txt:R` 在 `ShowHidden=false`、`RespectIgnore=true` 时仍产出完整祖先及文件行，普通树目录缓存可为空。查询 `" MAIN "` 仅留下 `src`、`src/nested`、`main.go`；查询 `"src"` 不匹配文件 basename；空查询恢复全部。状态更新移除 `old.go` 时同步移除空祖先 `src/gone`。断言模式切换保留常规展开状态，`setFileExpanded` 在仅改动模式下不触发目录加载。`TestFileWorkbenchTreeLayout` 检查 28 逻辑像素行、Git 工作台文件名的主题默认字号、不同类型图标、固定宽度的右对齐字母列、文件名和标记不相交，删除行为灰色删除线且字母仍有 Git 状态色。`TestChangedFileRowsVirtualized` 合成 10,000 条状态，断言列表复用缓存，初始构建只渲染一屏且滚动能到最后一条，现有 `TestFileTreeFillsViewportAndScrollsToLastRow` 继续通过。
- [ ] **Step 2 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window -run 'Test(ChangedFileRows|FileWorkbenchTreeLayout|FileTreeFillsViewport)' -count=1`，预期缺少改动行或布局断言失败。
- [ ] **Step 3 — 实现树和筛选。** 以 `path.Dir` 建改动行的目录关系，仅在状态、规范化查询或内联文件操作改变时重建。目录优先，按 basename 排序并用原始键稳定区分同名项。所有投影目录展开，可选中或执行适用的目录动作，展开/收起和文件选择不为该模式触发父目录查询。保留可用的根和目录内联新建行，改名及保存由任务 1 的刷新回调更新。普通树仍用原 `fileRows`，正常选中、右键和键盘焦点保留。

  复用 `ui.VirtualList` 和 `28` 行高，两种模式共用行渲染，Git 数据每行只查 map。图标起步为源码（`FileCode`、Primary）、Markdown（`BookOpen`、Success）、图片（`FileImage`、Primary）、配置和 `go.mod`/`Dockerfile`/`Makefile`（`FileCog`、Warning）、其它（`FileText`、TextSecondary），用主题色避免浅/深色硬编码。改动文件使用 `gitStatusColor`，目录圆点查 `ancestors`。删除行以主题次级色和 `ui.Span.Strike` 渲染，使用固定状态列保持对齐。交互标签仍用 `inspectLabel`。

  共用 220/120 输入尺寸，在 `workspace_search.go` 将输入控件与远端请求拆开。普通模式保留当前 `findFileNames` 的去抖与结果。进入仅改动时取消该请求，按 trim 后大小写不敏感的 basename 子串本地计算，Enter 开第一条匹配文件。应用模式时保留当前输入，恢复普通模式时重发非空查询。改动投影优先于普通目录读取、限额和错误展示。跳过 `loadDirectory` 的逐级恢复及写操作后的预加载，切回普通树时恢复正常加载。Git 超限后回普通树，并将仅改动模式清除。使用 `fileWorkspace.noGitChanges` / `fileWorkspace.noMatchingGitChanges` 区分仓库干净和查询无匹配。
- [ ] **Step 4 — 跑 Green。** 重跑 Step 2，预期包含满屏和末行可达的 PASS。用 `-count=5` 重跑 10,000 行样本。
- [ ] **Step 5 — 格式化、提交。** 对本任务 Go 文件执行 `gofmt`，仅暂存本任务的 Files 清单，提交 `feat: show Git changes in the virtual files tree`。

## Task 3 — 从改动文件定位到 Git diff

**Files**

- Modify `internal/ui/window/files_git.go`、`internal/ui/window/files_git_test.go`、`internal/ui/window/file_context.go`、`internal/ui/window/file_context_test.go`、`internal/ui/window/git_workbench_changes.go`、`internal/core/i18n/locales/fileWorkspace.{en,zh-CN}.json`。
- Test `internal/ui/window/files_git_test.go`、`internal/ui/window/file_context_test.go`。

**Interfaces**

- Consumes `fileGitMark.selection`、`(*Window).openFileTreeItem(key string)`、`(*Window).confirmWorkspaceLeave(next func()) bool`、`(*Window).activateTabLocally(id string)`、`(*Window).selectGit(sel gitSelection)`。
- Produces `(*Window).openFileGitChange(key string)`，供删除行、右键及任务 5 的「看改动」复用。`fileGitSelectionAtRoot(fileRoot, gitRoot string, selection gitSelection) (gitSelection, bool)` 负责重定位 `Path` 和 `Previous`。

- [ ] **Step 1 — 写失败测试。** `TestFileGitSelectionAtRoot` 断言文件根 `repo/internal` 的 `pkg/old.go` 重定位成 `internal/pkg/old.go`，staged deletion 的类型不变。一并覆盖 rename 两路径、无关根和 `../` 拒绝。`TestFileGitContextActions` 断言有标记叶子有「在 Git 中查看改动」，干净文件及目录没有此项，删除行的默认点击和 `preview` 走 Git 路径，无读取删除文件的动作。加入已删除父目录场景，断言打开仓库的请求目标为 `"."`。

  ```go
  root := t.TempDir()
  sel, ok := fileGitSelectionAtRoot(filepath.Join(root, "internal"), root,
      gitSelection{Path: []byte("pkg/old.go"), Kind: ipc.StagedDiff})
  if !ok || string(sel.Path) != "internal/pkg/old.go" || sel.Kind != ipc.StagedDiff {
      t.Fatalf("wrong target selection: %+v", sel)
  }
  ```
- [ ] **Step 2 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window -run 'TestFileGit(SelectionAtRoot|ContextActions)' -count=1`，预期缺少入口或目标选择错误。
- [ ] **Step 3 — 实现 Git 跳转。** 校验当前根和标记并使用 T69 离开确认。发 `openInspectionTab`（`TabKind:model.GitTab`、`Path:[]byte(".")`、`Root:f.root.Path`），复用 daemon 的按仓库根创建或复用 Git 标签。按 `reply.data.Root.Path` 重新定位相对路径，逐项校验原路径和仓库内关系并保留原 diff 类型。先保存目标 Git tab 的 `Git` 和 `GitChanges` 选择，再激活目标，使 `syncInspection` 的初始 `refreshGit(true)` 读取该选择。若目标检查状态已同步，切回 Changes 并用 `selectGit` 刷新当前选项。将一次性的目标行键交给 `gitWorkbenchChanges`，状态可用时展开对应目录并滚动到选中行。返回文件页能继续看到原文件根。失败沿用现有报告入口，清除悬空操作。右键在现有本地菜单增加 `fileWorkspace.showInGit`（「在 Git 中查看改动」/ “View Changes in Git”），由 Git 和 `TypedTabsV1` 能力控制，独立于 `FileActionsV1` 的路径操作门槛。D 行保留可用的 Git 操作，禁用依赖其已删除实体的打开和写入动作。
- [ ] **Step 4 — 跑 Green。** 重跑 Step 2，另跑 `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window -run 'TestFileContextActionsByItemType' -count=1`，预期均 PASS。
- [ ] **Step 5 — 格式化、提交。** 对本任务 Go 文件执行 `gofmt`，仅暂存本任务的 Files 清单，提交 `feat: open file changes in the Git workbench`。

## Task 4 — 方案 C 顶栏和向下固定根

**Files**

- Create `internal/ui/window/files_toolbar.go`、`internal/ui/window/files_toolbar_test.go`。
- Modify `internal/ui/window/files.go`、`internal/ui/window/files_test.go`、`internal/ui/window/inspection.go`、`internal/ui/window/file_context.go`、`internal/core/i18n/locales/fileWorkspace.{en,zh-CN}.json`。

**Interfaces**

- Consumes `(*Window).workspaceFileFilterInput(c *ui.Context)`、`(*Window).setFilesChangesOnly(enabled bool)`、`(*Window).openInspectionTabIn(kind model.TabKind, relative []byte, sessionDirectory bool)`、`(*Window).fileContextAction(action, path string, git *gitSelection)`、`toolButton(c *ui.Context, glyph *icon.Icon, label string, disabled bool, action func())`。
- Produces `(*Window).fileWorkbenchToolbar(c *ui.Context, session *model.Session)`、`fileRootCrumbs(relativeDirectory string) []fileRootCrumb`，`fileRootCrumb{label, relative string}` 的 `relative` 是当前根之下累计目录路径。`inspectionPreference.NoFileWrap bool`、`(*Window).setFileWrap(enabled bool)` 供任务 5 使用。JSON 省略零值，旧偏好默认开启换行。

- [ ] **Step 1 — 写失败测试。** `TestFileWorkbenchToolbarLayout` 用 `ui.NewDriver` 在 1440 和 1100 窗口布局断言按钮、面包屑和输入框中线差不超过 4、相邻边界不重叠、树从顶栏下方开始。用宽松视口断言输入框 220，用包含真实侧栏宽度或等效内容宽度约束的窄 fixture 断言达到 120，三枚图标始终可操作。双语长路径时根路径允许省略。更新 `TestFileNameFilterSitsInHeaderAboveTree` 的旧开关定位，验证仅改动 chip 的隐藏、禁用、可切换及超限提示。`TestFileRootCrumbs` 断言 `a/b` 产生 `a`、`a/b` 的下行目标，空路径、`..`、绝对路径没有下行按钮。`TestFileWorkbenchNavigationKeepsDraftOnCancel` 验证固定和回会话目录都经过离开确认，取消时无请求，另从实际会话验证按钮只在不同根时出现。
- [ ] **Step 2 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window -run 'Test(FileWorkbenchToolbar|FileRootCrumbs|FileWorkbenchNavigation|FileNameFilter)' -count=1`，预期缺少新面包屑、chip 或下拉入口。
- [ ] **Step 3 — 实现顶栏。** 根路径以静态、可省略的 `homePath` 显示。取所选目录或所选文件的父目录追加下行面包屑。只有严格的后代路径成为按钮，调用现有 `pinFileRoot` 和 `Inspect.Root` 校验。把根切换确认放进公共 pin 路径，右键 pin 同样受保护。当前根与 `session.Dir` 不同时在最左加「会话目录」/ “Session Directory”，调用 `openInspectionTabIn(model.FilesTab, nil, true)`，切回或打开绑定会话目录的 Files 标签。已有的 daemon 分支会绕过当前固定根。取消时保留原标签、根、草稿和筛选。

  顶栏顺序为会话目录、路径、筛选、弹性间距、仅改动、视图、快速打开（⌘P）、全文搜索、刷新。移除 `remote.pinnedRoot` 的顶栏渲染。用现有按钮或下拉样式，状态 chip 有无障碍选中状态。大仓库提示在顶栏区域的独立提示行，控件主行保持一行。视图下拉使用 Tango `Dropdown.Check`，为保留离开确认，gitignore/隐藏文件使用偏好副本，确认后保存并 `syncFiles`。长行换行直接更新 `NoFileWrap`，无需重建文档。根路径和编辑路径的长文本可收缩，图标 28、筛选 `W(220)`／`MinW(120)`；通过宽度分配让可省略路径先让出空间，狭窄时筛选继续缩至最小。延用搜索功能能力位和快速打开、全文搜索、刷新现有回调。
- [ ] **Step 4 — 跑 Green。** 重跑 Step 2，预期 PASS。运行 `GOWORK=off CGO_ENABLED=1 go test ./internal/core/i18n ./internal/ui/window -run 'Test.*(Catalog|Locale|FileWorkbenchToolbar)' -count=1`，预期通过相关测试。
- [ ] **Step 5 — 格式化、提交。** 对本任务 Go 文件执行 `gofmt`，仅暂存本任务的 Files 清单，提交 `feat: add the files workbench toolbar`。

## Task 5 — 单文件编辑区的路径行、换行和状态栏

**Files**

- Create `internal/ui/window/files_editor.go`、`internal/ui/window/files_editor_test.go`。
- Modify `internal/ui/window/files.go`、`internal/ui/window/workspace_document.go`、`internal/core/i18n/locales/fileWorkspace.{en,zh-CN}.json`。

**Interfaces**

- Consumes `(*Window).openFileGitChange(key string)`、`(*Window).fileContextAction(action, path string, git *gitSelection)`、`inspectionPreference.NoFileWrap`、`(*fileInspection).editorDirty() bool`、`inspectionPlaceholder(c *ui.Context, glyph *icon.Icon, label string)`。
- Produces `(*Window).fileEditorHeader(c *ui.Context, name string)`、`(*Window).fileEditorStatus(c *ui.Context, name string)`、`applyFileWordWrap(state *editor.State, enabled bool)`。

- [ ] **Step 1 — 写失败测试。** `TestFileEditorChrome` 用 `ui.NewDriver` 断言 `internal/ui/window/main.go` 路径分段显示，右端动作在窄编辑区与路径无交叠，只有有标记文件显示「看改动」，在具备能力的本地文件页显示「在终端打开」，状态栏位于编辑器之后。清洁和未保存状态都覆盖，挂起切换时保留现有保存键及文案。无文件时断言「选择文件以预览」和图标处于右侧编辑区域中部。保留现有空文本文件测试，另用 Markdown/图片/二进制样本验证原有分派，非代码表面隐藏光标位置。`TestFileEditorWrapAndCursor` 用含 `"package p\r\n变量 := 1\r\n"` 和长行的 fixture，将主光标置于 `变量` 后，断言 `line=2,column=3`，默认 `editor.WrapOn`，换行关闭为 `editor.WrapOff`，切换前后 editor 指针、主光标和 `AltVersion()` 保持，Undo 仍恢复原文本。
- [ ] **Step 2 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window -run 'Test(FileEditor|EmptyFilePreview)' -count=1`，预期新控件或默认换行断言失败。
- [ ] **Step 3 — 实现编辑区。** 在本地 `filePreview` 中为现有文档和只读回退放置同一路径行和状态栏。可见路径为根相对路径，以 `›` 分段并保留完整路径提示，文件名和目录只供阅读。复用任务 3 的动作以及 `openFileTerminalTab`，请求原文件路径，由 daemon 在当前会话以父目录新开终端。终端入口检查 `FileActionsV1` 和 `TypedTabsV1`，切走前使用现有离开确认。保留保存按钮、检查磁盘 revision、冲突面板和查找替换。`filePreviewContent` 仍被 SFTP 共用，将本地包装和设置放在本地调用路径，避免影响 SFTP 的原有路径和换行。

  在本地文本 editor 初始化和切换菜单时就地设置 `state.Options.WordWrap` 为 `editor.WrapOn` 或 `editor.WrapOff`。已有 Alt+Z 覆盖时，用 `state.WordWrap()` 检测有效值，必要时调用一次 `state.ToggleWordWrap()` 应用菜单选择。保留 Tango 大文件保护。图片缩放、Markdown、二进制和特殊文件走既有分派。语言从 `state.Model.Language()` 取显示名（`go` 显示 “Go”，未知用本地化「纯文本」/ “Plain Text”）。读 `pos := snapshot.PosOf(state.Primary().Head)`，显示 `pos.Line+1` 和 `snapshot.UTF16Col(pos.Line, pos.Col)+1`。Git 状态文案按 M/A/D/R/U 本地化并使用工作台状态色。右侧脏文档显示「未保存 ⌘S」/ “Unsaved ⌘S”，Windows/Linux 用 Ctrl+S，无障碍描述复用既有 `fileWorkspace.unsaved`。加载和未选中文件使用现有居中占位。
- [ ] **Step 4 — 跑 Green。** 重跑 Step 2，再跑 `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window ./internal/core/i18n -count=1`，预期均 PASS。
- [ ] **Step 5 — 格式化、提交。** 对本任务 Go 文件执行 `gofmt`，仅暂存本任务的 Files 清单，提交 `feat: add file editor path and status controls`。

## Task 6 — E2E、性能和截图验收

**Files**

- Create `e2e/files_workbench_darwin_test.go`。
- Test `e2e/file_workspace_darwin_test.go`、`e2e/file_context_darwin_test.go`、`e2e/file_workspace_protocol_darwin_test.go`、`e2e/inspection_perf_darwin_test.go`。

**Interfaces**

- Consumes `workspaceFixture(t *testing.T) (string, *daemon.Daemon, *client.Client)`、`launchGitFixtureWindow(t *testing.T, root, appearance, session, tab string) *automation.Window`、`OHTTY_E2E_WINDOW_WIDTH`、`(*automation.Window).SaveScreenshot(path string)`。
- Produces `TestE2EFilesWorkbench(t *testing.T)`、`TestE2EFilesWorkbenchGitLimit(t *testing.T)`。`OHTTY_FILES_WB_EVIDENCE` 指定截图输出位置。

- [ ] **Step 1 — 写验收测试。** 对浅色和深色分别运行 1100 和 1440 两种宽度，用临时 Git 仓库构造 clean、unstaged M、staged A、D（父目录已移除）、R、冲突 U、隐藏改动和无仓库目录。在每组等待无障碍节点再断言顶栏不重叠、目录有后代改动、仅改动与查询叠加、路径行和状态栏、删除行跳转后正确 Git 行选中且 diff 可读。额外的交互断言覆盖菜单入口、终端目录、面包屑向下与返回、草稿取消、视图勾选、保存和磁盘变化。通过另一 IPC 连接用 `openDocument`/`saveDocument` 修改与当前预览不同的文件，保持 Files 页可见并等待该行出现 M，验证版本广播独立于当前文档的外部修改检查生效。Agent 回合结束与协议保存共享 `gitChangedLocked` → `updateGitVersions` 的消费路径。

  上限 fixture 用测试专用 Git 包装器，仅将 `git status` stdout 返回为超过 `3 << 20` 字节的流，其它命令委托真实 Git。验证真实 IPC 错误跨进程后能显示本地化提示，chip 禁用，普通树可浏览，撤下溢出后手动刷新恢复。仓库无改动、无仓库和超限分别断言。`SaveScreenshot` 写出 `tree-<appearance>-<width>.png` 和 `changes-<appearance>-<width>.png`，在编辑器中打开一个长行的改动文件，并分别截图常规树和仅改动状态。
- [ ] **Step 2 — 跑 Red。** 用新增 UI 验收测试对基线 `ac2e0de` 运行一次（独立临时 checkout 中仅复制测试文件），预期在新顶栏或 Git 标记节点处失败。隔离启动环境按 Step 3。基线切片同样用于下方的性能比较。
- [ ] **Step 3 — 跑 Green 并留存截图。** 沿用 `file_workspace_darwin_test.go` 的 Go cache 转交方式，在测试内每组设置临时 HOME、本地 fixture、独立 data-dir、`TANGO_LAUNCH_BACKGROUND=0`，每组指定 `OHTTY_E2E_WINDOW_WIDTH` 并在 launcher bounds 中验证窗口宽度。用绝对路径定位仓库之外的约定证据目录，测试源码接收环境变量。

  ```bash
  t72_common="$(git rev-parse --path-format=absolute --git-common-dir)"
  t72_evidence="$(dirname "$(dirname "$t72_common")")/outputs/agent-terminal-design/qa/files-wb"
  mkdir -p "$t72_evidence"
  OHTTY_FILES_WB_EVIDENCE="$t72_evidence" TANGO_E2E=1 GOWORK=off CGO_ENABLED=1     go test ./e2e -run '^TestE2EFilesWorkbench(GitLimit)?$' -v -count=1
  ```

  预期 E2E PASS 且生成 8 张 PNG。逐张查看主控件、左右边界、标记色/文字、删除线、路径与状态栏。再在临时 HOME 下用同样模式跑 `^TestE2E(FileWorkspace(Protocol)?|FileContextWrites|ReadOnlyFileContextMenus)$`，预期现有工作流 PASS。
- [ ] **Step 4 — 验证虚拟树性能。** 用同一可重建临时 Git 目录供基线和实现分支运行，至少含 10,000 文件（分散于子目录，确保首层有可见文件），保留相同窗口大小、HOME 隔离与命令环境，串行比较。设置 `OHTTY_PERF_REPO` 和 `TANGO_E2E=1 GOWORK=off CGO_ENABLED=1`，运行 `go test ./e2e -run '^TestE2EInspectionPerformance$' -v -count=3`。保留现有首屏 500 ms 上限，记录 directory first screen 的 median 和 p95，复测任何持续的退化。另跑任务 2 的滚动到末行与视口只创建可见行断言。两轮基线和实现的 E2E 都用独立的临时 HOME 和 data-dir。
- [ ] **Step 5 — 跑全量检查。** 对本分支新增或修改的 Go 文件执行 `gofmt -w`，复查 `gofmt -l` 无输出并跑 `git diff --check`。以下命令全部退出 0，验收记录附截图目录和性能对比。

  ```bash
  GOWORK=off CGO_ENABLED=1 go test ./...
  GOWORK=off go vet ./...
  CGO_ENABLED=0 GOOS=linux go vet ./...
  CGO_ENABLED=0 GOOS=windows go vet ./...
  ```

- [ ] **Step 6 — 提交 E2E。** 仅暂存 E2E 源码和本任务所需的实现修正，提交 `test: verify files workbench layout and Git navigation`。截图留在约定验收目录。
