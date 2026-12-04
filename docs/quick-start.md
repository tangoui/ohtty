# 快速开始

## 安装

从 [GitHub Releases](https://github.com/tangoui/ohtty/releases) 下载对应平台的安装包：macOS 用 `.dmg`（Apple 芯片选 `arm64`，Intel 选 `amd64`），Windows 用 `-setup.exe`（x64 选 `amd64`，ARM 设备选 `arm64`），Debian 和 Ubuntu 用 `.deb`（`sudo apt install ./文件名.deb`），其他 Linux 用 `.tar.gz`（解压后运行 `./install.sh`）。Windows 安装包未签名，SmartScreen 提示时点「更多信息 → 仍要运行」。应用内更新目前只支持 macOS。也可以按[构建与开发](./development)从源码构建。

## 第一次打开

1. macOS 上从 Finder 打开 ohtty 应用。在「设置 → 权限」请求桌面通知所需的授权。
2. 如需登录时自动启动后台助手，在「设置 → 通用」开启登录时启动，按系统提示允许后台运行。[macOS 权限](./guide/settings#macos-权限)
3. 点击侧栏的 **新建会话**，选择项目目录和 Shell 或已安装的 Agent。先在厂商 CLI 中完成所需登录。
4. 用 ⌘D 和 ⌘⇧D 创建左右或上下分屏，拖动分隔条调整大小。点击标签栏加号旁的菜单，可以为同一会话打开其他工具。

![用于选择 Shell 或 Agent 的新建标签选择器](/screenshots/agent-picker.webp)

工作时可以关窗。重新打开应用后，在侧栏选中原会话即可继续。[会话与分屏](./guide/sessions)
