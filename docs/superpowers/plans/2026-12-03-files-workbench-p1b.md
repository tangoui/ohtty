# T74 文件工作台 P1b Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在本地文件页交付方案 C 的预览和固定标签、按文件处理保存与外部变化，以及按 ohtty 标签恢复打开的文件。

**Architecture:** 每个窗口按 session ID 和 ohtty tab ID 保留一个文件标签组，每个文件标签拥有独立的 `workspaceDocument` 和编辑器。标签偏好写入路径、固定状态和当前项，页面切换保留内存，读取与定时检查只面向当前文件。复用 T69 的文档 IPC，增加受能力位保护的可选字段，供确认删除、识别改名和另存新文件使用。

**Tech Stack:** Go 1.27、Tango 自绘 UI 与 `ui/editor`、协议版本 2、macOS Tango Automation。

**Spec:** [文件工作台设计 §3、§4 P1b、§5.2 单击和双击、§5.3、§7 和 §9 P1b](../specs/2026-12-02-files-workbench-design.md) · [方案 C](../specs/assets/2026-12-02-files-workbench-directions.html) · [P1a 计划](2026-12-02-files-workbench-p1a.md)

## Global Constraints

- 从 `feat/files-workbench-p1b` 的 P1a 基线 `aac9160` 执行。计划经审阅后进入实现。
- 沿用 Tango 自绘 UI 和 ohtty 的中英文 i18n。新增可见或无障碍文案一律放在 `internal/core/i18n`。界面路径显示用 `inspectLabel`，身份、操作和持久化保留原路径字节。
- 每个文件页最多 12 个文件标签，其中至多一个预览。每个文本标签各自使用一个 `editor.NewState`。ModelPool、分屏、拖出窗口、拖动排序、SFTP 改版、语言服务和 P2 AI 标记在本期范围之外。
- 复用虚拟树 `fileTreeRows`、T69 的 `workspaceDocument`、P1a 的 `gitStatus` 和 `gitChangedLocked` → `updateGitVersions`。随标签数增加，定时文档请求数保持不变。可见文件的轮询间隔为 1.2 秒。
- P1b 界面检查 `GitV1 | FilesWorkbenchV1 | FileDocumentV1 | FilesWorkbenchTabsV1` 全部可用。旧 daemon 继续走 P1a 单文件行为。沿用现有 IPC op 和文档保存帧。daemon 无 P1b 持久数据，偏好继续通过窗口设置写入。
- `main.go` 是仓库根唯一 Go 文件。应用代码在 `internal/{ui,core}/<module>`，单元测试随包，E2E 放 `e2e/`。实现提交用作者 `tango <903300326@qq.com>`，提交消息无 trailer。
- 桌面测试用临时 HOME、临时 Git 仓库、独立 `--data-dir`，隔离 Claude、Codex 和 SSH 配置。热升级场景沿用 README 的 `exec-clean`。截图写到仓库外的约定验收目录。

## Review Focus

- 保存回包晚于页面切换或后续编辑时，保存结果只更新原标签已提交的 buffer 版本。关闭后迟到的读取回包不能复活标签。任务 2、4。
- 全部保存到一半遇到冲突或失败时，已经保存的文件保持干净，其余草稿可继续编辑，离开操作仍待确认。任务 5。
- 固定到 `project/sub` 时，`submarine` 是兄弟路径。取消或 pin 失败后，两边的草稿、原根目录和偏好均保留。任务 5。
- 权限错误、失联和不确定的改名目标不能被当成已确认的删除或改名。不同 inode 的同内容文件不能接收草稿。任务 1、6。
- 已删除的文件被同名新文件替代，或另存目的地被抢占时，仍能找回原草稿，已有磁盘文件不被覆盖。任务 1、6。

---

## File Structure

| 文件 | 职责 |
| --- | --- |
| `internal/core/ipc/{frame,inspection}.go`、`internal/ui/daemon/inspection.go` | 能力协商与现有文档请求的可选字段，旧协议兼容。 |
| `internal/ui/daemon/workspace_document.go`、新建 `workspace_document_path*.go` | 根目录约束下的文件身份核对、结构化缺失结果与排他创建。 |
| 新建 `internal/ui/window/files_tabs.go` | 文件页所有者、标签顺序、当前项、预览替换、LRU 与标签生命周期。 |
| 新建 `internal/ui/window/files_tabbar.go` | 编辑区标签栏、键盘和无障碍交互。 |
| `internal/ui/window/{files,inspection,settings}.go` | 本地文件页挂载、既有文档 IPC 调度、按外层标签读写偏好。 |
| `internal/ui/window/{workspace_document,workspace_find,files_editor,sftp}.go`、新建 `files_watch.go` | 每标签编辑器、显示状态、保存和冲突、活跃标签检查。SFTP 调用适配共用预览显示状态。 |
| 新建 `internal/ui/window/files_leave.go`，修改 `{file_context,files_toolbar,files_git,tabs,window,page,tabbar,sessions,projects}.go` | 确认会销毁文件内容的操作，允许切换 ohtty 标签，复用原分页与关闭入口。 |
| `internal/ui/window/file_edit.go`、新建 `files_external.go` | 处理树操作、改名、废纸篓、缺失标签及另存。 |
| `internal/core/i18n/locales/fileWorkspace.{en,zh-CN}.json` | 文件工作台界面及错误文案。 |
| 对应包的 `*_test.go` 与新建 `e2e/files_workbench_tabs_darwin_test.go` | 状态、协议、可见交互与截图验收。 |

## Task 1 — 扩展 T69 文档 IPC

**Files**

- Modify `internal/core/ipc/{frame,inspection,frame_test}.go`、`internal/ui/daemon/{daemon,inspection,workspace_document,file_workspace_test}.go`。
- Create `internal/ui/daemon/workspace_document_path.go`、`workspace_document_path_unix.go`、`workspace_document_path_windows.go`、`workspace_document_path_other.go`。

**Interfaces**

- Consumes `readWorkspaceDocument(root *os.Root, path string) (ipc.FilePreview, error)`、`saveWorkspaceDocument(ctx context.Context, root *os.Root, raw, revision string, data []byte) (ipc.FilePreview, bool, error)`、`editPathInfo(root *os.Root, path string) (os.FileInfo, error)`、`renameInspectionFile(root *os.Root, from, to string) error`。
- Produces `ipc.FilesWorkbenchTabsV1 = 1 << 33`，以及 `ipc.InspectionRequest.TrackDocument bool`、`DocumentIdentity string`、`DocumentCandidate []byte`、`DocumentCreate bool` 和 `ipc.InspectionResult.DocumentStatus string`（空、`"missing"`、`"renamed"`）、`DocumentIdentity string`。`"renamed"` 同时返回 `Path.Relative` 和新文件的 `File`。`openTrackedWorkspaceDocument(ctx context.Context, root *os.Root, req ipc.InspectionRequest) (ipc.InspectionResult, error)` 和 `createWorkspaceDocument(ctx context.Context, root *os.Root, raw []byte, data []byte) (ipc.FilePreview, error)` 供现有 inspection 分支调用。

- [ ] **Step 1 — 写失败测试。** `TestFilesWorkbenchTabsCapability` 断言版本 2，旧 peer 无新能力，新 peer 保留新能力、`GitV1` 和 `FileDocumentV1`，两个文档 op 的原能力与帧不变。`TestTrackedWorkspaceDocument` 用 `os.Rename` 断言旧路径返回 `got.DocumentStatus == "renamed" && string(got.Path.Relative) == "dst.go"`，并核对已知 Git 目标跨目录移动。仅同内容的另一个文件、多个 hard link 候选、超出检查范围时都不能自动跟随。对缺失文件断言 `"missing"`，对路径校验、权限或 IO 错误断言有 error 且状态为空。用原有请求断言缺失仍返回 error。`TestCreateWorkspaceDocument` 核对 CRLF 字节、非空 revision、未越过 5 MiB 限制。创建前已有目标和 publish 前目标被抢占两种情况均断言目标字节不变。拒绝绝对路径、`../`、.git、父目录 symlink、无效 UTF-8、取消。旧 peer 带新写入字段的请求不能创建文件。

  ```go
  got, err := openTrackedWorkspaceDocument(t.Context(), root, ipc.InspectionRequest{
      Path: []byte("src.go"), TrackDocument: true, DocumentIdentity: before.DocumentIdentity,
  })
  if err != nil || got.DocumentStatus != "renamed" || got.Path == nil || string(got.Path.Relative) != "dst.go" {
      t.Fatalf("opening the renamed file: result=%+v err=%v", got, err)
  }
  ```

- [ ] **Step 2 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/core/ipc ./internal/ui/daemon -run 'Test(FilesWorkbenchTabsCapability|TrackedWorkspaceDocument|CreateWorkspaceDocument)' -count=1`，预期缺字段、能力位或 helper。
- [ ] **Step 3 — 实现跟踪。** 将结构化缺失限制在根目录和路径均通过验证后的 `fs.ErrNotExist`。文档身份从已打开的普通文件句柄取得，macOS/Linux 用设备和 inode，Windows 用卷序列号和文件索引。额外校验路径仍指向该对象，身份缺失时只处理可确认的缺失。旧路径缺失时，校验一个有明确旧路径对应的 P1a Git R 候选，并尝试在原父目录最多枚举 1024 项。只跟随根内、唯一且身份匹配的目标。原路径仍存在时，采用已有 revision 冲突规则。跨目录且没有 Git R 线索的外部移动按缺失处理，这是本计划对「被检测到」的范围选择。
- [ ] **Step 4 — 实现另存写入。** 保留现有 `saveDocument` 的 revision 校验。仅协商新能力且 `DocumentCreate` 为真时允许空 revision 的排他创建。经已有 `inspectionPath`、`editPathInfo` 与根校验，限制到现有根内目录。写同目录临时文件，sync 后用 `renameInspectionFile` 排他发布。清理临时文件，对已存在目标返回本地化错误，成功沿用 `fileSaveMu` 和 Git 版本通知。跟踪模式的普通保存和另存均返回实际发布对象的 revision 和身份。普通保存遇到经确认的路径缺失时返回 `"missing"`，供任务 6 保留缓冲区。应用已协商的能力位后才接受跟踪和另存字段。
- [ ] **Step 5 — 跑 Green。** 重跑 Step 2，再跑 `GOWORK=off CGO_ENABLED=1 go test ./internal/core/ipc ./internal/ui/daemon -run 'Test.*(Document|FileWorkspace|Inspection)' -count=1`，预期 PASS。
- [ ] **Step 6 — 提交。** 格式化并暂存本任务文件，提交 `feat: extend file document requests for workbench tabs`。

## Task 2 — 文件标签状态和独立编辑器

**Files**

- Create `internal/ui/window/files_tabs.go`、`internal/ui/window/files_tabs_test.go`、`internal/ui/window/workspace_document_test.go`。
- Modify `internal/ui/window/{files,inspection,workspace_document,workspace_find,files_editor,files_toolbar,file_context,sftp,remote_file_actions}.go` 及 `internal/ui/window/{files,files_editor,files_toolbar}_test.go` 中构造单文档状态的测试、`internal/core/i18n/locales/fileWorkspace.{en,zh-CN}.json`。

**Interfaces**

- Consumes 任务 1 的能力与 T69 文档 IPC、`requestInspection(key string, req ipc.Control, ready func(inspectionReply))`、`applyFileWordWrap(state *editor.State, enabled bool)`。
- Produces `filePageKey{session, tab string}`、`fileOpenMode`（`filePreviewTab`、`fileFixedTab`）、`fileTab`（稳定的页内 ID、根相对 path、fixed、访问序号和一个 `workspaceDocument`）、`fileTabGroup`（owner、root、ordered tabs、active 和单调序号）。`(*fileTabGroup).planOpen(name string, mode fileOpenMode) fileOpenPlan` 返回已有项、候选替换项或满额结果，`(*fileTabGroup).commitOpen(plan fileOpenPlan) *fileTab` 应用已验证的计划。`(*fileTabGroup).remove(tab *fileTab)`、`(*fileTabGroup).activate(tab *fileTab)`、`(*fileTabGroup).activeTab() *fileTab`、`(*Window).fileTabsEnabled() bool`、`(*Window).activeFileGroup() *fileTabGroup`、`(*Window).openWorkspaceFile(name string, line int, markdown bool, mode fileOpenMode)`、`(*Window).selectWorkspaceFile(group *fileTabGroup, tab *fileTab)`、`(*Window).requestFileDocument(group *fileTabGroup, tab *fileTab, key string, req ipc.Control, ready func(inspectionReply)) bool`、`(*Window).saveWorkspaceTab(group *fileTabGroup, tab *fileTab, done func()) bool`。`(*workspaceDocument).dirty() bool`、`(*workspaceDocument).writable() bool`、`(*workspaceDocument).close()` 支持统一文档清理。

- [ ] **Step 1 — 写失败测试。** `TestFileTabRules` 断言预览 a → 单击 b 后仅有 b 的预览，再双击 b 后同一 ID 固定。激活已打开项时无重复。文本编辑及「替换全部」后固定，Undo 回到干净时仍固定。`TestFileTabLimit` 打开 12 个固定项后激活最早打开项，把下一个最久未用项标脏，再打开第 13 项，断言被淘汰的是下一最久未用的干净项。将 12 项都标脏时断言顺序、当前项及 ID 不变，并核对中英文满额提示；所有脏项时仍可激活既有项。`TestWorkspaceDocumentPerTab` 断言两个 `*editor.State` 地址不同，编辑、行列、查找、Markdown、图片缩放和冲突只影响相应文档。`TestFileDocumentSaveReplyOwnership` 用受控回包验证保存提交的是标签 a 的快照版本。切到 b 并继续修改 a 后回包，断言 a 仍脏、b 的版本不变、第二次保存才清除脏标记。模拟已关闭的标签回包，断言不会改动新标签。

  ```go
  preview := group.commitOpen(group.planOpen("b.go", filePreviewTab))
  fixed := group.commitOpen(group.planOpen("b.go", fileFixedTab))
  if fixed != preview || !fixed.fixed || len(group.tabs) != 1 {
      t.Fatal("double click must pin the existing preview")
  }
  ```

- [ ] **Step 2 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window -run 'Test(FileTab(Rules|Limit)|WorkspaceDocumentPerTab|FileDocumentSaveReplyOwnership)' -count=1`，预期没有多标签状态和请求归属。
- [ ] **Step 3 — 实现规则与文档状态。** 在窗口内用 `map[filePageKey]*fileTabGroup` 保存活动和已卸载的文件页。在组内先按原始相对路径找已打开项。单击新路径优先替换现有预览，固定打开可与预览共存，双击已有预览原地固定。新增超过 12 时用访问序号淘汰最久未使用的干净项，保存中的项暂不可淘汰。满额用 `fileWorkspace.tabLimit`（「请先保存或关闭一些文件」/ “Save or close some files first”）提示。当前项关闭后选择剩余最近使用项。所有清理路径只关闭对应 editor 和 diff 一次。将预览内容、editor、图像显示、查找、Markdown、保存状态和 revision 移至每标签文档。SFTP 共用预览显示状态并继续走只读入口。旧 daemon 使用单文件适配路径。
- [ ] **Step 4 — 实现保存请求归属。** 文档操作显式带 owner 的 SessionID、TabID、根和文件路径。复用既有 IPC worker 和 UI 线程回调，构造显式 owner 的 `workspaceDocumentRequest(group *fileTabGroup, tab *fileTab, op string) ipc.Control`。文档写入按所有者、稳定 ID 和请求世代分发，切外层标签时保留其写入。读回包与 root/path 世代不匹配或标签已关闭时丢弃。保存前记录提交时的 AltVersion、内容和 revision，回包更新提交时的版本。已发出的保存在设置文档的成功、冲突或错误状态后调用 `done`。返回 false 表示未发请求。沿用无权限、二进制、大小、冲突和 Git 刷新路径。每次缓冲区变更后提升预览为固定，覆盖输入、粘贴、撤销前的第一次修改和查找替换。活动文档的 P1a 路径、Git 操作、行列和全局保存快捷键同步切换。
- [ ] **Step 5 — 跑 Green。** 重跑 Step 2，再运行 `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window ./internal/core/i18n -count=1`，预期 PASS。
- [ ] **Step 6 — 提交。** 格式化并暂存本任务文件，提交 `feat: keep separate editor state for files workbench tabs`。

## Task 3 — 方案 C 标签栏与文件打开入口

**Files**

- Create `internal/ui/window/files_tabbar.go`、`internal/ui/window/files_tabbar_test.go`。
- Modify `internal/ui/window/{files,file_context,workspace_search,file_search}.go`、`internal/core/i18n/locales/fileWorkspace.{en,zh-CN}.json`。

**Interfaces**

- Consumes `(*Window).openWorkspaceFile(name string, line int, markdown bool, mode fileOpenMode)`、`(*Window).selectWorkspaceFile(group *fileTabGroup, tab *fileTab)`、`(*Window).canOpenFileGitChange(key string) bool`、`(*Window).openFileGitChange(key string)`。
- Produces `(*Window).fileEditorTabs(c *ui.Context, group *fileTabGroup)`、`(*Window).openFileTreeItemMode(key string, mode fileOpenMode)`、`(*Window).closeWorkspaceFile(group *fileTabGroup, tab *fileTab)`。最后一个入口先处理干净项，任务 5 接入脏项确认。

- [ ] **Step 1 — 写失败测试。** `TestFileEditorTabsLayout` 用 `ui.NewDriver` 断言浅深主题、1100/1440 窗宽及可用编辑区最窄时，内层标签栏位于路径行之上，高度至多等于外层标签，12 项可滚动到当前项、长名称省略且同名路径可辨别。用渲染状态断言预览标题斜体。脏标签在通常状态画 ●，悬停和关闭按钮键盘焦点时画 ×，两者占位宽度相等。点击关闭未选中的项不会先切换当前编辑器。`TestFileTreeTabClicks` 注入单击、双击在同帧和分帧的指针事件，断言预览只打开一次、双击固定、文件夹只切换一次、仅改动的 D 文件仍跳到 Git。加入筛选、快速打开、全文搜索行号和右键 Markdown 的入口断言。

  ```go
  strip, ok := driver.A11yFind(a11y.RoleTabList, "File tabs")
  if !ok || strip.Bounds.H > outer.Bounds.H || strip.Bounds.Y+strip.Bounds.H > pathRow.Bounds.Y {
      t.Fatalf("file tabs do not fit above the path row: %+v", strip.Bounds)
  }
  ```

- [ ] **Step 2 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window -run 'Test(FileEditorTabsLayout|FileTreeTabClicks)' -count=1`，预期缺标签栏或双击仍只有原预览行为。
- [ ] **Step 3 — 实现标签栏。** 沿用 ohtty 顶部标签的选中、悬停、焦点、滚动和关闭视觉，缩成 26 px 紧凑内层行，使用 P1a 的容器背景与边框色。这样可以复用熟悉的交互与主题，同时按方案 C 给标题使用 `ui.Text(...).Italic()`，给右端留独立 18 px 命中区。Tango `Tabs` 的 `TabItem` 缺少单项标题样式和按悬停切换尾部图标的入口。用稳定文件 ID 作为 `ui.Key`，栏为 `a11y.RoleTabList`，项为 `a11y.RoleTab` 并提供选中状态、根相对路径、预览和未保存信息。左右键可切换项，关闭按钮可独立键盘访问。使用 `fileWorkspace.editorTabs`（「文件标签」/ “File tabs”）、`fileWorkspace.previewTab`（「预览」/ “Preview”）、`fileWorkspace.closeTab`（「关闭 {name}」/ “Close {name}”）及已有 `fileWorkspace.unsaved`。
- [ ] **Step 4 — 接通树及搜索。** 文件叶子从现有 `ia.Clicks` 取单/双击，优先固定并复用同一打开计划。目录保留 `firstClickInFrame` 的去重。筛选、快速打开、全文搜索和右键预览统一走预览入口，保留行定位、Markdown 模式、父目录展开和 D 行 Git 路径。
- [ ] **Step 5 — 跑 Green。** 重跑 Step 2 并跑 `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window -run 'Test(FileEditor|FileWorkbenchTreeLayout|FileNameFilter|FileTreeTabClicks)' -count=1`，预期 PASS。
- [ ] **Step 6 — 提交。** 格式化并暂存本任务文件，提交 `feat: render files workbench editor tabs`。

## Task 4 — 每页偏好、延迟加载与可见标签轮询

**Files**

- Create `internal/ui/window/files_watch.go`、`internal/ui/window/files_watch_test.go`、`internal/ui/window/files_tabs_preferences_test.go`。
- Modify `internal/ui/window/{files,files_tabs,inspection,settings,workspace_document,tabs,window,files_git,files_editor,projects}.go`。

**Interfaces**

- Consumes `filePageKey`、`fileTabGroup`、`(*Window).requestFileDocument(group *fileTabGroup, tab *fileTab, key string, req ipc.Control, ready func(inspectionReply)) bool`、`workspaceWatchInterval = 1200 * time.Millisecond`。
- Produces `inspectionPreference.FileTabs *fileTabsPreference`，其中 `fileTabsPreference{Root string, Tabs []fileTabPreference, Active []byte}` 及 `fileTabPreference{Path []byte, Fixed bool}`。`(*Window).persistFileTabs(group *fileTabGroup)`、`(*Window).restoreFileTabs(owner filePageKey, root string, pref inspectionPreference) *fileTabGroup`、`(*Window).loadActiveFileTab(group *fileTabGroup, now time.Time)`、`(*Window).checkActiveFileTab(group *fileTabGroup, now time.Time) time.Time`。`(*Window).applyFileDocumentReply(group *fileTabGroup, tab *fileTab, reply inspectionReply)` 派发普通读结果，任务 6 接管 `"missing"`、`"renamed"`。

- [ ] **Step 1 — 写失败测试。** `TestFileTabsPreferences` 经实际 `window.json` 序列化验证两个外层 Files 标签各自恢复路径、固定状态、当前项，磁盘中无草稿、revision 或 editor 数据。覆盖旧 `FileRoot`+`File` 迁移为单个预览、显式空值不会复活旧文件、非法相对路径、重复项、多个预览及超 12 条旧数据。Unix 夹具校验原始非 UTF-8 路径往返。`TestFileTabsResumeDrafts` 断言切到终端或两个 Files 标签来回切换都不弹窗，草稿和 editor 指针保留，换 root 与重启的偏好按根校验。冷恢复时断言请求列表恰好为 `[]string{"b.go"}`，点 c 时新增一次 `"c.go"`。切回已载入的 a 时发一次重新检查。`TestFileTabWatchRequests` 用 fake clock 和可控发件器，对 1、12 项各运行 1200/2400/3600 ms。断言三个时刻的请求路径均为当前 b、1199 ms 无请求、切到 c 即检查 c、没有可见 Files 页时无文档轮询、同一次激活和到期只发一次。挂起请求期间切换，迟到结果不能更新当前 c，也不能覆盖同路径较新保存。

  ```go
  for _, elapsed := range []time.Duration{1199, 1200, 2400, 3600} {
      w.checkActiveFileTab(group, start.Add(elapsed*time.Millisecond))
  }
  if !slices.Equal(watchPaths, []string{"b.go", "b.go", "b.go"}) {
      t.Fatalf("watch requests with %d tabs: %v", len(group.tabs), watchPaths)
  }
  ```

- [ ] **Step 2 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window -run 'Test(FileTabsPreferences|FileTabsResumeDrafts|FileTabWatchRequests)' -count=1`，预期恢复只记一个文件或 watch 仍绑定到 singleton。
- [ ] **Step 3 — 实现偏好和生命周期。** 使用窗口既有按 ohtty tab ID 持久化路径，用显式 owner 写入并克隆 slices，保留共享的 Git/视图设置。空组仍存非 nil 偏好。校验根和路径，路径去重、只留一个预览、限制 12 项，当前项非法时选首个有效项。将旧偏好在相同根下迁为预览。打开已有 Files 页中的定位请求直接走该页的打开入口。外层页与 session 切换时卸载树和隐藏视图，保留本窗口的文件标签组，不调用草稿确认；移除 P1b 普通标签切换、新建、会话切换、Git 跳转和「在终端打开」的退出确认，保留旧 daemon 的确认入口。在具体页或窗口真正关闭后清理对应组，保留销毁前的确认入口供任务 5 扩展。网络重连保留草稿，替换 client 后重新验证根和当前文档。
- [ ] **Step 4 — 实现激活检查和轮询。** 冷恢复仅在根有效后读取当前项，其他项第一次被选中才发文档请求。切到已载入项以一次即时检查核对 revision 并重置下一次到期为 now+1200ms。可见页只有一个 watch 槽，读取或保存中的当前项合并检查。读请求上下文携带 owner、root、稳定 ID 和世代；离开可见页取消读轮询、保留已经发送的 save。启用 P1b 时读取携带 `TrackDocument: true`，返回身份留在该文档中。一次 document 响应同时作为首次加载或激活检查，后台标签的请求数保持为零。保留 Ctrl/Cmd+S 和冲突面板行为。
- [ ] **Step 5 — 跑 Green。** 重跑 Step 2 和任务 2 的保存回包归属测试，预期 PASS。
- [ ] **Step 6 — 提交。** 格式化并暂存本任务文件，提交 `feat: restore and watch the active file in each workbench`。

## Task 5 — 单文件确认、整页离开与根目录变更

**Files**

- Create `internal/ui/window/files_leave.go`、`internal/ui/window/files_leave_test.go`。
- Modify `internal/ui/window/{files,files_tabs,files_tabbar,file_context,files_toolbar,files_git,files_editor,workspace_document,tabs,tabbar,window,page,projects,sessions,files_toolbar_test}.go`、`internal/core/i18n/locales/fileWorkspace.{en,zh-CN}.json`。

**Interfaces**

- Consumes `(*Window).saveWorkspaceTab(group *fileTabGroup, tab *fileTab, done func()) bool`、`(*Window).persistFileTabs(group *fileTabGroup)`、`(*fileTabGroup).planOpen(name string, mode fileOpenMode) fileOpenPlan`、`adaptiveModal`、`scrollModalBody` 和 `resolveFilePath`、`pinFileRoot`。
- Produces `workspaceLeaveTarget{group *fileTabGroup, tab *fileTab}`、`(*Window).confirmFileLeave(targets []workspaceLeaveTarget, single bool, apply func(discard bool)) bool`（true 表示拦截），新的 `(*Window).workspaceLeaveDialog(c *ui.Context)`、`(*Window).workspaceLeaveTargets(owners []filePageKey) []workspaceLeaveTarget`（nil 为窗口所有页）、`filePathInRoot(oldRoot, name, newRoot string) (string, bool)`、`(*Window).changeFileRoot(relative string)`。任务 6 为缺失文件提供另存动作。

- [ ] **Step 1 — 写失败测试。** `TestFileLeaveSingle` 从关闭和替换入口定位 Save/Don't save/Cancel，脏预览用人为构造的状态覆盖防御分支。取消后同一文档和 tab ID 保留，不保存时只关闭目标，保存成功后执行续接。`TestFileLeaveMultiple` 用同 basename 不同目录、一个后台 Files 页和三个草稿，断言行显示根相对路径且来源可辨，窗口或页操作只弹一个 modal。断言选择「全部保存」严格逐项等回包，第二项冲突时第三项保持草稿、离开次数为 0、第一项仍干净。取消后在冲突文件解决，再重试可离开一次。覆盖刷新、视图两个数据开关、关闭非当前外层 Files 标签、关闭窗口和退出。`TestFileRootChangeDrafts` 对 `sub/in.go` 和 `submarine/out.go` 验证 pin 到 `sub` 时两项都列入整页确认，根内项重写为 `in.go`、根外关闭。取消、预解析失败和 pin 回复失败均保持旧根、偏好和未保存草稿。最新 `TestFileWorkbenchNavigationKeepsDraftOnCancel` 将 pin 与「会话目录」拆成不同断言，后者实际打开或切换一个外层标签时保留源页草稿，无 modal。

  ```go
  if a.document.dirty() || !b.document.dirty() || !c.document.dirty() || leaveCalls != 0 {
      t.Fatal("a conflict must stop batch save and leave the page open")
  }
  if _, ok := filePathInRoot(root, "submarine/out.go", filepath.Join(root, "sub")); ok {
      t.Fatal("a sibling path survived the root change")
  }
  ```

- [ ] **Step 2 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window -run 'Test(FileLeave(Single|Multiple)|FileRootChangeDrafts|FileWorkbenchNavigationKeepsDraftOnCancel)' -count=1`，预期旧对话框只知道当前单一文档。
- [ ] **Step 3 — 实现替换对话框。** 把待执行操作和目标列表移到窗口。单个标签的关闭或替换用现有「保存 / 不保存 / 取消」。整页离开即使只有一个草稿也使用列表与 `fileWorkspace.saveAll`（「全部保存」/ “Save All”）、`fileWorkspace.discardAll`（「全部放弃」/ “Discard All”）、取消。滚动列表使用转义后的路径，跨页同名时显示页根。已有保存未完成时等同一请求回包。保存队列每次发一个 IPC，失败、冲突或仍有新编辑时停在该项并显示原因，保留已完成的结果。允许取消后切到失败标签处理冲突。只在全部选中项干净或用户明确放弃后执行操作。存盘、取消及 Escape 回调清除待执行操作一次。
- [ ] **Step 4 — 接入销毁入口。** 刷新、gitignore 和隐藏文件使用当前文件页的所有草稿，确认后保留标签身份及选择，清除已确认放弃的内容和过期读取状态。换行与仅改动只改显示。关闭顶层 Files 标签及其批量关闭操作按具体 IDs 收集，包括不在前台的页；关闭 session 收集其所有页；关闭窗口收集该窗口全部页；退出串联所有打开窗口的确认后再调用原有 Quit。旧 daemon 对照现有 P1a 关闭与离开路径。
- [ ] **Step 5 — 接入根目录变更。** 对会修改同一 Files tab.Directory 的 pin，先用现有 `resolveFilePath` 获得规范目标，按整页确认，在 pin 成功后按路径分段转换根内标签并关闭根外标签。用 `filepath.Rel` 与 `filepath.IsLocal` 检查边界，不用字符串前缀。防止 daemon 状态广播先于 pin 回包时重复重载或提前丢弃。目标根不匹配时保留草稿供重新确认；取消或失败时无状态提交。回会话目录沿用 daemon 创建或复用目标 Files 标签的行为，按普通外层切换处理。
- [ ] **Step 6 — 跑 Green。** 重跑 Step 2 和 `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window ./internal/core/i18n -count=1`，预期 PASS。
- [ ] **Step 7 — 提交。** 格式化并暂存本任务文件，提交 `feat: confirm unsaved files before closing or reloading`。

## Task 6 — 改名跟随、删除保留草稿和另存

**Files**

- Create `internal/ui/window/files_external.go`、`internal/ui/window/files_external_test.go`。
- Modify `internal/ui/window/{files,files_tabs,files_watch,files_leave,file_edit,files_editor,workspace_document,files_git}.go`、`internal/core/i18n/locales/fileWorkspace.{en,zh-CN}.json`。

**Interfaces**

- Consumes 任务 1 的文档状态、身份及另存字段，`(*Window).applyFileDocumentReply(group *fileTabGroup, tab *fileTab, reply inspectionReply)`、`(*Window).persistFileTabs(group *fileTabGroup)`、`(*Window).refreshEditedFiles(op, target string, result ipc.ResolvedFilePath)`。
- Produces `(*Window).renameWorkspaceFiles(group *fileTabGroup, from, to string)`、`(*Window).markWorkspaceFileMissing(group *fileTabGroup, tab *fileTab)`、`(*Window).saveWorkspaceTabAs(group *fileTabGroup, tab *fileTab, name string, done func()) bool`。沿用任务 2 的显式文档所有者，另存仅以新目标替换根相对路径。

- [ ] **Step 1 — 写失败测试。** `TestFileTabsRename` 断言 ohtty 树中改名及已验证外部改名均保留相同 ID、editor、buffer 版本和未保存内容，更新标题、保存路径和持久偏好。目录改名递归重写已开后代，`foobar` 不随 `foo` 移动。IPC 失败、晚到的旧路径回包及目的地已有已删除草稿时保留原草稿。`TestFileTabsMissing` 断言废纸篓和 `"missing"` 对 clean 关闭该项，对 dirty 保留原 editor 和文本，显示「文件已删除」和「另存为…」，普通保存不能覆盖重新出现的同名文件。网络、权限、失效 root 只显示检查错误。`TestFileTabsSaveAs` 用可控回包验证存在目标、保存失败、取消和成功四条路径。失败或取消时草稿仍脏，成功后同一 ID 移到目标，内容字节和 revision 来自实际提交，Save As 发出后再编辑仍标脏。

  ```go
  w.markWorkspaceFileMissing(group, tab)
  if group.activeTab() != tab || !tab.document.dirty() {
      t.Fatal("external deletion lost the active unsaved draft")
  }
  ```

- [ ] **Step 2 — 跑 Red。** `GOWORK=off CGO_ENABLED=1 go test ./internal/ui/window -run 'TestFileTabs(Rename|Missing|SaveAs)' -count=1`，预期当前文件操作会重置 preview 或把缺失当通用错误。
- [ ] **Step 3 — 处理写操作和外部回包。** 沿用任务 2 的所有者分发处理 rename/trash 回包，即使外层页面已经切换。按源根与路径分段匹配受影响的标签，目录包含其所有后代。相关文件正在保存时先等回包，防止旧路径写入与操作交错。本地 rename/trash 可以携带未保存内容继续执行，更新路径或标记缺失。刷新目录和 Git 标记时不重置无关标签。创建文件仍可打开新预览，创建目录保持编辑区。存在与改名目标相同的未保存标签时保留其原草稿，并报告冲突；禁止保存覆盖其文件。跟随外部改名时以返回路径重定位同一个 tab，按旧 revision 处理同次外部内容变更。活跃文档检查只提供一个已知 Git rename 候选；未观察过的路径缺失直接走缺失流程。
- [ ] **Step 4 — 实现删除提示及另存。** 清洁标签立即关闭并更新偏好，脏标签保留并固定，使用 `fileWorkspace.deleted`（「文件已删除」/ “File deleted”）、`fileWorkspace.saveAs`（「另存为…」/ “Save As…”）和 `fileWorkspace.saveAsPath`（「当前根目录内的新文件路径」/ “New file path within this folder”）。在当前根目录内用相对路径输入，建议同目录带 `-copy` 的文件名。用 `DocumentCreate` 保存至不存在的目标。成功后重绑同一标签的路径、revision 和身份，更新选择与偏好。缺失仍有草稿时，普通保存以及确认中的「保存」引导另存，批量保存等该项处理完再继续。取消或失败保留草稿。若旧名出现别的对象，继续保留待另存状态；只有已验证为同一对象的改名可以解除。延用单可见标签的 1.2 秒检查，不额外扫描各文件。
- [ ] **Step 5 — 跑 Green。** 重跑 Step 2、任务 4 的轮询计数与任务 5 的批量保存测试，预期 PASS。
- [ ] **Step 6 — 提交。** 格式化并暂存本任务文件，提交 `feat: follow file moves and recover deleted drafts`。

## Task 7 — macOS E2E、截图与全量验收

**Files**

- Create `e2e/files_workbench_tabs_darwin_test.go`。
- Modify `e2e/file_workspace_darwin_test.go`、`e2e/files_workbench_darwin_test.go` 中与外层标签切换和整页确认有关的旧断言。
- Test `e2e/file_context_darwin_test.go`、`e2e/file_workspace_protocol_darwin_test.go`、`e2e/inspection_perf_darwin_test.go`。

**Interfaces**

- Consumes `workspaceFixtureWithState(t *testing.T, seed func(string) model.State) (string, *daemon.Daemon, *client.Client)`、`launchGitFixtureWindow(t *testing.T, root, appearance, session, tab string) *automation.Window`、`(*automation.Window).SaveScreenshot(path string)`、`OHTTY_E2E_WINDOW_WIDTH`。
- Produces `TestE2EFilesWorkbenchTabs(t *testing.T)`、`OHTTY_FILES_WB_P1B_EVIDENCE` 指定截图目录。

- [ ] **Step 1 — 写验收测试。** 覆盖浅色/深色和 1100/1440 的四组组合，每组使用包含两个 Files 页的临时 Git 仓库和独立 profile，设置英文以固定节点断言。用树单击验证预览替换、真实指针双击验证固定，编辑另一个预览验证固定和圆点，悬停验证关闭按钮。构造两个草稿后切外层无弹窗，点刷新出现两个路径且能取消，取消后两份草稿仍在。批量保存后核对磁盘内容。用本地 UI 改名和外部文件删除验证跟随与保留，Save As 后核对实际字节。通过重启窗口、复用隔离 data-dir 检查两页的当前项和固定状态恢复。12 标签上限、全脏拒绝、恢复请求数和轮询计数由前述单元测试锁定。更新既有 CmdOrCtrl+W 的整页确认断言，单标签关闭通过内层按钮验收。

  ```go
  win.Find(a11y.RoleTabList, "File tabs").Wait()
  win.Find(a11y.RoleText, "File deleted").Wait()
  win.Find(a11y.RoleButton, "Save As…").Wait()
  ```

- [ ] **Step 2 — 跑 Red。** 在独立临时基线 checkout `aac9160` 中复制新增 E2E 文件，按 Step 3 的隔离方式运行，只选浅色 1100，预期缺少内层标签栏且失败。原工作区留在当前分支。
- [ ] **Step 3 — 跑 Green 并取证。** 沿用 P1a fixture 的 Go cache 传递，在替换 HOME 前取 GOMODCACHE 和 GOCACHE。设置临时 `HOME`、`CODEX_HOME`、`CLAUDE_CONFIG_DIR`，清空 SSH_AUTH_SOCK 等继承变量，以 `--data-dir` 启动隔离实例。每组校验实际窗口宽度和主题，截图 `tabs-<appearance>-<width>.png`、`leave-<appearance>-<width>.png`、`deleted-<appearance>-<width>.png`，共 12 张。首组图同时包含一个斜体预览和一个带 ● 的固定标签。

  ```bash
  t74_common="$(git rev-parse --path-format=absolute --git-common-dir)"
  t74_evidence="$(dirname "$(dirname "$t74_common")")/outputs/agent-terminal-design/qa/files-wb-p1b"
  mkdir -p "$t74_evidence"
  OHTTY_FILES_WB_P1B_EVIDENCE="$t74_evidence" TANGO_E2E=1 GOWORK=off CGO_ENABLED=1 \
    go test ./e2e -run '^TestE2EFilesWorkbenchTabs$' -v -count=1
  ```

  命令以主仓库的父目录为基准，写入 `outputs/agent-terminal-design/qa/files-wb-p1b/`。逐图确认标签高度、截断、路径和状态栏、列表与按钮在两种宽度下无重叠，删除提示和另存可见。再以相同隔离方式运行 `^TestE2E(FileWorkspace(Protocol)?|FilesWorkbench(GitLimit)?|FileContextWrites|ReadOnlyFileContextMenus)$`，预期 PASS。
- [ ] **Step 4 — 复验虚拟树。** 复用 `TestE2EInspectionPerformance` 的隔离方式，在 `aac9160` 与本分支上用同一可重建的 10,000 文件 fixture 串行比较。运行 `TANGO_E2E=1 GOWORK=off CGO_ENABLED=1 go test ./e2e -run '^TestE2EInspectionPerformance$' -v -count=3`，保留 500 ms 首屏门槛并记录首屏 median/p95，复测持续回退。
- [ ] **Step 5 — 跑全量检查。** 下列命令全部退出 0，且 `gofmt -l` 无输出。

  ```bash
  GOWORK=off CGO_ENABLED=1 go test ./...
  gofmt -l internal e2e main.go
  GOWORK=off go vet ./...
  GOWORK=off CGO_ENABLED=0 GOOS=linux go vet ./...
  GOWORK=off CGO_ENABLED=0 GOOS=windows go vet ./...
  git diff --check
  ```

- [ ] **Step 6 — 提交。** 暂存 E2E 文件和本任务所需的修正，提交 `test: verify files workbench tabs and screenshot layouts`。截图留在约定的仓库外目录。
