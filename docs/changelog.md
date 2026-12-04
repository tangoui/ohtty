# 更新日志

按 Git 提交记录整理开发里程碑。可下载的版本会列在 [GitHub Releases](https://github.com/tangoui/ohtty/releases)。

## 2026-12-04

- 0.1.1 起安装包按系统和芯片分开提供：macOS 分 Apple 芯片和 Intel，新增 Windows arm64。
- 发布首个正式版本 0.1.0，提供 macOS、Windows 和 Linux（deb、tar.gz）安装包。
- 各家 Agent 的提醒钩子对照实际事件补齐，Cursor、Copilot、Qwen Code、Kiro 和 Grok 的完成、提问与出错提醒更准确。

## 2026-12-02

- 会话标签统一终端和聊天入口，Agent 可在原分屏内切换形态。
- 聊天输入框加入厂商支持的模型、推理强度、速度和权限设置，对话菜单加入原生分叉。
- 新建选择器展示官方 Agent 图标，增加 SSH 主机及远程操作入口。
- 改善主机编辑抽屉、侧栏与分隔条，弹窗可随窗口大小调整。
- 安装和更新失败后可以在原工具标签重试，点击提醒可回到对应终端或聊天。
- 新增 macOS 权限页，可查看后台服务权限状态并打开系统授权入口。

## 2026-12-01

- 应用更名为 ohtty，加入存量会话迁移和终端配色导入。
- PTY 宿主可跨守护进程重启保活，重启系统后可回放保存的历史并重建工作区。
- 加入 Git 差异、文件预览、SSH 主机、远程文件和端口转发。

## 2026-11-30

- 初版提供本地终端、分屏、会话侧栏和 Agent 提醒。

[完整 Git 历史](https://github.com/tangoui/ohtty/commits/main/)
