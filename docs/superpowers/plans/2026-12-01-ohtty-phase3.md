# ohtty 第三期实施计划

> 按 Orca 审查结果在当前会话执行。每组先跑预期失败的测试，实现后复跑，再提交。

**目标**　在每个会话内浏览文件、工作区和暂存区改动、提交历史及单文件 diff，切回终端时保留进程与画面。

**架构**　daemon 根据会话和分屏标识解析目录并执行只读检查。文件和 Git 使用协商后的 IPC 数据结构，供未来 SSH daemon 复用。Tango 窗口异步载入数据，文件和 Git 页签共享现有会话布局。

**环境**　ohtty 本地 `main` 基线 `8c26ca5`，Go 1.27，已发布 Tango `v0.4.1-0.20261130141900-f1794d35d1be`。设计依据为内部总体设计 §7.3 与 Git 视图稿 `agent-term-git-tray-a1.html`。提交作者为 tango，提交消息无尾注。交付本地提交、忽略目录里的隔离验收截图和第三期报告。联调工作区如有需要放在仓库外。

## 1. IPC 和目录权限

- [ ] 在 `internal/core/ipc/inspection_test.go` 增加能力交集、旧连接兼容、请求和结果编解码、分块传输、缺帧及超限测试。用 `go test ./internal/core/ipc ./internal/core/client ./internal/ui/daemon` 记录红测。
- [ ] 在 `internal/core/ipc/inspection.go` 定义 `FilesV1`、`GitV1` 和数据结构。新增操作 `listDir`、`readFile`、`gitStatus`、`gitDiff`、`gitLog`、`gitCommitFiles`，在 daemon 按协商位和固定枚举校验。请求只携带 session ID、可选的 pane ID、根目录模式、相对路径、提交 ID 或差异种类。响应带有效根标识、类型化结果和可显示的错误状态。路径作为无损字节传输并在 UI 转为显示名，以支持含换行及非 UTF-8 字节的 Git 文件名。
- [ ] 在 `internal/core/ipc` 和 `internal/core/client/inspection.go` 复用现有请求 ID，给较大检查结果发送有序分块和最终响应。单块最多 256 KiB，总结果最多 8 MiB，继续使用已有帧上限。客户端验证序列和累计长度，取消后丢弃余下块。窗口以专用连接请求检查数据，PTY 输入及布局 RPC 仍走现有连接。daemon 对检查并发和耗时设上限，释放状态锁后执行 I/O。
- [ ] 在 `internal/ui/daemon/inspection.go` 由 daemon 状态取会话目录。文件页可跟随聚焦分屏最近一次本机 OSC 7 目录，包括会话目录之外的可用目录。远端主机或不可打开的目录回退到会话目录并显示原因。显式选择会话目录时始终以会话目录为根。Git 使用会话目录，处于仓库子目录时将文件范围约束在该子目录内。用 `os.Root` 保住所选根的目录边界，拒绝绝对路径、盘符、原始 `..`（包含最终归一化仍在根内的输入）、NUL、跨会话分屏和逃逸链接。路径校验和打开均覆盖测试。
- [ ] 复跑协议、客户端及 daemon 测试并提交。

## 2. 文件读取

- [ ] 在 `internal/ui/daemon/files_test.go` 测目录排序、深层及关闭的目录、隐藏 `.git`、忽略开关、恰好 2 MiB、超限带多字节字符、NUL 和无效 UTF-8、图片和非普通文件。用 `go test ./internal/ui/daemon -run 'Test(File|ListDir)'` 记录红测。
- [ ] 在 `internal/ui/daemon/files.go` 实现单层列目录，目录优先并排序。默认隐藏 `.git`，忽略开关用批量 `git check-ignore`，保留已跟踪路径及普通非仓库目录。读取只接受普通文件。保留最初 2 MiB 且在 UTF-8 边界截断，返回总大小、类型、二进制标志和截断标志。支持 Tango 可显示的栅格图片，在解码前检查像素上限。无法预览的文件显示类型和大小。目录及预览超限返回可见提示。
- [ ] 复跑测试并提交。

## 3. Git 只读服务

- [ ] 在 `internal/ui/daemon/git_test.go` 用固定 porcelain v2 -z 样本及临时仓库测普通与重命名记录、未跟踪、未合并、子模块、无提交、干净、分离 HEAD、上游计数和非仓库。验证暂存区与工作区修改能同时展示，角标按路径去重。覆盖根提交、删除、合并提交首父提交、空 diff、字面路径及从工作树删除的路径。用 `go test ./internal/ui/daemon -run 'TestGit'` 记录红测。
- [ ] 在 `internal/ui/daemon/git.go` 集中构造只读 argv，固定 Git 子命令和选项，路径使用字面模式和 `--`，提交 ID 只接受完整十六进制对象 ID。禁用可选锁、pager、外部 diff、textconv、fsmonitor、凭据提示、网络协议和延迟抓取。过滤继承的 Git 环境，处理仓库配置中能启动外部进程的转换器和子模块探测。限制命令时长、标准输出和错误输出。测试前后 index 原始字节不变，配置了外部进程的 fixture 不触发该进程。非仓库或找不到 Git 时返回可区分的状态。
- [ ] 用 `status --porcelain=v2 -z --branch` 解析 X/Y 状态、改名前名称、冲突、子模块和上游。提交列表默认读取最近 30 条，最多 100 条，使用 NUL 字段和提交完整 ID。提交文件列表读取首父提交差异，根提交以空树为基线。Git 差异在 daemon 读取，返回带行号范围的统一 patch 和有界的前后文本。工作树文件通过根权限读取。未跟踪文本将空内容与全量文件对比，超出输出预算时显示已截断。二进制、纯模式变化和子模块保留状态及摘要。
- [ ] 复跑测试并提交。

## 4. 刷新与会话界面

- [ ] 在 `internal/ui/daemon/inspection_test.go` 测短命令和 Agent 完成在通知关闭或有阈值时仍触发刷新，覆盖其他会话和重复钩子。在 `internal/ui/window/inspection_test.go` 测短时间合并刷新、会话切换时丢弃迟到响应、旧 daemon 禁用页签和还原上次选中项。用 `go test ./internal/ui/daemon ./internal/ui/window` 记录红测。
- [ ] 在 `internal/ui/daemon/terminal_attention.go` 和 `hooks.go` 将实际命令结束与已接受的一轮结束递增为每会话刷新版本，经 GitV1 快照推送。窗口只对当前会话做合并刷新，在切换或手动刷新时即时取数。会话处于终端或文件页时仍更新当前会话 Git 角标，Git 页可刷新当前 diff。后台请求按会话、根、操作和选中项校验返回，过时结果丢弃。
- [ ] 在 `internal/ui/window/page.go` 启用「终端 / 文件 / Git」，沿用左侧会话树与顶部会话标签。每会话记住页签、文件根模式和选中路径、Git 选中类别、提交及路径，并保存到现有窗口配置。切换时保持终端对象和 IPC 流继续接收输出，离开终端清理输入焦点，回来恢复终端控件焦点。替换窗口侧 Git 分支元数据读取为 daemon 数据。
- [ ] 在 `internal/ui/window/files.go` 使用 Tango `ui.Tree` 惰性载入和可视行窗口，右边使用按扩展名识别语法的 Tango 只读编辑器或 `ui.Image`。提供切换根目录、是否遵守 .gitignore 和刷新，显示空、加载、不可读、二进制及截断状态。
- [ ] 在 `internal/ui/window/git.go` 用只读列表显示「工作区改动 / 已暂存 / 最近提交」，标明状态字母和分支、有上游时显示 ahead/behind。提交行展开文件。右栏使用发布版 Tango `editor/diffview` 的只读 Inline 模式，使用两侧真实文本及可见区域渲染。Tango 组件接受两侧文档，Git 原始 hunk 标题由应用在同一右栏显示并链接到相应行。二进制及截断内容用带摘要的只读 patch 展示。视图切换时释放旧 diff worker。非仓库显示空状态。
- [ ] 复跑窗口、daemon 和客户端测试并提交。

## 5. 验收与报告

- [ ] 更新 `tabs_darwin_test.go` 中原先的禁用断言，在 `inspection_darwin_test.go` 使用隔离 profile 和临时 Git 仓库。Tango automation 以 `TANGO_E2E=1 TANGO_LAUNCH_BACKGROUND=1` 后台启动，验证工作区和暂存区、提交文件和 diff、Agent 结束自动刷新、目录树和只读预览、切换后终端输出完整及会话选中项恢复。浅色和深色截图放入现有 `/build/` 忽略目录。
- [ ] 测量 Tango 仓库 Git status 及目录首屏从请求到数据可渲染的时间，报告样本数及中位和高分位。目标均小于 500 ms。用固定大文件改动记录 diff 首屏及滚动耗时。分别标明 daemon IPC 和 UI 性能测量范围。
- [ ] 运行 `GOWORK=off go vet ./...`、Linux 和 Windows 交叉 vet、`GOWORK=off go test ./...`、`GOWORK=off go test -race ./internal/...`、`gofmt -l` 和 `git diff --check`。
- [ ] 将结果和剩余限制写入 `docs/reports/2026-12-01-phase3.md`。审查提交的文档和测试数据，确保使用通用标识及相对路径。确认截图已忽略、Tango 依赖为发布版、提交在本地 main，并清除隔离验收进程与临时数据。通过 Orca 回报。

## 审查重点

- 伪造或过时的 OSC 7、带 `..` 的路径或者同时更换符号链接时，请求仍受同一会话根约束。由第 1、2 组覆盖。
- Git 用户配置与带换行、冒号、命令选项前缀的文件名可以出现在同一仓库。执行路径保持字面处理，外部转换器保持禁用。由第 3 组覆盖。
- 空仓库、冲突、子模块、重命名和同文件双重修改各自有稳定的显示和 diff 入口。由第 3、4 组覆盖。
- 静音、快速命令或合并到一个窗口更新的完成事件仍刷新当前会话。由第 4、5 组覆盖。
- 大文件传输跨 IPC 帧，读文件期间切换会话或返回终端，旧响应不会改写当前页面。由第 1、4、5 组覆盖。
