# ohtty 第二期实施计划

> 计划通过 Orca 审查后，在当前会话按任务实施。每组先运行预期失败的测试，再实现、复跑并提交。任务文件位于 `（内部设计资料，未公开）`。设计依据为 `（内部设计资料，未公开）` §7.4、§9、§12 及其主界面图。

**目标**　用户关窗口后仍能收到命令或 Agent 提醒。点击通知或菜单栏的待处理项可以打开正确的会话和分屏。看到相应分屏后通知可撤回。

**架构**　后台管理终端的命令状态、未读事件、设置和系统通知。窗口接收状态和可重放的待处理列表，报告真实焦点与收取进度。钩子命令沿用同用户私有 IPC。

**环境**　ohtty 基线 `453ee3e`，本地 `main`，Tango 使用本地 `f1794d35`。Go 1.27，自绘界面，macOS 签名辅助 App。提交身份为 `tango <903300326@qq.com>`。计划和实现只提交本地 ohtty，Tango 缺口通过 Orca 提报。自动化使用临时 HOME 或显式注入的临时配置根。真实 CLI 与前台操作由协调者另行安排，真实 HOME 的钩子写入需要单独获得用户确认。

## 事件与协议

- 在 `internal/core/model/attention.go` 定义 `AttentionEvent`，字段为全局 `Sequence`、`HostID`、`SessionID`、`PaneID`、当前启动实例、来源、原因、时间、简短摘要、退出码和外部会话 ID。第一期持久文件补充最高序号和每个分屏最近状态，沿用原有模型校验与原子写入。保留未读事件、已读状态及待撤回的原生通知 ID。旧状态缺少这些字段时读成空提醒。模型 revision 继续代表布局和设置写入，提醒序号独立单调递增，重启后续接。
- `ipc.LocalHello` 添加 `AttentionV1` 能力。支持 `attentionSync(after)`、`attentionAck(through)`、`attentionRead(pane,sequence)`、`attentionFocus(stream,active)`、`notifyEvent` 和设置操作。连接订阅与快照在同一后台锁内排序。同步结果带最高序号及当前未读状态，用全量列表补足断线和事件覆盖产生的缺口。窗口以后台实例及序号去重，收到后确认输送进度。用户已读独立按分屏和序号关联，旧确认不会消掉新状态。更新、关闭分屏及重启恢复走同一个持久化事务。
- 同一分屏以最新事件替换旧状态并排队撤回旧通知。会话显示按 等审批、等回答、推测、失败、跑完、运行中、空闲 的优先级归并。已中断仍显示第一期的状态。侧栏待处理以最新未读时间降序，同时间按序号。菜单栏角标显示未读分屏数，列表按会话内最高优先级定位分屏。具有焦点或输入的分屏将相应序号标记为已读，窗口前台时发生的事件可更新状态标签。
- 后台绑定已 attach 的窗口连接和分屏。窗口顶层焦点与终端控件焦点均为真时才发 `active=true`，失焦、切换会话、销毁分屏和断开都移除该窗口的活动记录。显式焦点消息与 PTY 尺寸焦点分开。TTY 的自动焦点报告可继续写入 PTY，但不视为用户输入。通知计算、已读和会话修改使用一致的排序。PTY 锁持有期间只提取事件，释放后再交由后台状态处理，避免和 attach、持久化逆序。

## Shell 与 Agent 来源

- `internal/ui/shellintegration` 内嵌三种启动脚本，daemon 在私有目录生成带版本的脚本。启动 PTY 前分配会话、分屏和启动标识，把 `OHTTY_SESSION_ID`、`OHTTY_PANE_ID`、`OHTTY_IPC_ENDPOINT` 和启动标识加到环境。启动事务接收该实例的首批事件，成功提交后应用，失败则和新 PTY 一起回收。zsh 通过私有 `ZDOTDIR` 包装并保留原有 rc 查找顺序和用户设置的目录。bash 使用 `--rcfile`，兼容 macOS 的 Bash 3.2，保留既有 `PROMPT_COMMAND`、退出状态及 DEBUG trap。fish 用 `-C` 安装事件回调并保留用户配置。嵌套 shell 避免重复包装。现有登录模式、命令位置参数与用户 rc 保持可用。
- Shell 发出 OSC 133 A/B/C/D、OSC 633 E 与 OSC 7。633 E 用 UTF-8 字节转义保护反斜线、分号和控制字符。OSC 7 发送经 URI 转义的本机目录。daemon 用 `vt.Options.OnEvent` 接收事件，以单调时钟记录有效 C 到配对 D 的时长。初次 prompt、无开始的结束、重复边界及缺失退出码均有测试。默认完成阈值为 10 秒，失败阈值为 3 秒，达到即提醒。匹配前台直接启动的 Claude/Codex 及经 hooks 识别的 Agent，避免再发普通命令结束提醒。OSC 9、OSC 777 与 BEL 继续作为 VT 事件处理，本期的系统通知来源为任务定义的命令及 Agent 信号。
- `ohtty notify claude` 接收 stdin。Claude Code 2.1.332 的 `Notification` 用 `notification_type` 区分 `permission_prompt` 和等待输入类别，保留短摘要与 `session_id`。`Stop` 表示主轮结束。`SubagentStop` 只在真实载荷能区分主轮和子任务时追加，避免重复的主轮提醒。
- 已核实本机 Codex CLI 为 0.172.0。对应版本有正式 `PermissionRequest` 命令钩子，`config.toml` 支持 `hooks.PermissionRequest`。这是 App Server 审批事件之外的 CLI 钩子，普通 TUI 可使用。命令仅上报事件，stdout 留空以继续 Codex 正常审批。该钩子处于审批路由之前，真实验收需覆盖 user 与 guardian 自动处理的差别。用 `PostToolUse` 清理已通过的审批状态，能明确识别 guardian 自动处理时保留紫色推测语义或忽略该条等待状态。Codex 要求在 `/hooks` 审查并信任新命令，ohtty 展示该步骤。完成通知使用顶层 `notify`，兼容 Codex 追加的末尾 JSON 参数及测试传入的 stdin，解析 `type=agent-turn-complete`、`thread-id`、`turn-id` 和短摘要。以 turn ID 对通知去重。 [0.172.0 钩子列表](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/hooks/src/lib.rs) · [审批执行路径](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/hooks/src/events/permission_request.rs) · [配置 schema](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/core/config.schema.json) · [钩子信任](https://developers.openai.com/codex/hooks/#review-and-trust-hooks) · [notify 载荷](https://developers.openai.com/codex/config-advanced/)
- Codex 未获得可用的正式提醒时，扫描当前 VT 可见屏幕。默认连续静止 3 秒，以发布版审批标题和相邻选项作为组合匹配。默认包含 “Would you like to run the following command?”、授权权限及编辑审批等精确行。支持设置静止秒数和词条。重复屏幕只上报一次，屏幕变化、工具完成或出现正式审批时取消旧推测计时，忽略历史回滚、输出中的孤立标题和非 Codex pane。等待提示的判定进入测试，真实审批路径的确认进入验收。 [0.172.0 TUI 审批文案](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/tui/src/bottom_pane/approval_overlay.rs)
- `notify` 分流在 `tango.New` 之前，环境缺失立即退出 0。对 stdin、命令行 JSON、摘要作大小限制，去掉控制字符及多余行。IPC 从开始读取到接收确认共用 180 ms 期限，后台不可达、环境失效与退出竞态静默返回，超时读取用可取消的单次读取。接收端核对 pane 在会话中、当前启动标识吻合，再写事件。恢复 Claude/Codex 对话的 ID 单独保存。分屏重新启动同类型 Agent 时使用 argv `claude --resume ID` 或 `codex resume ID`，拒绝把任意 hook 字符串拼进 shell。旧会话或 ID 不可用时保留原命令，保留在原目录重新启动的操作。

## 安装、设置与系统通知

- `internal/core/hookconfig` 对每一文件先生成所见即所得的 diff 及原始内容摘要。确认时重读并比较摘要，有外部改动就刷新预览。使用同目录临时文件、原权限和原子替换，先备份后写入，记录每项安装的所有权、原值、目标值及路径。Claude 使用 JSON 原始字段保留未知键，针对匹配事件追加 ohtty 命令。Codex 用 TOML 解析保持原记录和注释，向正式事件追加命令。
- Codex 的顶层 `notify` 是单个 argv，追加数组元素会改变原命令的参数。已有命令时预览使用 ohtty 托管的链式入口，保存原 argv，仍用原 argv 执行它并附上 Codex 原始事件参数，ohtty 另行消费同一载荷。真实配置下原命令在其它终端继续执行，纯 `ohtty notify` 在环境缺失时仍立即退出。链在私有目录登记并校验，执行时直接传 argv，支持包含空格和转义的参数。撤销只定位 ohtty 自己的钩子与当前仍属于本次安装的代理项，恢复先前 argv，保留安装后新加的其它配置。若用户改过代理项或文件布局有冲突，界面显示冲突和 diff，保留当前文件。若一组安装部分失败，验证仍是本次写入的内容后撤回已完成项。备份及 JSON/TOML 比较均用临时配置测试。
- 后台 `sys/notify` 的 `Message.Data` 编码 session、pane 和序号，显示会话标题、原因和一行摘要。通知投递有独立后台队列，先持久化事件。记录送达 ID 后，同一序号重复回调只路由一次。先标记尝试再调用原生通知可以避免崩溃重试发两次，调用与记录 ID 间若崩溃，事件仍从列表恢复，系统偏差记录在验收报告。焦点或替代事件到达时将既有 ID 送入可重试的撤回队列。
- daemon 以 `notify.OnClickWithData` 注册冷启动和热路径。启动还在载入状态时暂存点击。校验 session 和 pane 后，通过 `appctl.LaunchMain` 发送 `--session`、`--pane` 和序号，窗口已开时经 `sys/single` 路由到最近活跃窗口。跨会话、当前最大化分屏、仍在 attach 和已删除分屏均有明确处理。点击时撤回当前通知并按对应序号已读。窗体角色仅接收跳转。退出窗口和彻底结束后台沿用第一期流程。
- 设置用 Tango 现有控件提供全局通知、声音、按原因开关、按会话静音、普通命令阈值和 Codex 匹配规则。菜单栏提供「全部静音 1 小时」，截止时间持久化。静音仍记录和显示未读，解除静音后按新事件投递。系统授权的入口由用户触发，并由 daemon 请求。调开 Git 页签与分屏图标之间的固定间距。

## 实施顺序和验收

### Task 1. 事件模型、持久化和 IPC

- [ ] 在 `internal/core/model`、`internal/core/store`、`internal/core/ipc` 和 `internal/ui/daemon` 写前置测试，断言旧状态文件加载、序号跨重启递增、快照与增量的切点、陈旧确认、双窗口去重和已读，覆盖落盘失败及未知协议能力。用 `GOWORK=off go test ./internal/...` 确认预期失败。
- [ ] 实现字段、能力、事务和路由。通过相关测试和 race 检查后提交。

### Task 2. Shell、CLI 钩子和 Codex 匹配

- [ ] 增加真实 PTY zsh、Bash 及可用 fish 的临时 rc 测试，用 `vt.New` 解析 A/B/C/D/E 和 OSC 7。覆盖成功、非零退出码、带分号与非 ASCII 命令、初次提示符、空命令、脚本 shell 及用户原有 hook。用可控时钟测 10 秒和 3 秒边界，在后台另测真实 `sleep 11`、短 `false` 和达到阈值的失败。
- [ ] 为 `notify` 建子进程测试，检查无环境、受限输入、不通 socket、Claude 和 Codex 真实载荷、无 stdout 授权内容、旧实例过滤、重复 turn。为兜底使用录制或固定 VT 画面测试有效模板、假阳性和正式提醒抢占。运行 `go test ./internal/...`，实现后复跑提交。若 fish 未安装，优先在已有容器可用时执行，报告实际可运行环境。

### Task 3. 配置变更预览与可撤销安装

- [ ] 临时 HOME 建 Claude、Codex 原始配置和已有 notify argv，断言安装预览、备份、重复安装、原命令保留、用户后续增添条目、撤销和写失败回滚。测试 TOML 注释、多行数组和数组表，验证既有设置在解析后保持原值。用空的临时配置通过对应 CLI 的只读校验命令检查格式。
- [ ] 实现 `internal/core/hookconfig`、链式入口、设置 RPC、安装与撤销界面。通过测试后提交。

### Task 4. 提醒 UI、菜单栏、点击与撤回

- [ ] 测试多个分屏的优先级、时间排序、红色及紫色状态，窗口真实焦点与 TTY 的自动报告。用记录式通知后端测免打扰、不聚焦窗口打开、点击热启动与冷启动、撤回失败后重试及覆盖事件。前置用例应通过生产路由而不是只检查 mock 调用。
- [ ] 实现窗口订阅、跳转、设置、tray 计数及 daemon 的原生通知发送。完成已有 GUI 用例及通知入口的回归，提交。

### Task 5. 实机验收与报告

- [ ] `TANGO_LAUNCH_BACKGROUND=1` 启动签名应用，在隔离端点以假 Claude/Codex 发送等审批、等回答和跑完，覆盖关闭窗体运行、从通知中心点击、跳转到正确 pane 并撤回。保存待处理、红色标头、菜单栏计数及系统通知截图到忽略目录。系统 UI 需要提升到前台时通过 Orca 申请。
- [ ] 列出真实交互检查并通过 Orca 申请前台。Claude 分别验证无副作用的审批、等待输入和结束，Codex 验证 `/hooks` 信任、明确的用户审批、自动处理终止状态及结束通知。只在临时空目录执行。需要真实 HOME 写配置时，在完成隔离验收后单独展示 diff 并申请。
- [ ] 运行 `GOWORK=off go vet ./...`、Linux/Windows 交叉 vet、`go test ./...`、`go test -race ./internal/...`、`gofmt -l`，以及包签名检查。写入 `docs/reports/2026-11-30-phase2.md`，记录版本、提交、截图与验收范围。清理临时副本、数据、守护进程和测试登录项。核对工作树后通过 `worker_done` 汇报。

## 审查重点

- 后台在持久化、发送原生通知或收到已读的同时退出时，列表恢复及撤回进度能对应到正确序号。
- 多窗口只将当前正在看的同一分屏视为已读，窗体失焦和分屏重新 attach 后状态能及时失效。
- Claude/Codex 配置已有命令或在两次批准动作间被编辑时，原命令和用户修改保留。
- Shell 输入和审批提示内带终端转义、无效 UTF-8 或钩子重试时，通知文本有界且保持正确的来源。
- 含现有单实例窗口和已被移除分屏的通知点击不会将用户带到其它任务。

## 审查后补充

- Codex 已有 `hooks.json` 时，通过原事件数组的末尾追加命令，保持原条目的字节内容与索引。配置 TOML 的 `hooks.state` 保持原文。Claude 同样只在目标数组末尾追加。临时 HOME 测试复刻用户的多事件结构与信任键。Codex 新钩子的信任由用户在 `/hooks` 完成。
- Codex 现有 `notify` 使用链式入口。链式入口先启动独立的 ohtty 上报码，再以原 argv 和环境执行原命令。Unix 用 `exec` 交还原命令的 stdout、stderr、退出码与信号语义。整个流程不会直接修改 agent-progress 的目录或白名单。
- 隔离验收通过后，先把三个真实配置文件的完整 diff 放入本地报告，通过 Orca 送给协调者。真实配置的写入等待用户确认。
- 同批加入 T12b 的九项界面修复，包括会话管理、分组折叠、窄侧栏及按聚焦分屏选择默认目录，见 `（内部设计资料，未公开）`。
