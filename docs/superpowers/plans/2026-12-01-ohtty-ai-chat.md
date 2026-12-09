# T23 AI 聊天与终端承接实施计划

> **执行方式**　实施时使用 Superpowers 的 executing-plans，按任务逐项核验。复选框记录执行进度。

**目标**　在项目会话内提供 Agent 选择、CLI 管理及结构化聊天，Claude Code 和 Codex 首发支持聊天与终端沿用同一个厂商会话 ID。

**架构**　daemon 管理 Agent 目录、对话元数据和写入权。CLI 终端沿用 T22 的 PTY 宿主，结构化聊天使用可独立接回的本地 Agent 宿主。Go 适配器把厂商协议转为统一事件，Tango 通过版本化 IPC 显示时间线、操作状态和提醒。

**技术栈**　Go 1.27、Tango、现有本地 IPC、JSON/JSONL、Claude Stream JSON、Codex App Server。

**依据**　T23《ohtty AI 聊天、终端承接与新建选择》及其 28 个界面场景，用户已确认下面四项交互。代码基线已核对至 `3255b84`，含类型标签 `05af79c` 和独立 PTY 宿主 `33cd4d5`。

## 已确认的交互

| 决定 | 验收行为 |
| --- | --- |
| 新建标签页 | `⌘T` 打开 Agent 选择器并聚焦上次成功组合。`＋` 重复该组合，`⌄` 打开选择器。首次为 Shell / 终端，可直接回车。`⌘N` 和侧栏 `＋` 的选择器同时确认目录及首个标签。 |
| 双向承接 | Claude Code、Codex 两个方向均沿用同一个厂商 ID。等原端完成保存并确认退出或释放后，目标端接手。 |
| 首期覆盖 | Claude Code、Codex 提供结构化聊天及完整双向承接。其余 Orca 目录项提供已安装 CLI 的终端入口、可用提醒和上下文交接。Gemini CLI 作为附加目录项。 |
| 派生落点 | 默认在当前项目新开标签，使用新厂商 ID、保留原对话和共享项目文件。跨 Agent 或缺少原生派生时，展示可编辑的上下文草稿。 |

## 全局约定

- 实施使用由最新本地 `main` 创建的独立工作树及 `feat/ai-chat` 分支。里程碑前 rebase 最新 `main`，解决与共享入口及 T18 SSH 的冲突后重跑相关测试。提交作者使用 `tango`，保持提交正文无尾注，由协调者合并。实施分支留在本地。
- 公共仓库使用相对路径、虚构的会话样本与公开资料。代码复用来源限定 MinCode 开源版 `mincode-oss@5c6d22b`，沿用原版权与 AGPL 许可。Go 模块沿用仓库依赖，提交范围排除本地 `replace`、`go.work`、凭证和个人数据。
- 第一期本地实现以 Claude Code `2.1.333`、Codex CLI `0.172.0` 为兼容样本。启动能力按已验证的探测结果启用。测试默认使用假 CLI、公开协议样本和临时 profile。需要发真实 AI 请求时，先通过 Orca ask 送审，在临时目录和隔离 profile 里执行最少必要轮次。
- 安装、更新、卸载由用户确认后在可见操作终端运行。版本查询读取已验证发布源的元数据。用户数据默认保留，显式勾选清理时单独确认已证明归属的条目。
- 辅助进程、会话状态与工作目录按执行主机和 profile 隔离。发布验证使用独立应用副本和临时 `--data-dir`，并覆盖旧 daemon/窗口和上一版 PTY 宿主的互操作。

## 实施顺序与文件边界

| 阶段 | 任务 | 可核验产出 |
| --- | --- | --- |
| A · 本地目录与工具 | 1 → 2、3 | 全目录可搜索。已安装 Agent 可启动终端并提供可用提醒。工具页可检测和管理 CLI。 |
| B · 本地聊天与承接 | 4 → 5 → 7 → 6 → 8 → 9 | 两家厂商可结构化聊天、同 ID 双向接续、断点恢复和派生。完整本地验收。 |
| C · 厂商与远端扩展 | 10，依赖 T18 提供的执行主机与认证机制 | 按能力逐项启用 ACP/RPC 聊天和 SSH 工具操作，同 ID 接续按厂商验收。 |

| 文件范围 | 职责 |
| --- | --- |
| `internal/core/agent/registry.go`、`probe.go`、`launch.go`、`install.go` | 目录、能力、CLI 路径和来源探测、argv、可审查的安装方案。 |
| `internal/core/agent/claude`、`internal/core/agent/codex`、后续 `internal/core/agent/acp` | 厂商传输、历史、停止、审批问答和模型能力映射。 |
| `internal/core/model/conversation.go`、`internal/core/model/tabs.go`、`internal/core/store/chat_journal.go` | 对话身份、标签引用、写入权元数据和 JSONL 投影。 |
| `internal/ui/daemon/agent_tools.go`、`chat.go`、`chat_host.go`、`chat_handoff.go`、`chat_attention.go` | 工具管理、聊天 IPC、持有进程、两端互斥交接和提醒。 |
| `internal/ui/window/agent_picker.go`、`agent_tools.go`、`chat.go`、`chat_timeline.go`、`chat_handoff.go` | Tango 视图。现有快捷键、标签栏、侧栏及设置页只加相应入口。 |

## 优先回归的故障

- 退出已完成但目标启动回执丢失。任务 8 要求启动恢复先查宿主和 operation ID，最多有一个写入方。
- 厂商 ID 在另一账号或主机重复出现，或旧 PID 被复用。任务 4 与 8 核验完整身份和进程实例后才恢复。
- 杀死 daemon 时仍有一轮及一项审批在途。任务 7 验证宿主持续运行、补齐事件和原请求关联，未确认送达的消息进入可编辑草稿。
- 工具确认后绝对路径变更、更新包来源不匹配、卸载器留下另一安装。任务 3 核验实例指纹、真实退出码和重检结果。
- 旧窗口加载含新标签的会话。任务 4 校验旧客户端的投影和 mutation 限制，往返编辑后新标签及配置可还原。

### Task 1: Agent 目录、探测、终端启动与提醒

**文件**　新增 `internal/core/agent/registry.go`、`probe.go`、`launch.go` 和同目录测试。修改 `internal/core/model/model.go`、`internal/ui/daemon/command.go`、`recovery.go`、`hooks.go`、`internal/core/ipc/control.go`、`internal/core/ipc/frame.go`。沿用 `internal/core/agenthook` 与 `internal/core/hookconfig` 的事件验证和配置路径。

**接口**　`Lookup(id ID) (Descriptor, bool)`、`Probe(ctx context.Context, host Host, id ID) (Inventory, error)`、`TerminalLaunch(instance Instance, options LaunchOptions) (LaunchSpec, error)`。`LaunchSpec` 给出绝对文件名、argv、cwd、按主机解析的环境。`Inventory` 包含路径指纹、来源、版本、唯一安装实例及能力。协商 `AgentToolsV1` 后提供目录查询、探测与启动，任务 3 在同一版本能力上接工具管理。目录项记录终端、结构化聊天、提醒、精确续接与发布渠道所需的声明及证据。

- [ ] 增加 `TestCatalogMatchesOrca14283`、`TestProbeGUIAndLoginPATH`、`TestTerminalLaunchArgv`、`TestAgentAttentionFallback`。断言 44 个 ID 加 Gemini、Teams 共用 Claude 二进制、OpenCode 和 Qoder 的产品线分开。不同 PATH 命中、PATHEXT、符号链接变更、Windows 含空格路径和缺失 CLI 都有对应报告。弱屏幕识别只定位终端。
- [ ] 执行 `GOWORK=off go test ./internal/core/agent ./internal/ui/daemon -run 'Test(Catalog|Probe|TerminalLaunch|AgentAttention)'`，记录新接口或断言失败。
- [ ] 建立独立目录并让 daemon 先按目录解析，再沿用现有 PTY 启动。保留旧 Shell、Custom、Claude、Codex 持久化命令兼容。支持已核验的官方 Hook 或插件声明，沿用进程实例和轮次去重，未知事件使用当前屏幕提醒。移植仅限 OSS 路径探测与已证明可用的解码逻辑。
- [ ] 重跑目标用例及 `go test ./internal/core/hookconfig ./internal/core/agenthook`，记录各项 PASS。单独提交目录与启动实现。

目录验收集为 `claude`、`claude-agent-teams`、`codebuddy`、`openclaude`、`codex`、`devin`、`ante`、`trae`、`muse`、`dsh`、`zcode`、`autohand`、`opencode`、`opencode2`、`mimo-code`、`pi`、`omp`、`prime-agent`、`qoder`、`qoder-cn`、`antigravity`、`aider`、`goose`、`amp`、`kilo`、`kiro`、`crush`、`aug`、`cline`、`codebuff`、`freebuff`、`command-code`、`continue`、`cursor`、`droid`、`kimi`、`mistral-vibe`、`qwen-code`、`rovo`、`hermes`、`openclaw`、`copilot`、`grok`、`jcode`，加 `gemini`。

### Task 2: 新建选择器与快捷键

**文件**　新增 `internal/ui/window/agent_picker.go`、`agent_picker_test.go`。修改 `window.go`、`tabbar.go`、`create.go`、`tabs.go`、`settings_view.go` 及 `typed_tabs_darwin_test.go`、`qa_darwin_test.go`、`t20_darwin_test.go`。现有文件/Git、自定义命令入口保留。

**接口**　窗口调用 `openAgentPicker(scope pickerScope)`、`launchAgentChoice(choice model.AgentLaunchChoice)`。daemon 按执行主机存 `AgentLaunchChoice{AgentID, Surface, Model, Effort}`，成功启动才前移默认值。

- [ ] 写 `TestAgentPickerShortcutsAndDefaults`、`TestAgentPickerUnsupported`。覆盖首次 Shell、取消后默认值、启动失败后默认值、成功后快捷重复、按主机记忆、键盘焦点及第 1 个标签。修改现有 GUI 用例为 `⌘T` 打开选择器再回车。
- [ ] 执行 `GOWORK=off go test ./internal/ui/window -run TestAgentPicker`，记录红测。
- [ ] 实现同一个选择器用于 `⌘T`、`⌄`、`⌘N` 和侧栏入口。菜单显示聊天/终端能力、系统 CLI 登录、可用模型和推理强度。旧连接仍可用原创建路径。缺失项动作带上 host、目录和选择器草稿进入任务 3。
- [ ] 重跑目标用例和 `TANGO_E2E=1 GOWORK=off go test . -run TestE2ETypedWorkspaceTabs -count=1`，确认快捷键和类型标签共存。单独提交。

### Task 3: 设置 → AI 工具

**文件**　新增 `internal/core/agent/install.go`、`internal/ui/daemon/agent_tools.go`、`internal/ui/window/agent_tools.go` 及各自测试，扩充 `internal/core/ipc/control.go`、`internal/ui/daemon/tabs.go` 和 `internal/ui/window/settings_view.go`。

**接口**　`PlanToolOperation(ctx, ToolRequest) (ToolPlan, error)` 与 `StartToolOperation(ctx, operationID, confirmedFingerprint) (TabRef, error)`。计划字段包括 host、实例指纹、来源、argv 或声明的官方脚本、目标范围与可选数据项。重新检测时按该 host 刷新目录。

- [ ] 写 `TestToolOperationConfirmation`、`TestToolOperationDoesNotReplay`、`TestToolUpgradeSourceMismatch`、`TestToolUninstallInventory`。断言确认前无进程，旧指纹失效，共享配置受到保护，重复调用聚焦原标签，重检能识别其他同名安装。模拟操作终端失败和中断。
- [ ] 执行 `GOWORK=off go test ./internal/core/agent ./internal/ui/daemon ./internal/ui/window -run TestTool`，记录红测。
- [ ] 接入 CLI 清单、正式版本元数据、GUI 与登录 shell PATH 对比、绝对路径选择和来源匹配。经确认的命令用普通 PTY 操作标签显示输入、输出和退出状态。安装或卸载失败后仍重检。T22 重连活操作终端，冷恢复时仅标为待重检。
- [ ] 用临时目录中替身 npm、brew、winget 和脚本运行器重跑测试。检查未知来源只显示文档与手动入口，最近安装成功能返回原选择器。单独提交。

### Task 4: 对话模型、JSONL 与 IPC

**文件**　新增 `internal/core/model/conversation.go`、`internal/core/store/chat_journal.go`、`internal/core/ipc/chat.go`、`internal/core/client/chat.go`、`internal/ui/daemon/chat.go` 和相应测试。修改 `model/tabs.go`、`store/store.go`、`ipc/frame.go`、`daemon/daemon.go`。

**接口**　`ConversationKey{AgentID, HostID, ProfileID, NativeID}`，`Conversation{ID, Key, CWD, ParentID, ParentCheckpoint, Owner, PendingHandoff}`，`Owner{Surface, Instance, Generation}`。`ProfileID` 由厂商有效历史存储和账号语境生成。`TabKind("chat")` 引用内部 ID。`ChatJournal.Append(conversationID, events) (Cursor, error)` 与 `Read(conversationID, after, limit) (Page, error)`。协商 `ChatV1`，IPC 支持 create、history、subscribe、send、interrupt、answer、handoff、fork。

- [ ] 写 `TestChatMigration`、`TestChatLegacyClientProjection`、`TestChatJournalReplay`、`TestConversationKeyScope`。覆盖旧 JSON、不同 host/profile 的同 ID、孤儿索引引用、半行日志、重复事件、部分写入、旧客户端移动或关闭可见标签后的数据完整性。
- [ ] 执行 `GOWORK=off go test ./internal/core/model ./internal/core/store ./internal/core/ipc ./internal/ui/daemon -run 'Test(Chat|ConversationKey)'`，记录红测。
- [ ] 元数据依现有 store 原子落盘，按对话追加已确认事件并写 checkpoint，先写事件再公布水位。按持久化序号补页。旧客户端只看到可操作的标签，daemon 对它的命令保留未投影条目并拒绝可能整体覆盖数据的操作。厂商转录是原对话恢复来源，JSONL 是 ohtty 回放视图。
- [ ] 重跑定向用例，开放聊天能力前验证旧会话、旧窗口和旧 daemon 的双向组合。单独提交。

### Task 5: Claude Code 与 Codex 程序化适配

**文件**　新增 `internal/core/agent/adapter.go`、`internal/core/agent/claude/stream.go`、`internal/core/agent/codex/appserver.go` 和各自 `testdata`、测试。仅在协议样本需要的地方增加厂商方言。

**接口**　`Adapter.Capabilities(instance Instance, profile Profile) Capabilities`、`Open(ctx, StartRequest) (Run, error)`。`Run` 提供 `Events`、`Send`、`Interrupt`、`Resolve`、`Release`、`ReadHistory`。`StartRequest` 具有显式 `StartNew` 或 `ResumeExact`、有效 profile、cwd 与 ID，事件包含 turn/item/request 标识。`Fork` 返回新厂商 ID 与 checkpoint。

- [ ] 写 `TestClaudeStreamResumeAndQuestions`、`TestCodexAppServerResumeAndApproval`、`TestProviderReleaseAndFork`。验证 Claude init 绑定 ID、分块文本、AskUserQuestion 和审批互不覆盖。验证 Codex JSON-RPC 初始化、`thread/resume`、`turn/start`、`turn/interrupt`、服务端请求回复及 `thread/fork`。错误样本有畸形帧、未知事件、退出未确认、归档和已占用。
- [ ] 执行 `GOWORK=off go test ./internal/core/agent/claude ./internal/core/agent/codex`，记录红测。
- [ ] 实现 Claude 持久化 Stream JSON 和 Codex stdio App Server。厂商能力驱动审批选项、附件内容、模型和 effort。Claude print 启动遵循项目已有信任判定及厂商默认权限语境。结构化适配读取上一版 transcript 的文件名、宿主和内容身份，历史重放只生成展示事件。
- [ ] 重跑两套 fake CLI 及协议测试，核对 argv 和环境与厂商 CLI 登录兼容。单独提交。

### Task 6: 聊天界面与提醒

**文件**　新增 `internal/ui/window/chat.go`、`chat_timeline.go`、`chat_test.go`、`internal/ui/daemon/chat_attention.go` 和 `chat_attention_test.go`。修改 `internal/ui/window/page.go`、`tabbar.go`、`sidebar.go`、`notifications.go`、`internal/core/model/attention.go`。

**接口**　窗口按 chat ID 请求历史和订阅，审批/问答带最新 `Generation` 和原始 `RequestID`。`ConversationID` 可映射到当前项目、标签和分屏。`AttachmentRef` 指向同 profile 私有附件和声明的媒体类型。

- [ ] 写 `TestChatPanelsAndComposer`、`TestChatAttentionRoutesToOwner`。断言回放和实时增量去重，手动离开最新位置继续阅读，切模型仅影响下一轮，审批仅可答一次，旧世代事件有历史记录且不弹重复提醒。
- [ ] 运行 `GOWORK=off go test ./internal/ui/window ./internal/ui/daemon -run 'TestChat(Panels|Attention)'`，记录红测。
- [ ] 实现时间线、工具折叠、审批、单选/多选/文本问题、流式停止、错误重试、草稿、图片/附件和 `@` 文件。用已注册的斜杠命令与厂商能力驱动菜单。沿用 Tango 组件及原文件范围校验，提醒冒泡到当前标签和侧栏。完成时通知现有 Git 刷新。
- [ ] 重跑目标用例，记录模型/附件/问答在两种厂商能力下的实际可用状态。单独提交。

### Task 7: 聊天宿主与 T22 恢复

**文件**　新增 `internal/ui/daemon/chat_host.go`、`chat_host_test.go`，修改 `main.go`、`internal/ui/daemon/daemon.go`、`recovery.go`、`internal/core/ipc/chat.go`。独立本地 socket 和凭据沿用 PTY 宿主模式，Windows 使用现有当前用户命名管道基础设施。

**接口**　`AttachChatHost(ctx, conversationID, instance, after) (HostSnapshot, error)`，快照含进程身份、世代、已确认的轮次、待处理请求和事件水位。`HostSnapshot` 的确认与超时分别映射到现有运行状态及未知状态。

- [ ] 写 `TestChatHostSurvivesDaemonKill`、`TestChatHostRestoresApproval`、`TestChatUnknownDeliveryKeepsDraft`。比较 PID、订阅序号、两条连接恢复、审批接回与未确认发送。
- [ ] 运行 `GOWORK=off go test ./internal/ui/daemon -run 'TestChat(Host|UnknownDelivery)'`，记录红测。
- [ ] 由宿主持有厂商进程和请求表，daemon 重启先接回，再按持久化的世代和水位补读。冷恢复还原最后已保存的轮次。未确认的发送恢复为草稿，由用户检查后选择重试。通过开关在宿主和界面均可用后暴露 `ChatV1` 的创建动作。
- [ ] 进程级测试分别执行正常退出和强制结束 daemon，确认同一宿主继续输出。单独提交。

### Task 8: 同 ID 双向承接

**文件**　新增 `internal/ui/daemon/chat_handoff.go`、`chat_handoff_test.go`、`internal/ui/window/chat_handoff.go`。修改 `daemon/command.go`、`recovery.go`、`hooks.go`、`pty_proxy.go`，与 `terminal_context.go` 及快捷键接通。现有 `Pane.RecoveryPaused` 用于挂起该分屏的自动重建，操作归属由对话元数据持久化。

**接口**　`BeginHandoff(ctx, HandoffRequest) (HandoffStatus, error)`、`GetHandoff(ctx, operationID) (HandoffStatus, error)`。请求包含源分屏/聊天、目标形态、世代与 operation ID。状态为检查、等待结算、等待释放、目标启动、目标就绪、归属未知或恢复待选。

- [ ] 写 `TestChatHandoffRoundTrip`、`TestChatHandoffInterleavedRecovery`、`TestChatHandoffNoExitProof`、`TestChatHandoffExternalOwnerAndPIDReuse`。两个 Adapter 样本验证 A→B→A 的 ID 和历史。并发两个窗口、旧 Hook 到达、目标回执丢失及任一阶段崩溃时，断言只存在一个写入方。
- [ ] 执行 `GOWORK=off go test ./internal/ui/daemon -run TestChatHandoff`，记录红测。
- [ ] 使用当前 OS 用户有权限的共享运行目录，按 `ConversationKey` 摘要实施 ohtty 所管理写入方的进程间锁。同一设备上的两个 ohtty profile 若共用厂商历史，也由这一把锁协调。对外部 CLI 用厂商占用信号、进程实例和转录佐证，证据不足则提示在原进程处理。
- [ ] 将交接记录持久化后冻结源端自动重建和写入。等轮次结算与历史保存，再确认 CLI 正常退出或聊天线程释放。手工 CLI 可提示用户在原分屏退出，等宿主证明前台进程已换回 shell。保留屏幕历史并校验最新 checkpoint。目标按相同 host/profile/cwd 与精确 ID 启动。目标故障支持原端恢复与幂等重试。恢复启动顺序先对账交接，再调度聊天和 PTY 恢复。
- [ ] 连接 `⌘⇧J`、终端右键、聊天顶部及标签菜单。反向启动 argv 固定为 `claude --resume <id>` 或 `codex resume <id>`。在日志卡中显示等待、占用、退出待确认、失败、重试和已恢复。用两个模拟客户端重跑测试并单独提交。

### Task 9: 引用、派生和本地发布验收

**文件**　新增 `internal/ui/window/chat_context.go`、对应测试和 `ai_chat_darwin_test.go`。修改 `internal/ui/daemon/chat.go` 与 `internal/core/agent/adapter.go`。

- [ ] 写 `TestChatContextDraft`、`TestChatForkSameProject`、`TestE2EAIChat`、`TestE2EAIToolManagement`。断言终端选区、可见输出与最近命令输出保留出处，剪贴板动作仅复制，加入聊天先打开草稿。原生派生验证新 ID、同项目新标签和父 checkpoint，跨 Agent 草稿路径可编辑并显示目标。
- [ ] 运行定向测试记录红测。追加聊天菜单、终端选区入口和有界 VT 文本提取。先原生派生，能力缺失时让用户选择新对话并编辑上下文。附件及远端上下文发送前可查看来源和目的地。
- [ ] 运行全量、竞态、静态和 GUI 验收，逐项登记设计稿的 28 个界面情境，含旧版类型标签、T22 热升级/冷恢复和两端 PID 保持。原生 macOS、Linux、Windows 均记录测试或环境状态。推荐命令如下。

  ```sh
  GOWORK=off go test ./...
  GOWORK=off go test -race ./internal/...
  GOWORK=off go vet ./...
  TANGO_E2E=1 GOWORK=off go test . -run 'TestE2E(AIChat|AIToolManagement|PTYHostRecovery|TypedWorkspaceTabs|TerminalContextMenu)$' -count=1
  git diff --check
  ```
- [ ] 需要实证厂商互读时先通过 Orca ask，隔离 profile 下每家检查一次终端→聊天→终端的同 ID 路径。记录 CLI 版本、匿名化 ID、一轮共同历史、写入方归属、测试截图和已复现的限制。每个平台相应能力通过后再列为可用。提交并报协调者合并。

### Task 10: ACP/RPC 厂商扩展与 SSH

**文件**　按厂商新增 `internal/core/agent/acp` 或专用 adapter 与 fixture。远端执行入口与路径解析接 T18 已有接口，`internal/ui/daemon/agent_tools.go` 同步使用目标主机库存。开始任务前与 SSH 分支的已合并接口重新核对。

- [ ] 按 OpenCode v1/v2、Pi、Qwen、Kimi 的顺序逐项验证。每项先有 `Test<Provider>ResumeExact`、`Test<Provider>WriterRelease` 与通知契约样本。精确续接证据由宿主配置、厂商 ID 映射和双方转录互读组成。其余目录的聊天逐项复核，发布只启用已判定支持的能力位。
- [ ] 复用 MinCode OSS ACP 纯 Go 部分，按厂商补充 initialize、new/load、cancel、配置能力、问答和 replay 标记。账号选择按 host 保存引用及有效 profile，实际凭证交给操作系统或厂商登录。
- [ ] 增加 `TestRemoteAgentInventory`、`TestRemoteAgentHostDisconnect`、`TestRemoteToolOperation`。验证不同主机的安装、凭证和会话 ID，失联时冻结交接，重连后先核验原宿主。远端工具变更只在目标主机的可见操作终端中运行，结束后在同一主机重检。
- [ ] 独立验收每个厂商和每个远端能力，不支持的组合给出可定位终端或引用上下文的入口。每个通过的厂商或远端切片单独提交，供协调者合并。
