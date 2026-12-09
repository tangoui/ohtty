# ohtty 第一期实施计划

> 本任务按审查通过后的顺序在当前会话执行，逐项采用 TDD 及小提交。使用 `superpowers:executing-plans` 跟踪下方清单。

**目标**　通过 macOS 上的 ohtty 窗口创建、拆分和重新接入本机终端。关闭窗口后后台继续持有会话，后台重启后恢复布局并允许重启已中断的命令。

**架构**　Tango 主应用显示窗体，嵌入的 `daemon.app` 独占会话、布局、PTY 和 VT 状态。每个窗口有独立 IPC 连接和视图状态，多个终端共用该连接。磁盘只保存元数据。

**依据**　原任务 `（内部设计资料，未公开）`，总体设计 `（内部设计资料，未公开）` §7.1、7.2、7.3 终端部分、7.6、8.1、9、12。两张已确认设计图位于 `（内部设计资料，未公开）` 和 `（内部设计资料，未公开）`。

## 设计细化

### 进程、窗口与菜单

- Go 1.27，Tango 自绘 `ui` 模板，根目录 `main.go`，应用名 `ohtty`，ID `com.ohtty.desktop`，模块 `github.com/tangoui/ohtty`，本地依赖 `本地 Tango 检出`。审查时 Tango `main` 为 `52c2aa3d`。
- 同一可执行文件按显式 `daemon` 参数或 macOS helper 路径识别后台角色，默认进入窗口角色。`tan.json` 声明 `macos.helperApps` 的 `daemon`，显示名 `ohtty`。后台从启动即为 accessory，生产 bundle 的 `LSUIElement=true`；主应用先尝试连接，确认后台尚未启动时才 `appctl.LaunchHelper("daemon", "daemon", …)`。后台用 `appctl.LaunchMain` 传入会话 ID 或打开窗体请求。Linux 和 Windows 由同一 API 再起带参数的可执行文件。macOS 开发自动化使用临时 bundle，或用显式测试二进制启动隔离后台。
- `sys/single` 分别以 `com.ohtty.desktop.window` 和 `com.ohtty.desktop.daemon` 占位。主角色进程容纳多个 `Surface`，`⌘⇧N` 或转发 `--new-window` 创建新窗，菜单栏会话选择复用最后活跃窗口或在冷启动时创建首窗。转发始终由首进程处理，窗口连接各自关闭。最后一窗关闭以及 `⌘Q` 只退出主应用。进程启动后退出的错误与后台正在启动使用不同状态提示。
- `sys/tray` 提供会话列表、打开窗口、登录时启动开关、设置占位和「彻底退出（结束所有会话）」。最后一项使用系统确认框，默认按钮为「取消」。确认后停止接收修改，保存中断状态，关闭全部 PTY，等待或终止仍在运行的启动进程，再退出服务。登录自启动用 `sys/autostart` 指向已安装 helper 的 `Contents/MacOS/daemon`，设置可关闭。隔离测试以独立目录及标识验证登记和撤销。

### 本机 IPC

- Unix 默认 `~/.ohtty/d.sock`，父目录仅用户可读写执行（`0700`），socket 权限 `0600`。打开前检查目录归属、权限及链接，只有持有 daemon 单实例且确认旧 socket 无监听后才清理旧端点。Windows 用 `go-winio` 创建 `\\.\pipe\ohtty-<用户 SID>-<配置目录摘要>`，DACL 只授予当前 SID，命名管道拒绝远程连接。测试使用独立数据根与单实例键。IPC 只绑定本机。
- 帧头使用 `uint32` 大端长度，随后是 `uint8 kind`、`uint64 correlationID`、`uint64 streamID`、`uint64 sequence` 和数据。握手、控制、模型事件和流起始元数据用 JSON，`ReplayChunk`、`Output`、`Input` 保留原始字节。单帧上限 1 MiB，握手上限 4 KiB，5 秒握手时限。每个连接一个读泵和一个写泵。请求用 correlation ID 对应结果，终端流用 stream ID 区分，连接结束清理 pending requests 和流。慢观察者的待发增量累计超过 4 MiB 时关闭该连接，窗口重连后重新取状态。
- 首帧 `Hello` 提供协议版本区间与能力集，服务端回复交集中的最高版本与共同能力。第一期协议版本 `1`，可选能力 `vt-replay-v1`。协议无重叠时报告明确的版本错误并保留旧后台和会话，VT 能力无交集、服务端无法编码或客户端拒绝重放时，客户端重新 attach 为 `live-only`，从空白网格接收后续增量。后台每次启动生成实例 ID。模型事件带单调 `sequence`，会话计划中的持久化事件确认留给提醒阶段。
- 控制请求为 `list`、`create`、`split`、`resizeSplit`、`closePane`、`restartPane`、`attach`、`detach`、`focus`、`viewport` 和设置读写。窗口重连获取全量元数据及当前流，滞后的持久变更用 model revision 拒绝后刷新。重连退避从 100 ms 增到 2 s，退出时可取消。收到明确的失败结果后才允许再次提交修改，连接中断后先刷新服务端状态。

### PTY、重放与尺寸

- 每个运行中的 pane 持有 `sys/pty.PTY` 和独立 `vt.Terminal`，内存保留最近 2,000 行。启动尺寸 80×24，窗口格子上限 400×200。后台 VT 独自回答终端查询，通过与键盘输入共用的有界写队列发送回复。各窗口的 VT 用于显示、输入编码、选择与搜索，避免多个观察者重复回应程序查询。OSC 52 保持默认禁用。
- 终端输出读取、VT 写入、分配流序号及广播在同一终端临界区。attach 在该临界区取得窗口尺寸与切点，调用 `vt.Terminal.AppendState` 并先登记订阅者的首个增量序号，再交由连接写泵分块发送。先发送 `AttachStart`（尺寸、切点、所选恢复方式），接着是不超过 64 KiB 的前导块，最后发送 `ReplayEnd`，再按序发送切点之后的 `Output` 和 `GridResize`。前导占用独立缓冲，后续输出使用有界队列。窗口对每条流校验序号，缺帧或前导截断就关闭流并重接。可先用最近 500 行重试编码，再退回空网格。
- 一个 pane 同时只由最后获得实际分屏焦点或发送用户输入的窗口控制尺寸。每个窗口先提交自己的 `viewport`，焦点/输入再取得尺寸控制权。尺寸变更在 PTY 与 daemon VT 更新后按流序号通知所有观察者。非控制窗口的视口裁剪统一网格，不会改变它；控制窗口断开时从仍有订阅的窗口里按最近活动回选。Tango 窗口和窗内焦点都要作为焦点事件的来源，背景布局刷新只上报视口。协议 attach 快照与下一次 resize 使用相同顺序，避免全屏程序在不同尺寸解析同一组转义序列。
- **Tango 依赖。** `ui/terminal/conn.go` 的 `New` 内部创建 `vt.New`，`Conn.Read` 只能返回字节，`Start` / `Resize` 会按本地视口改变 VT 网格。`vt.NewReplayTarget` 要求以同一网格尺寸接收受信任前导，失败后丢弃目标。因此现有公开 API 无法把前导安全接入标准终端控件，也无法将有序的网格变更与输出一同交给其读循环。建议由协调者另派 Tango 任务，提供可选的有序读取接口或等效公开能力。建议接口 `ReadUpdate(dst []byte) (n int, update terminal.Update, err error)` 处理普通输出、流开始、重放数据、重放结束和权威尺寸，`Conn.Resize` 继续上报本地视口。Tango 在自己的 VT 锁下用现有回调构建 `NewReplayTarget`，支持禁止显示端自动回复，接入失败交还错误，并提供网格裁剪和刷新。普通 `Conn` 行为维持原样。完成 Tango 接口后按其实际签名更新客户端代码。该依赖影响窗口侧的接入，服务端及会话、IPC 和持久化测试可先走 headless `vt.NewReplayTarget`。

### 模型与重启

- `model.State` 含 `SchemaVersion`、`Revision`、`Settings` 和 `Sessions`。`Session` 含稳定 ID、名称、`HostID`（`local`）、绝对目录、布局根、pane 列表。`Node` 叶存 `PaneID`，内部节点存稳定 `ID`、左右/上下方向、首格比例及两个子节点。`Pane` 保存 ID、命令配置、状态、最后命令显示文本和退出码。会话状态由 pane 状态归并。布局约束为唯一 ID、叶与 pane 一一对应、比例 `[0.1, 0.9]`；新切分默认 `0.5`，关闭后用兄弟节点收缩父节点，关闭最后一格时删除该会话。最大化与选中的 pane 按窗口保存，恢复最大化时继续显示原树。
- 命令选择为登录 shell、直接启动 `claude`、直接启动 `codex` 或在所选目录由用户 shell 执行自定义命令。空白自定义输入、缺失目录、找不到可执行文件都显示可重试错误；新 pane 创建失败不留下空树节点。窗口显示最后一次由应用启动的命令。启动 `claude` / `codex` 使用后台继承的 PATH 和登录 shell 解析的用户 PATH，保留 Finder 启动与终端启动的一致性。
- `store` 用有版本的 JSON 文件保存目录、树、命令、状态和设置，写用户目录同级临时文件（`0600`），完整写入与 `Sync` 后原子替换，再同步父目录（平台支持时）。Daemon 串行提交模型修改，持久化成功后才发布新 revision，失败则保留原模型并回收新建 PTY。显式关闭和后台重启使用同一元数据。启动时一次性把原 `running` pane 改为 `interrupted`，恢复完整布局并显示最后命令。在原目录重新启动时沿用 pane ID，建立新流。模型解析或版本校验失败时保留原文件并展示错误。滚动历史只存在后台内存。

### 交互和外观

- 左侧按设计图放会话搜索、顶部「需要处理」、当前「本机」分组与底部「新建会话」。右侧顶栏显示会话名、目录、终端/文件/Git 页签与分屏操作。文件/Git 页签显示禁用状态。格子有命令/进程状态标题栏，聚焦格用主题主色描边。状态栏显示分屏数和后台状态（连接中、运行中、重连中、版本不兼容）。新建弹层提供可编辑目录、系统目录选择器、命令类型及仅在选择自定义时显示的输入框。
- 用 `ui.Splitter` 和稳定节点 ID 递归构建分屏，拖动实时预览，结束时一次写入比例。窗体按 theme 的默认浅色/深色，跟随系统或由测试强制主题。沿用设计图的构图和 Tango 默认组件令牌。关闭格、最大化/还原及重启均提供可点击、可定位的操作。
- `⌘N` 新建会话，`⌘⇧N` 新窗，`⌘K` 查找会话，`⌘D` 左右分，`⌘⇧D` 上下分，`⌘1`–`⌘9` 按叶序聚焦，`⌘⌥←/→` 循环切换，`⌘⇧Enter` 最大化/还原。格内保留 Tango 终端的选择、搜索、粘贴、链接、Kitty 键盘与普通编辑键。Linux 与 Windows 的快捷键映射和交互安排在第 5 期验收。
- 第一期范围是本地 PTY、会话、终端及菜单基础。提醒、文件/Git、SSH、历史落盘、跨平台实机分别按原任务阶段安排。

## 实施与测试

每个步骤的测试先运行一次确认红灯，再实施、定向跑绿并小提交。Go 命令在 `GOWORK=off` 下运行应用模块。用仓库内临时 Go workspace 将 `本地 Tango 检出` 和 `本地 Tango 检出 的 cmd/tan` 一同设为主模块，构建本地 `tan` 后清理临时目录。提交身份为 `tango <903300326@qq.com>`，只在 `main` 本地提交。

### 1. 项目骨架、会话模型和磁盘保存

- [ ] 用本地 `tan init -yes -local 本地 Tango 检出 -name ohtty -id com.ohtty.desktop -module github.com/tangoui/ohtty -mobile=false -template ui` 生成骨架。`tan init` 要求空目标，计划提交已占用根目录，因此在仓库内临时空目录生成，再把骨架移到根目录；核对模块路径和本地 replace 后移除临时目录。用 `-template ui` 对应当前 CLI 的参数解析。
- [ ] 在 `internal/core/model/model_test.go` 添加 `TestSplitClosePreservesOrder`，断言左右与上下切分后的叶序，收缩兄弟、关闭末格、非法 ratio 与陈旧 revision。`internal/core/store/store_test.go` 的 `TestSaveLoadInterrupted` 断言完整树和命令恢复、运行状态变为中断、退出状态保持。`TestInvalidStoreIsPreserved` 和 `TestSaveFailureKeepsOldState` 校验错误数据及写入失败。
- [ ] 运行 `go test ./internal/core/model ./internal/core/store` 验证失败。实现 `(*model.State).Validate() error`，以及 `*model.Session` 上的 `Split(targetID string, branchID string, direction Direction, pane Pane) error`、`ClosePane(paneID string) (empty bool, err error)`、`ResizeSplit(nodeID string, ratio float64) error`。持久化用 `store.Open(path string) (*Store, error)`、`Load() (model.State, error)`、`Save(model.State) error`。通过测试后提交。

### 2. 本机传输和协议 v1

- [ ] 在 `internal/core/ipc` 测试 `TestFrameRoundTripAndLimits`、`TestNegotiateVersionAndReplay`、`TestMultiplexRepliesAndStreams`、`TestSlowStreamAndCancellation` 和 `TestUnixEndpointOwnership`。断言非 UTF-8 bytes 原样传输，短读写与大帧报错，无版本交集明确失败，无 VT 交集选 live-only，乱序响应按 ID 分发，关连接会唤醒等待者。Unix 断言目录和 socket 权限，并覆盖活跃 socket、符号链接与陈旧端点。
- [ ] 运行 `go test ./internal/core/ipc` 验证失败。实现 `ReadFrame(io.Reader, uint32) (Frame, error)`、`WriteFrame(io.Writer, Frame) error`、`Negotiate(Hello, Hello) (Welcome, error)`、`Listen(Profile) (net.Listener, error)`、`Dial(context.Context, Profile) (net.Conn, error)` 与 writer/read pump。`Profile` 持有数据根和角色单实例作用域。通过测试并在 Windows 目标上 vet 后提交。

### 3. Daemon 终端与端到端重接

- [ ] 在 `internal/ui/daemon` 添加 `TestReconnectRestoresPTY`、`TestReplayCutAndResizeOrdering`、`TestLiveOnlyFallback`、`TestTerminalReplyWithoutWindow`、`TestViewportOwner`、`TestRestartRestoresInterrupted`、`TestCreateRollsBackPTYOnSaveError`。用真实 PTY 或同步假 PTY 区分 IPC/模型结果与调度偶然性。真实集成在同一个 daemon 上创建终端、输出多行和带样式文本、断开后继续输出、重连并逐格比对 daemon 与 client VT 的状态，再写入验证进程持续运行。另测 CJK/UTF-8 分块、备用屏和重放期间退出，双窗不同尺寸、非焦点 resize 被忽略和焦点转移。
- [ ] 运行 `go test ./internal/ui/daemon` 验证失败。实现 `daemon.Open(store *store.Store, start func(pty.Options) (Process, error)) (*Daemon, error)`、`Serve(net.Listener) error`、`Shutdown(context.Context) error`。`Process` 提供 `io.ReadWriteCloser`、`Resize(int, int, int, int) error`、`Wait() (int, error)`、`Signal(os.Signal) error`。`internal/ui/daemon/terminal.go` 实现 PTY 所有权、队列、重放订阅及重启。`internal/core/client` 提供 `Dial(context.Context, ipc.Profile) (*Client, error)`、`Call(ctx context.Context, op string, request, result any) error`、`Attach(ctx context.Context, paneID string, liveOnly bool) (*Stream, error)` 和关闭客户端。会话模型分支使用串行事务，终端切点使用按终端的锁。运行 `go test -race ./internal/...` 后提交。

### 4. 应用角色、tray 和多窗口生命周期

- [ ] `main_test.go` 覆盖 `TestParseLaunchRole`、`TestRouteWindowRequest`、`TestTrayQuitRequiresConfirmation` 和 `TestLoginItemTargetsHelper`。断言 helper 冷启动和主角色参数解析，托盘菜单带会话 ID，取消确认时 daemon 与会话继续运行。
- [ ] 实现根包角色分流、`tan.json` helper 项和登录设置，按 `sys/single` 的 `NoFocus` 设置自己路由窗口，`tango.App` 的 `QuitOnLastClose` 按角色选择。tray 用 `sys/tray` 构建动态图标菜单，`sys/dialog` 确认后调用 `Shutdown`。窗口进程连接失败时提供状态文本和重连入口。通过 `go test ./...` 后提交。

### 5. 自绘主界面与标准终端接入

- [ ] 用 `internal/ui/window` 的测试覆盖稳定 widget ID、分屏比例提交、最大化保留树、会话切换后焦点、最后一格关闭到空态、选择目录和四种命令。另测 `terminal.Conn` 关闭能够解除阻塞的读写，多路订阅统计回到零。带开发标签的 Tango 自动化验证实际控件行为。
- [ ] 实现 `internal/ui/window/{window,sidebar,panes,create}.go` 和 `internal/core/client/terminal.go`。每个窗口有自己的客户端及只影响显示的 UI 状态，终端用 Tango `ui/terminal.View`。按审查确认的 Tango 接口接入重放及权威尺寸，建立拒绝前导后 live-only 重新接入路径。会话列表刷新及 RPC 在窗口事件循环外执行，再通过 `App.Post` 更新视图。通过 `go test ./...` 后提交。

### 6. macOS 验收、跨平台构建和报告

- [ ] 使用 `TANGO_E2E=1 TANGO_LAUNCH_BACKGROUND=1` 驱动可控目录输入、新建、左右及上下切分、拖动分隔、关闭、最大化还原、键盘焦点切换、切换会话、第二窗口和关闭最后一窗后重新接上运行中的命令。采集浅色和深色截图。系统菜单栏通过后台可访问性验证会话选择、打开窗口和确认操作的取消/接受；需要前台权限时通过 Orca `ask` 等协调者安排。
- [ ] 用本地 `tan build -C 仓库根目录 -o <临时目录>` 构建 `.app`，执行 `codesign --verify --deep --strict <app>`，用 `plutil` 检查 helper 显示名与 `LSUIElement`，用运行进程的 `NSRunningApplication.activationPolicy` 和 Dock 树采样记录无 Dock 图标。单独验证生产包的关闭窗口、打开窗口和退出链路。使用临时安装副本、数据根、运行标识和登录项，并清理本次运行的进程、登录项和安装副本。
- [ ] 运行 `go vet ./...`、`GOOS=linux go vet ./...`、`GOOS=windows go vet ./...`、`GOOS=linux go build ./...`、`GOOS=windows go build ./...`、`go test ./...`、`go test -race ./internal/...`，确认 `gofmt -l` 无输出。用实际失败命令和日志记录跨平台限制。
- [ ] 对照 Otty 的真实输入到画面、帧时间属于前台验收，先用 Orca `ask` 申请时段。若时段未安排，在报告交接测量环境、输入脚本、样本数、分位数及现有测量边界。`docs/reports/2026-11-30-phase1.md` 记录提交、范围、命令与结果、截图本地路径、清理及后续项。仓库外路径用代码格式纯文本。最后核对提交身份、当前分支、工作树和远端列表，登记 agent-progress，并通过 Orca `worker_done` 回报。

## 重点复核

| 容易在实际使用中遇到的情况 | 验证位置 |
| --- | --- |
| PTY 持续输出或正好调整尺寸时接入 | `TestReplayCutAndResizeOrdering` |
| 一个窗口停读时其他窗口继续收数据 | `TestSlowStreamAndCancellation` |
| 观察窗口较小，直到实际聚焦才取得 PTY 尺寸 | `TestViewportOwner` 和真实双窗验收 |
| 文件替换失败或损坏后启动，旧数据仍可找回 | `TestSaveFailureKeepsOldState` 和 `TestInvalidStoreIsPreserved` |
| 关闭窗口、取消彻底退出、后台重启是三个不同的恢复结果 | `TestReconnectRestoresPTY`、`TestTrayQuitRequiresConfirmation` 和 `TestRestartRestoresInterrupted` |
