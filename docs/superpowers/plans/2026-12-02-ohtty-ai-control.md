# T53 ohtty AI 控制实施计划

**目标**　让 Claude Code、Codex 和脚本通过同一组工具读取 ohtty 的会话与终端，并按用户授权操作。

**设计依据**　已确认的《ohtty AI 控制设计稿》`ohtty-ai-control.html`。总开关默认关闭，同会话自动授权默认打开，同时提供 MCP 与 CLI。

**实现方式**　Go、现有本地 IPC、Tango UI 和 VT。MCP 与 `ctl` 做协议和参数转换，daemon 解析目标、验证调用方、作出授权决定并执行。同一工作树内逐项实现，审阅批准后开始。

## 技术约束

- 在 `feat/ai-control` 工作树实现，基线是含界面外部点击关闭修复的本地 `main`（`b1079ab`）。仓库根目录只保留 `main.go` 作为 Go 文件，单测跟随模块，端到端测试放在 `e2e/`。
- 使用现有 `d.sock` 或 Windows 命名管道。所有进程级读取和写入都以当前 profile 为范围。可参考 `mincode-oss` 的 AGPL 客户端如何处理逐行 stdio 与握手，MCP 服务独立实现。
- 使用临时 HOME、应用数据目录、XDG 目录和测试用 SSH 主机。实际的 Claude、Codex、SSH 配置与运行中的实例由验收环境隔离。发布文档使用产品路径和占位符。提交作者为 `tango <903300326@qq.com>`，提交信息省略尾注。

## 审阅重点

- 伪造当前 pane 的环境变量或桌面连接用途时，daemon 仍给出外部权限。用真实 socket 对端覆盖。
- 待批期间重建目标 pane、把 SSH 主机标为生产或撤销授权后，旧确认不能触发该操作。用确认事务测试覆盖。
- 用户在执行前输入半条命令，冷却到期后 AI 仍须等待干净提示符。用终端输入竞态测试覆盖。
- 配置预览后客户端写入新设置时，接入应要求刷新预览并保留新的内容。用配置事务测试覆盖。
- 短命令退出后再等待、启停开关期间存量订阅和取消并发时，结果应对应原命令并及时收尾。用终端和 stdio 契约测试覆盖。

## IPC 与调用方身份

在 `internal/core/ipc/frame.go` 加入 `AIControlV1`，保留 IPC v2。为 daemon 接入声明连接用途，首次握手后固定。客户端能力位只用于协商协议。后续所有包按已验证用途路由，窗口控制与 AI 操作各有独立的请求集合。

| 用途 | 新操作 | 回包与事件 |
|---|---|---|
| MCP、ctl 或兼容客户端 | `aiConnect` 带会话和分屏环境提示，`aiCall` 带工具名及按工具验证的参数，`aiSubscribe`、`aiUnsubscribe` 带资源 URI，`aiCancel` 带 IPC 请求 ID | `AIResponse` 含结果或稳定错误码。资源变化用 `AIResourceUpdate`，只携带 URI 与修订号 |
| 已验证的桌面窗口 | `aiControlSnapshot`、`aiUpdatePolicy`、`aiResolveApproval`、`aiGrantExternal`、`aiRevokeGrant`、`aiConfigPreview`、`aiConfigApply` | `AIControlUpdate` 推送请求、客户端、授权、活动和定位事件的增量。重连后以完整快照校正 |

- 优先从 socket 或管道读取内核给出的对端 PID。Darwin 用 `LOCAL_PEERPID`，Linux 用 `SO_PEERCRED`，Windows 用 `GetNamedPipeClientProcessId`。记录进程创建时间和可执行文件身份，沿有效父链查找经现有 `hostAuth` 获得的存活 `HostState.HostPID`、进程代际及 pane instance。父链走到其他 PTY host、出现代际变化或无法验证时终止验证。环境中的两个 ID 只帮助定位，验证出的 pane 决定身份；缺失提示时可由进程树反查。
- 同会话主体绑定到来源 pane instance。可验证的 Agent 进程位于来源链时加入其进程代际，用于内部授权与显示。Claude/Codex 显示名从 ohtty 的 pane 元数据或 daemon 核对过的提供方进程生成。无来源 PTY 的进程视作外部客户端。外部授权默认绑定当前本地客户端实例，识别和授权使用 daemon 枚举到的进程身份；需要使用一次性的 `ctl` 外部写权限时，先由设置明确授权可判别的客户端身份，CLI 可沿稳定的父客户端进程复用该授权。身份无法判别时保留只读权限。
- daemon 须区分真实桌面窗口和进程自己声明的窗口角色。使用 OS 查询的可执行文件身份与实际启动角色核对 ohtty 窗口和受控 helper。桌面角色可以发窗口请求，通知 helper 只可投递其通知，升级 helper 只可执行迁移需要的操作。主 socket 上的 AI 或未知连接使用 AI 路由，禁止改 settings、SSH、钩子或发原始流输入、布局变更及关闭请求。现有窗口和热升级通道用受信安装路径及角色核验保留兼容，并在合入前实测。现有 PTY host 私有端点继续使用 `hostAuth`，其凭据属于当前 OS 用户下的内部运行状态。权限控制范围是 ohtty 的接口，不把同一 OS 用户的文件访问和进程调试变成新的隔离层。
- 服务端把连接断开、取消和 daemon 关闭传给每个调用的 context。长等待、人工确认和命令运行并行处理，读取循环继续接收取消和订阅。限制并发，复用现有帧上限，合并订阅变更。任何耗时操作或用户确认都应在释放 daemon 布局锁后等待。旧 daemon 缺能力位时，MCP/ctl 报告需要更新的可操作错误。

## 授权与确认

daemon 内按顺序检查总开关、工具白名单、目标解析、调用方权限和操作级确认。由 daemon 用实时布局联结 session、tab、pane 及 SSH host，目标 ID 互相矛盾时返回参数错误。开启后已知的读取工具可看全部会话。关闭后工具及资源统一返回「AI 控制未开启」，取消等待和订阅并撤回待决卡片。重新开启后由客户端重新订阅。

| 场景 | 默认 | 操作规则 |
|---|---|---|
| 已验证来源，目标在本会话 | 允许 | 同会话设置关闭后，写操作改为逐次确认。可在自己新开的终端操作，或向当前确认空闲的现有 Shell 输入。当前用户输入保护仍生效。向现有活动 Agent 或前台程序发键时逐次确认 |
| 已验证来源，目标在其他会话 | 首次询问 | 提供允许一次、本会话总是允许、拒绝。设置可将跨会话操作改为拒绝。授权键含来源主体与目标 session ID，来源实例退出、目标会话删除或撤销时失效 |
| 外部客户端 | 只读 | 设置显示外部客户端，用户可逐一授予或撤销操作权限。外部只读请求直接返回权限错误。授权后普通写操作可执行，仍经高风险及输入保护判断 |
| `close` 或生产 SSH 的 `run_command`、`send_keys` | 逐次确认 | 只有允许一次、拒绝和前往终端。启动命令等价于一次命令写入，检查实际继承的主机，避免经创建分屏跳过确认 |

确认记录绑定请求 ID、来源主体、目标及目标实例、已校验参数和有效期。状态为待处理、允许一次、会话授权、拒绝、过期或取消。确认时原子消费待决请求，执行前复查开关、该次授权、目标实例、生产标记和输入状态。关闭标签/会话时复查受影响的子布局。设置更改、撤销、客户端断开、目标消失和超时都能回收待决请求。命令输入与布局变更各有一次提交点。没有目标会话的 `create_session` 属于普通操作，受来源主体的同会话设置或外部授权约束。启动命令的额外确认按实际执行目标判断。

使用 `internal/core/model/attention.go` 和 `internal/ui/daemon/delivery.go` 的入口显示「需要处理」、发送系统通知。每张确认卡使用单独的提醒键，可同一个 pane 同时出现多个请求，解决后只撤回对应的提醒。保留系统通知权限、静音和勿扰语义。记录每次工具调用的时间、已验证身份、工具、目标、可展示的动作摘要和结果。对终端输出、凭据、授权秘密和原始按键使用摘要或长度。日志按 UTC 日写入 profile 的私有 JSON 文件，滚动清理 7 天以前的条目，在启动、跨日和设置查询时执行清理。授权存放在 daemon 管理的状态中，临时批准和 pane 身份随实例失效。

## 工具接口

所有工具返回同一类型的成功对象或错误码。默认目标从已验证来源补齐，外部客户端对会话级操作传 session ID、对终端级操作传 pane ID。选错会话、非终端、无匹配命令与超时分别返回可读错误。

| 工具 | 主要输入 | 实现与返回 |
|---|---|---|
| `list_sessions` | 可选 `session` | 从布局、Agent、前台状态和提醒投影分组、会话、标签和分屏。显示目录、主机名称及空闲、运行中、跑完、待处理状态 |
| `read_terminal` | `pane`、`lines`、可选 `after_command` | 从 VT 缓冲区读取文字，默认 400 行。命令用 `command_id` 或最近的同名命令定位。返回已知的命令 ID、文本和截断标记。对已滚出历史的命令显式报告 |
| `get_attention` | 可选 `session` | 投影待审批、待回答、命令退出/失败及 AI 请求，读取不清未读 |
| `git_status` | `session`，可选 `pane` | 使用 daemon 认可的实际工作目录和既有本地/SSH Git 检查。返回分支、变更文件、增删统计，继承 Git 的无交互和可选锁关闭行为 |
| `wait_for` | `pane`、`until: text/exit/idle`、`text` 或 `command_id`、`timeout_ms` | 先查当前条件，再以有界订阅等待。字符匹配支持跨数据块。退出返回匹配命令的状态和退出码，默认 30 秒，允许至 10 分钟 |
| `open_tab`、`split_pane` | `session` 或 `pane`、`kind: shell/agent/files/git`、可选 `agent`、`directory`、`command`，分屏可用 `direction: right/down/left/up` | 复用创建会话、Tab 和 Node 布局事务。返回 session、tab、pane ID。终端型 Agent 走现有 catalog 和 launch 校验。文件/Git 分屏由布局叶子标记其类型，用现有浏览视图在分屏渲染。SSH 文件/Git 使用已保存的主机绑定和检查入口 |
| `run_command` | `pane`、`command`、`timeout_ms` | 空闲 Shell 单次提交，返回 `command_id`、退出码、去 ANSI 输出和截断标记。命令尚未退出而调用超时，返回 ID 供后续等待 |
| `send_keys` | `pane`、`text` 或 `keys` | 按顺序入终端输入队列。用固定按键映射处理回车、Tab、Escape、方向键、Ctrl+C 等常用终端键，返回已入队结果 |
| `focus` | `session`、`tab` 或 `pane` | 定位包含目标的桌面窗口，必要时打开工作区，使用现有前台定位机制。返回最终目标 ID |
| `notify_user` | `message`，可选 `session`、`pane` | 使用标准通知通道，显示在「需要处理」并可点击定位 |
| `create_session` | `directory`、`name`，可选 `agent` | 复用建会话逻辑和目录校验，返回初始 session、tab、pane ID |
| `rename` | `session` 或 `tab`、`name` | 复用会话及标签原有命名与保存事务 |
| `close` | 单个 `session`、`tab` 或 `pane` | 消费一次有效确认后进入原有关闭事务，包括进程退出与状态清理 |

终端状态读取以 `internal/ui/daemon/terminal.go` 的顺序输出为源，继承终端历史容量和关闭历史的语义。用 VT 解码字符。为 OSC 提示符和命令记录逻辑递增序号，使命令输出与前后提示符、其他命令及回放历史分隔。使用现有 OSC 633 命令行和 OSC 133 B/C/D 事件，在入队时保留预期命令和序号，匹配 C 后只接受本次 D 退出码；用户干预导致匹配失效时报告冲突。保留近期命令结果的有界缓存，以便短命令结束后调用 `wait_for`，用截断标记表示超容量。仅从新运行的事件恢复可执行的空闲状态。

把用户输入时间、提示符是否为刚就绪的干净输入行、自动输入保留及入队检查放在终端输入锁内。真实 GUI 键入或粘贴成功入队时更新输入代际；自动焦点报告和 VT 回复单独识别。键入后的部分命令使提示符变脏，即使经过 3 秒冷却，`run_command` 仍需等到下一次干净提示符。对最近 3 秒内输入的 pane，队列等待并复查，或在必须逐次确认时更新卡片提示并等待冷却。用户输入始终正常进入，排队的 AI 请求可通过取消、超时或撤销撤出。对已入 PTY 的命令，取消结束本次等待，命令进程继续由用户控制。重新连接的旧 PTY 等下一次 OSC 就绪后可用。支持 OSC 133 的 SSH shell 同样走此流程。

## MCP 与命令行

- 协议使用 JSON-RPC 2.0 和逐行 UTF-8 JSON，stdout 专供协议，诊断走 stderr。第一期使用任务要求的 `initialize` 版本族，首选 `2025-11-25`，兼容 `2025-06-18`、`2025-03-26` 与 `2024-11-05`，对不支持的版本返回首选版本。`2026-07-28` 使用逐请求版本字段和 `server/discover`，使用该版的客户端按 MCP 兼容流程可回退到 `initialize`，真实客户端验收时记录实际协议版本。
- 处理 `initialize`、`notifications/initialized`、`ping`、`tools/list`、`tools/call`、`resources/list`、`resources/templates/list`、`resources/read`、`resources/subscribe`、`resources/unsubscribe` 和取消通知。逐版本验证方法、订阅的能力字段、请求 ID 类型、JSON-RPC 错误、工具调用 `isError` 和通知的无回包语义。版本参考见 [MCP 版本协商](https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning#backward-compatibility-with-initialization-based-versions)。
- `ohtty://sessions` 使用会话投影。每个可读取终端可通过 `ohtty://pane/<id>/output` 取得与工具相同的纯文本。订阅通过 `notifications/resources/updated` 发送 URI，URI 读写均经 daemon 校验，首次订阅验证资源存在。布局变化发布资源列表变化，关闭终端时结束订阅。读取和被拒绝的尝试写入审计，自动更新只发送失效通知。
- 将工具名、JSON Schema、参数限制和返回 DTO 放入 `internal/core/aicontrol`，与 daemon/客户端共享。CLI 支持全部工具的完整名，兼容设计稿中的 `list`、`run` 短名。沿用 profile 解析和 `--data-dir`，支持 `--json` 及默认可读输出。非法参数、拒绝、超时具有稳定的 JSON 错误码和非零进程退出状态。命令本身的非零退出码是成功执行结果的一部分。

## 设置和工作区

- 在 `internal/ui/window/settings_view.go` 接入「应用设置 › AI 控制」，把视图放进 `ai_control_settings.go`。按设计稿摆放总开关、同会话开关、跨会话选项、外部权限、接入、已授权和最近操作。切换及撤销经 daemon 保存，界面展示当前快照。
- 在 `internal/core/hookconfig` 共用备份、原子写入、预览一致性检验和回滚逻辑。修改 Claude Code 的 `~/.claude.json` 中 `mcpServers.ohtty`，Codex 的 `~/.codex/config.toml` 中 `[mcp_servers.ohtty]`。真实路径由用户 HOME 和支持的客户端配置目录计算。用已安装 executable 路径挂接 `mcp`。先显示范围明确的统一差异，经窗口确认后提交预览 ID。若已存在用户管理的同名条目，展示冲突并保留已有内容。移除 ohtty 写入的条目也经差异预览与备份。并发编辑导致文件内容变化时要求重新预览。
- 在 `internal/ui/window/page.go`、`sidebar.go` 及终端分屏渲染处接入状态。画蓝色细边、右上「Claude 正在使用」等已验证客户端提示、侧栏「AI」。同一 pane 的并发操作按活动计数，最后一项结束后显示 10 秒。打开、分屏及输入操作有活动标记。会话取消或窗口重连时用 daemon 时间校正。
- 在窗口右下角显示待决确认卡。按队列展示请求来源、动作、目标会话和 pane，生产主机名称标红。前往终端使用现有定位逻辑。用户以键盘和鼠标可处理。切换会话仍可访问待决卡片，已处理或过期项目退出 UI。

## 实施顺序与验证

按三批验收。第一批交付身份验证、只读工具、MCP、ctl、总开关和连接状态。第二批交付写操作、确认卡、工作区反馈和审计，并完成人工授权所需的旧 IPC 权限检查。第三批交付 Claude Code 与 Codex 接入配置。每批提交后由协调方审阅与热升级。

只读终端每次最多 2000 行。实际验证 Claude Code、Codex TUI 及共享 app-server 进程链。共享后台绕开 PTY 时归为外部客户端，在设置「已连接」说明，ohtty 启动的 Codex 继续使用支持的 `--no-daemon`。在独立 profile 中从旧安装包热升级，比较前后 PTY host PID 和 Shell PID。

### 1. 确立 IPC 身份和权限

涉及 `internal/core/ipc/{frame,ai_control,peer_identity_*}.go`、`internal/core/client/client.go`、`internal/ui/daemon/{daemon,pty_proxy,ai_control,ai_policy}.go`、`internal/core/model/model.go`。接入等价于 `identifyAI(conn net.Conn, hint ipc.AIConnect) (aiPrincipal, error)`、`authorizeAI(principal aiPrincipal, target aiTarget, call aicontrol.Call) aiDecision` 的入口。daemon 将结论绑定连接与实际目标。

- [ ] 先写 `TestAIRejectsForgedPane`、`TestAIRawIPCPrivilegeBoundary` 和 `TestAIPermissionMatrix`，分别断言伪造环境仅获外部权限、AI 对端不能切换角色或调用原始控制、每类操作只获得预期授权。添加真实对端 PID 与进程代际测试，覆盖短进程、PID 复用和断线。调试假连接通过测试注入对端信息。
- [ ] 运行 `go test ./internal/core/ipc ./internal/ui/daemon -run 'TestAI|TestPeerIdentity'`，确认新行为缺失时失败。建立角色认证、AI 请求分发及纯授权逻辑后复跑。
- [ ] 用现有窗口、notify、PTY 恢复、迁移与热升级测试验证旧 GUI 和 helper。现有直接连接的测试夹具走受信任的测试端入口，另外保留一个走真实未认证 socket 的拒绝测试。

### 2. 接入工具、终端观察与审计

涉及 `internal/core/aicontrol/{tools,types}.go`、`internal/ui/daemon/{ai_tools,ai_terminal,ai_audit,terminal,terminal_attention,inspection}.go`、`internal/core/model/{model,tabs}.go` 及工作区分屏叶子渲染。工具统一入口等价于 `callAI(ctx context.Context, caller aiPrincipal, call aicontrol.Call) (aicontrol.Result, error)`。

- [ ] 先写投影测试，断言层级、SSH 主机和目录来自实际 session。检查 Git 统计包含已暂存、未暂存、未追踪，以及远端分支输出。为开页/分屏、切换、关闭和改名写布局事务测试，覆盖终端与文件/Git 混合叶子、遗留只有终端的布局加载和 SSH 分屏继承。批准期间目标被重建、改为生产主机或被撤销授权时，旧确认不能进入提交点。
- [ ] 在终端测试中覆盖 ANSI/OSC 去除、UTF-8 与分块文字、400 行默认限制、命令前后输出区分、短命令退出 7、长命令超时后完成、断开或用户输入时唤醒。竞态测试要证明审批期间键入、3 秒后仍未提交的半行、同时发起的 AI 写入、同 ID 重建 pane 均不会导致误执行或误归因。
- [ ] 运行 `go test ./internal/ui/daemon ./internal/core/model -run 'TestAI|Test.*Split|Test.*Git'`，确认新测试出现预期失败。完成工具、命令事件、确认事务和日志后复跑。用可控时钟测试 7 天留存、启动清理、重开与并发日志查询。测试关闭总开关时阻断等待、资源通知及待决写入。

### 3. 完成 MCP 和 ctl 入口

涉及 `internal/core/aicontrol/{stdio,cli,resources}.go`、`internal/ui/app/main.go`。入口等价于 `ServeStdio(ctx context.Context, in io.Reader, out io.Writer, client Client) error` 与 `RunCLI(ctx context.Context, args []string, out, stderr io.Writer, client Client) int`。

- [ ] 先写 `TestMCPInitialize`、`TestMCPResources`、`TestMCPCancel` 和 `TestCTLToolParity`，覆盖协商版本、请求 ID、坏 JSON 后恢复、失效通知和退订、多工具并发与 IPC 挂断。确认 `ohtty ctl --json` 输出可解析，权限结果与 MCP 一致。用禁用开关的 daemon 检查工具和资源结果。
- [ ] 运行 `go test ./internal/core/aicontrol ./internal/ui/app`，确认缺少入口时失败。接入命令后复跑，并用构建出的程序以替身客户端完成一次 stdio 握手和 IPC 工具读取。

### 4. 完成设置、确认卡、工作区反馈

涉及 `internal/ui/window/{ai_control_settings,ai_control_workspace,settings_view,window,page,sidebar}.go`、`internal/core/hookconfig/{config,mcp}.go`、`internal/core/model/attention.go` 及 daemon 的投递入口。

- [ ] 先写配置文件测试，校验 Claude JSON 和 Codex TOML 原有字段、注释、布局及权限，覆盖陈旧预览、写前备份、事务回滚、查看、移除、同名冲突和首次建文件。设置展示测试覆盖授权名单、撤销和审计结果。
- [ ] 先写窗口测试，断言普通跨会话卡片有三种决定，生产 SSH 与关闭卡片隐藏会话授权，卡片位于右下且不遮挡主要交互。覆盖前往终端、同 pane 多张待决卡不相互撤回、通知一次、亮暗配色和 10 秒淡出。
- [ ] 运行 `go test ./internal/ui/window ./internal/core/hookconfig ./internal/ui/daemon -run 'TestAI|TestMCP|Test.*Delivery'`，确认新界面断言的预期失败。接入 UI 和配置事务后复跑，并产出亮暗主题的设置和工作区截图，对照设计稿的分区、边框、角标和卡片状态检查。

### 5. 真实工作流验收并交付

涉及 `e2e/ai_control_darwin_test.go` 及同 feature 的独立 MCP 客户端夹具。截图与原始运行记录按测试输出目录保存，提交公共仓库时使用相对路径。

- [ ] 隔离 HOME 和 `--data-dir`，构建并启动测试实例。分别用 Claude Code 和 Codex 从 ohtty pane 安装 MCP、调用 `list_sessions`、开分屏、运行短命令验证退出码和输出，再执行 `wait_for`。用受控第二会话实际点「拒绝」、允许一次、本会话总是允许并撤销。外部客户端验证读成功和写失败，再从窗口授权并撤销。生产 SSH 用测试机同时验证命令和按键每次确认，另验一次关闭确认。只有无法在隔离环境内取得真实客户端登录态时，用逐行 stdio 替身覆盖该客户端场景，记录实际采用的路径。
- [ ] 使用隔离 HOME 执行 `go test ./...` 和 `go test -race ./...`，运行 `TANGO_E2E=1 go test ./e2e -run TestAIControl`。为 `darwin/arm64`、`linux/amd64`、`windows/amd64` 各运行 `GOOS=<os> GOARCH=<arch> CGO_ENABLED=0 go vet ./...`，确认所有新增与修改的 Go 文件通过 `gofmt -l`，另跑 `git diff --check`。
- [ ] 核对所有列出的工具、资源、权限、接入按钮、提醒与两种主题。按仓库作者要求提交，输出提交、验收结果及截图位置，由协调方合并和热升级。
