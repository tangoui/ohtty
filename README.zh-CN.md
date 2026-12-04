# ohtty

[English](README.md) · **简体中文**

**轻量级 Agent 平台：任何 Agent，一个终端。**

ohtty 不绑定任何一家 AI：Claude Code、Codex、Gemini CLI、OpenCode 等命令行 Agent 都能接进同一个原生终端里运行和管理。谁停下来等你立刻提醒，终端和聊天共用同一个对话，关窗口、升级都不会中断。用 Go 和 [Tango](https://github.com/tangoui/tango) 构建。

![浅色工作区，包含 Claude Code、Codex 和 Shell 分屏](docs/public/screenshots/hero-light.webp)

[![许可证 AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSE)
[![平台](https://img.shields.io/badge/platforms-macOS%20%7C%20Linux%20%7C%20Windows-lightgrey)](#安装)
[![中文文档](https://img.shields.io/badge/docs-简体中文-blue)](https://tangoui.github.io/ohtty/)
[⭐ 在 GitHub 点 Star](https://github.com/tangoui/ohtty/stargazers)

桌面界面支持中文和英文。项目以 macOS 为主要开发平台。每个版本都会构建 Windows 和 Linux 安装包，并在真机上完成安装和运行检查后再发布。应用内更新目前只支持 macOS。

## 目录

- [功能](#功能)
- [安装](#安装)
- [快捷键](#快捷键)
- [常见问题](#常见问题)
- [路线图](#路线图)
- [参与贡献](#参与贡献)
- [许可证](#许可证)

## 功能

### 终端会话保活

每个终端分屏由独立的 `pty-host` 进程托管。关闭窗口、按 ⌘Q 退出窗口应用或热升级时，已有的 Shell 和 Agent 进程继续运行。系统重启后，ohtty 恢复工作区、回放已保留的输出，并在保存的目录启动新进程。受支持的 Claude Code 和 Codex 会话可以续接到原有的对话 ID。

![深色工作区](docs/public/screenshots/hero-dark.webp)

### 侧栏、标签与自由分屏

按项目给会话分组，在侧栏切换树形、紧凑列表或卡片视图。每个会话可以打开终端、聊天、Git、文件和 SSH 标签。终端可以左右或上下分屏，分隔条可拖动调整大小。需要更多空间时，可暂时最大化当前分屏。

![展开的会话侧栏、三个分屏以及等待回答的 Agent](docs/public/screenshots/splits.webp)

### Agent 与命令提醒

Claude Code 可以报告等待审批、等待回答和回合完成。Codex 可以报告审批和回合完成，缺少可用钩子时会把基于画面的推断标明为推测。Shell 集成可监测本地及 SSH 中符合条件的长命令或失败命令，无需修改 Shell 启动文件。点击系统通知或侧栏的 **需要处理** 条目，即可跳到对应分屏或聊天。

![审批、回答、完成和命令失败的提醒设置](docs/public/screenshots/attention.webp)

### AI 聊天与终端接续

在受支持的本地 Agent 中，可以保留厂商对话 ID，在终端和结构化聊天之间切换。分屏可以原地切换形态，相邻分屏继续运行。通过对话菜单，还可以把支持分叉的对话复制为新会话。聊天输入框会显示当前厂商支持的模型、推理强度、速度和权限模式。

![Codex 聊天内容、输入框和模型选择面板](docs/public/screenshots/chat-models.webp)

### AI 工具识别与管理

工具目录识别 45 个 AI 工具，包括 Claude Code、Codex、Gemini CLI 和 OpenCode。通过名称或官方图标选择已安装的工具，并在执行前查看受支持的安装和更新操作。已连接的 SSH 主机同样支持工具探测和相应的管理操作。

![新建标签选择器展示已安装的工具与官方图标](docs/public/screenshots/agent-picker.webp)

![AI 工具管理和版本列表](docs/public/screenshots/agent-tools.webp)

### 文件与 Git

文件页支持语法高亮、Markdown 和图片预览，也可按文件名或内容搜索。文件右键菜单可新建、重命名、复制或移到废纸篓。Git 页以只读方式查看工作区和暂存区的改动、差异和提交历史，并在终端命令或 Agent 操作后刷新。

![Git 工作区改动和源码差异](docs/public/screenshots/git-diff.webp)

![本地文件树和 Markdown 预览](docs/public/screenshots/files.webp)

### SSH 与远程文件

新建 SSH 主机配置，或从 `~/.ssh/config` 导入。连接支持主机指纹验证、密钥、密码及多因素认证，凭据可由系统钥匙串保存。远程文件支持 SFTP、FTP、FTPS 和传输队列。SSH 同时提供只读远程 Git 以及本地、远程和 SOCKS5 端口转发。

![SFTP 文件列表和文件预览](docs/public/screenshots/remote-files.webp)

![SSH 主机编辑抽屉](docs/public/screenshots/ssh-host.webp)

### 外观和自适应弹窗

选择浅色、深色或跟随系统，然后调整终端字体、颜色或导入配色方案。也可以为 SSH 主机配置独立配色和颜色标记。弹窗随窗口可用空间调整大小，内容过长时可滚动。

![外观设置和终端配色预览](docs/public/screenshots/appearance.webp)

### 安装前预览提醒钩子

由 ohtty 启动的 Agent 可以按次加载钩子，无需改动全局配置。安装 Claude Code 和 Codex 的全局钩子前可预览精确差异，写入时会保留已有条目并备份配置。钩子页也提供健康检查和撤销预览。

![全局钩子安装预览](docs/public/screenshots/hooks.webp)

### macOS 权限

在「设置 → 权限」检查通知、完全磁盘访问、自动化和登录项状态。页面提供授权步骤、系统设置入口，以及本地网络与钥匙串的操作指引。根据使用的功能按需授权。

![macOS 权限页和演示权限状态](docs/public/screenshots/macos-permissions.webp)

## 安装

从 [GitHub Releases](https://github.com/tangoui/ohtty/releases) 下载最新版本：

| 平台 | 文件 | 说明 |
| --- | --- | --- |
| macOS（Apple 芯片） | `ohtty-<版本>-macos-arm64.dmg` | 把 ohtty 拖进「应用程序」。之后的新版本可在应用内安装。 |
| macOS（Intel） | `ohtty-<版本>-macos-amd64.dmg` | 同上。 |
| Windows（x64、arm64） | `ohtty-<版本>-windows-<架构>-setup.exe` | 为当前用户安装。安装包未签名，SmartScreen 可能提示风险，点「更多信息 → 仍要运行」。 |
| Debian 和 Ubuntu（x64、arm64） | `ohtty-<版本>-linux-<架构>.deb` | 用 `sudo apt install ./ohtty-<版本>-linux-<架构>.deb` 安装，会同时装好 GTK 3 和 WebKitGTK 4.1。 |
| 其他 Linux（x64、arm64） | `ohtty-<版本>-linux-<架构>.tar.gz` | 解压后运行 `./install.sh`，装到 `~/.local`。需要 GTK 3 和 WebKitGTK 4.1。 |

Windows 和 Linux 版暂不支持自动更新。升级时先在托盘图标菜单选「彻底退出（结束所有会话）」，再安装新版本。

从源码构建需要 Go 1.27 和下方指定版本的 Tango CLI。更早的 `tan` 读不懂 `tan.json` 里的 `macos.sharedExecutablePackage`（让主程序和后台助手共用一份 Go 程序库）。[GitHub Releases](https://github.com/tangoui/ohtty/releases)

~~~sh
git clone https://github.com/tangoui/ohtty.git
cd ohtty
go install github.com/tangoui/tango/cmd/tan@v0.5.1
tan build
~~~

产物在 `build/`。macOS 用户可以从 Finder 打开应用。在「设置 → 权限」可以请求系统横幅所需的通知权限、检查后台登录项状态，或查看当前操作需要的授权步骤。

### macOS 热升级后重新打开窗口

迁移安装器会先尝试用 `launchctl kickstart` 启动已注册的后台助手，必要时使用过滤后的环境启动。从 Agent 会话重新打开窗口时，用 `exec-clean` 清除继承的 Claude、Codex 和终端会话标记。它会保留 `PATH`、`SSH_AUTH_SOCK`、`CODEX_HOME` 和 `CLAUDE_CONFIG_DIR` 等设置。

~~~sh
/Applications/ohtty.app/Contents/MacOS/ohtty exec-clean /usr/bin/open -a /Applications/ohtty.app
~~~

## 快捷键

下表使用 macOS 按键。Linux 和 Windows 用 Ctrl 代替 ⌘。

| 快捷键 | 操作 |
| --- | --- |
| ⌘N / ⌘⇧N | 新建会话 / 新建窗口 |
| ⌘T | 按已配置的方式新建标签 |
| ⌘K / ⌘B | 搜索会话 / 显示或隐藏侧栏 |
| ⌘D / ⌘⇧D | 左右分屏 / 上下分屏 |
| ⌘⌥← / ⌘⌥→ | 切换分屏焦点 |
| ⌘⇧Enter | 最大化 / 还原当前分屏 |
| ⌘1–9 / ⌘⇧[ / ⌘⇧] | 跳到指定标签 / 上一个标签 / 下一个标签 |
| ⌘⇧J | 在终端与聊天之间切换受支持的 Agent |
| ⌘⇧E / ⌘⇧G | 打开文件 / Git |
| ⌘F | 在当前视图查找 |
| ⌘W / ⌘⇧W | 关闭当前分屏 / 标签 |
| ⌘, | 打开设置 |

## 常见问题

**为什么关窗或升级后 Shell 还在运行？** Shell 由独立的 PTY 宿主托管，窗口或守护进程重开后重新连接。系统重启会结束正在运行的进程，ohtty 会根据保存的数据重建可恢复的会话。

**怎么彻底退出？** 在 macOS 菜单栏点击 ohtty 图标，选择 **彻底退出（结束所有会话）** 并确认。这会结束正在运行的终端进程，同时保留工作区布局。⌘Q 退出窗口应用，终端继续在后台运行。

**数据保存在哪里？** 默认数据目录是 `~/.ohtty`。用 `--data-dir` 可指定独立配置目录。在设置中可以关闭终端历史保存或清除已经保存的记录。

**为何有的模型或聊天操作无法使用？** 聊天、分叉和各项输入框选项取决于厂商和 CLI 的能力。打开 **设置 → AI 工具** 查看对应工具的支持情况。

## 路线图

- 远端守护进程，让服务器上的 Agent 可以跨长时间断线运行并传递提醒。
- Windows 和 Linux 的应用内更新。

## 参与贡献

用 `go test ./...` 运行 Go 测试。macOS 桌面端到端测试使用 `TANGO_E2E=1`、独立数据目录和临时 HOME。[AGENTS.md](AGENTS.md) · [构建与开发](https://tangoui.github.io/ohtty/development.html)

## 许可证

[GNU Affero General Public License v3.0](LICENSE)
