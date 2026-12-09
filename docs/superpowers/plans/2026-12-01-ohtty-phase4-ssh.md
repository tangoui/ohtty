# ohtty 第 4 期 SSH 实施计划

**目标**是在同一会话中打开可分屏的 SSH 终端、SFTP 文件和远程 Git 标签，提供主机管理、认证诊断、上传下载和端口转发。

**架构**沿用 T21 标签模型和 T22 本机宿主。宿主持有 SSH 连接及远程终端通道，daemon 管理会话、订阅和设置。SSH、SFTP、Git 共享主机配置、连接诊断和身份校验，分屏各自拥有 shell 通道，关闭单个标签时按资源归属回收。

**实现依赖**为 Go、已发布的 Tango、MinCode OSS 的 SSH 和 SFTP 实现及其 Go 依赖。

需求与验收以 T18 任务及其标签页更新为准。界面沿用 SSH 界面稿已认可的后六部分，并在当前 ohtty 标签条中承载连接状态。

## 三种断开情形

| 情形 | 对用户呈现的行为 | 验收依据 |
| --- | --- | --- |
| 关闭窗口或更换本机 daemon | 窗口再次连接后接回仍运行的宿主，保留滚动历史和远程终端 | 宿主 PID、远程 Shell PID 与命令标记保持一致 |
| 网络短时中断，原 SSH 通道仍存活 | 标签进入「重连中」，恢复后继续原通道 | 恢复前后远程 Shell PID 一致，持续输出标记继续递增 |
| SSH 通道关闭或宽限期到期 | 有可用连接时打开新 Shell 并插入断线分隔线，无法连接时保留历史并标为「已中断」 | 新旧 Shell PID 可区分，原布局和历史仍在，旧输入不会被自动重放 |

MinCode OSS 的 `backend/terminal/ssh_grace.go` 会尝试在现存传输上新建 session，失败后再重拨。重新建立 SSH 通道无法保证原远程进程继续运行。第 4 期的断网测试会分别验证原通道存活和传输关闭两条路径。持久远程会话能力留作协议扩展，现阶段的 daemon 热更连续性由本机宿主提供。 [ohtty 宿主入口](../../../internal/ui/daemon/pty_host.go)

## 交付约束

- 固定 MinCode OSS 本地参考提交 `5c6d22b2c406`。导入前核对可公开的来源、版权和许可头，记录文件清单与改动，并按需要更新归属声明。复用范围涵盖 `sshauth/`、`sshmanager/`、终端 SSH 与端口转发、SFTP 浏览及传输。存储用 ohtty 的 JSON model/store，凭据用系统凭据库。
- 迁移覆盖现有本地终端、文件、Git 和 T22 宿主。第 4 期使用发布版 Tango，按任务约定在 ohtty 本地 `main` 提交，作者 `tango`，仓库改动与报告采用可公开的测试数据。
- Podman 验收只连接隔离的本机 sshd。测试数据、临时凭据、known_hosts 和应用 profile 单独创建。

## 分步实施

### 1. 主机配置、来源导入与凭据

代码落位为 `internal/core/model/ssh.go`、`internal/core/ssh/config/`、`internal/core/ssh/credentials/`、`internal/core/ipc/control.go` 及既有 `internal/core/store/`。新增 `HostProfile` 持久化主机 ID、配置和凭据引用，保留用户已有项目分组。标签用 `HostID` 关联连接配置，存储按版本兼容旧数据。窗口调用主机列表、导入预览、保存和删除接口，凭据查询接口只返回可用状态。

- [ ] 先补 `TestImportOpenSSHConfig`、`TestSSHHostStateRoundTrip`、`TestCredentialStoreFailure`。覆盖递归 Include、重复别名、主机编辑保存失败和旧会话文件迁移。
- [ ] 复用 `sshmanager/manager.go` 的配置解析和 Include 行为。四页主机表单对应连接、认证、网络和端口转发。macOS 用 Keychain，测试用可替换凭据库。其他平台按系统能力提供凭据存取或本次连接输入。
- [ ] 用测试断言 JSON、诊断、历史快照和普通状态订阅里均不出现密码、密钥口令、TOTP 种子和 MFA 答案。
- [ ] 运行 `go test ./internal/core/model ./internal/core/store ./internal/core/ipc ./internal/core/ssh/...`，提交主机与凭据基础。

### 2. 连接、身份确认与诊断

代码落位为 `internal/core/ssh/auth/`、`internal/core/ssh/transport/`、`internal/ui/daemon/ssh_connect.go` 和 `internal/ui/window/ssh_connect.go`。连接接口接收主机 ID 和取消上下文，发布目标或跳板、阶段、结果和可执行的诊断按钮。指纹确认与 MFA 应答各有一次性请求 ID，关闭分屏或连接超时即取消。

- [ ] 先补 `TestKnownHostFirstUseAndChangedKey`、`TestSSHKeyboardInteractiveTimeout`、`TestSSHJumpSOCKSAndCompatibilityRetry`。覆盖首次批准、拒绝、指纹变更、跳板与目标独立校验、提示取消、超时及新旧算法设置。
- [ ] 复用 MinCode OSS 的算法策略、私钥、多种认证方法、known_hosts、SOCKS5、跳板、保活和诊断实现。首次指纹在分屏内确认并写入所选 known_hosts，变更时阻断并定位到已知主机设置。旧算法兼容由用户对指定主机启用并重试。
- [ ] 设置页提供「主机」「已知主机」「密钥与凭据」，四页抽屉支持编辑及导入预览。用屏幕阅读器可定位挑战标签、取消按钮和失败阶段。
- [ ] 运行 SSH 包单测及 Podman 连接集成，提交认证与诊断。

### 3. SSH 标签、分屏和 T22 宿主接回

改动集中在 `internal/core/model/tabs.go`、`internal/core/model/model.go`、`internal/ui/daemon/pty_host.go`、`internal/ui/daemon/pty_proxy.go`、`internal/ui/daemon/recovery.go` 和工作区标签、命令面板。增加 `SSHTab` 和 `SFTPTab`，`SSHTab` 支持分屏树、焦点与快捷键，`SFTPTab` 保存远程目录与主机引用。远程目录采用 POSIX 语义。

- [ ] 先补 `TestSSHHostSurvivesDaemonRestart`、`TestSSHGraceRetainsOriginalChannel`、`TestSSHReconnectStartsNewShellAfterTransportLoss` 和标签迁移测试。用远程 PID、计数输出和 shell 通道身份区分三种结果。
- [ ] 为现有宿主接入 SSH 终端进程适配器，沿用 VT 输出、尺寸变更和回放接口。新增握手能力保持旧本机宿主接回。凭据由宿主按引用取得，交互应答通过已认证的本机 IPC 交给该次连接。连接项显示服务器图标、主机名、目录和连接状态，后续远端持久会话预留能力位。
- [ ] 标签下拉菜单、命令面板提供「连接 SSH 主机」「打开远程文件」。新建会话菜单提供「在主机上新建」。连接、拆分、关闭、重连走同一套标签生命周期。恢复后将待展示的提醒按事件标识去重。
- [ ] 短时断网、一端主动关掉 SSH 传输以及更换本机 daemon 各运行一次独立集成任务，提交 SSH 会话核心。

### 4. SFTP、远程 Git 和端口转发

新增 `internal/core/ssh/files/`、`internal/core/ssh/git/`、`internal/core/ssh/forward/`，窗口扩展文件检查页、Git 页和标签侧的端口转发面板。传输队列记录方向、源与目标、进度、结果和取消句柄。

- [ ] 先补 `TestSFTPTransferCancelAndRetry`、`TestSSHGitReadOnlyRequests`、`TestSSHForwardStates`。覆盖断线重试、取消时目标完整性、路径中的空格和换行、仓库外路径及链接、端口占用和关闭后资源回收。
- [ ] 复用 SFTP 列表、限量预览和传输。支持原目录或选择文件下载、本地文件上传、失败重试及取消。写入临时目标，完成后提交，取消或断开时清理自己的临时文件。远程文件操作范围为浏览、预览和传输。
- [ ] 从 SSH 或 SFTP 当前目录打开远程 Git 标签，同一主机同一仓库复用标签。沿用现有 Git 状态、日志与差异请求。执行端使用固定的只读子命令和参数，校验路径并关闭仓库配置触发的外部执行。连接和数据错误在页面内提示。
- [ ] 复用本地、远程和动态端口转发及错误分类。面板可暂停和启用规则，区分本次连接的规则与保存到主机的规则。监听地址默认 loopback，用户显式配置后才绑定其他地址。
- [ ] 运行文件、Git、转发单测和隔离 sshd 集成，提交这些标签功能。

### 5. 验收和交付

- [ ] Podman 建密码、密钥和 keyboard-interactive 测试主机及一台跳板。覆盖主机导入、指纹、MFA、分屏、网络恢复、新旧远程 PID、上传下载、只读 Git 和端口转发。
- [ ] 后台 GUI 获取浅深色截图，覆盖连接失败、信任和 MFA、SSH 分屏、SFTP 队列、转发与设置。对现有本地标签、历史隐私和宿主热接回做回归。
- [ ] 通过 `gofmt`、`GOWORK=off go test ./...`、`go test -race ./...`、`go vet ./...` 和 Linux、Windows 交叉 vet。记录实际平台覆盖、MinCode OSS 代码来源、断线行为和测试证据，写入 `docs/reports/2026-12-01-phase4-ssh.md`。

## 本轮评审重点

- T22 的宿主继续持有仍存活的 SSH 通道，保证本机后台换版时的连续性。远端恢复能力按上表的 PID 证据验收。
- 先交付可独立验收的连接和终端，再接文件、Git 和转发。认证、信任和生命周期有共同入口，减少终端与 SFTP 使用不同规则的情况。
- 评审通过后进入实现。本次交付为实施计划。
