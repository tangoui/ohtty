# 从 ohssh 升级到 ohtty

在旧主窗口按 ⌘Q，保留菜单栏后台和正在运行的终端。用当前 macOS 架构的构建包执行安装脚本。

```sh
tan build
./scripts/install-rename.sh build/darwin-arm64/ohtty.app
open /Applications/ohtty.app
```

Intel Mac 的构建目录为 `build/darwin-amd64`。脚本也接受 `--applications-dir DIR`，用于安装到其他应用目录。开发验证使用独立的测试用户目录和应用目录。

安装器启动新后台，由它通过本地 IPC 令旧后台正常退出。原有 PTY 和 Chat 宿主继续运行。数据目录先备份到 `~/.ohtty-migration-backup-<时间>-<标识>`，备份不含 socket。macOS 使用一次原子交换，将实体目录移到 `~/.ohtty`，同时让 `~/.ohssh` 成为指向新目录的软链。宿主的 socket 名仍由旧绝对路径和原 pane 或对话标识计算。原锁 inode、实例 ID 与凭据文件中的 token 一并保留，新后台用这些值完成认证和接管。

旧登录项会移除，新登录项遵循原有「登录时启动」设置。macOS 会提示为新应用授权通知。新后台先读取新服务名的 SSH 密码和 TOTP，缺失时读取旧钥匙串项并复制到新服务名。若 macOS 提示访问原凭据，可在钥匙串授权后重试。

旧 Agent 可以继续从原应用路径发送提醒。旧的完整应用会保存在安装目录下的隐藏备份内。旧入口只转发 Claude/Codex 提醒和 Codex 原有通知链。设置 › 关于显示当前使用旧入口的会话数。在它们结束且三个钩子配置均已迁移后，可以在同一页移除兼容入口。

## 迁移 Claude 与 Codex 钩子

安装后可先检查差异，确认后再应用。应用会先备份原文件到 `~/.ohtty/hook-backups/`。

```sh
/Applications/ohtty.app/Contents/MacOS/ohtty hooks migrate --dry-run
/Applications/ohtty.app/Contents/MacOS/ohtty hooks migrate --apply
```

## 从备份恢复数据

若安装器在宿主接管前报错，保留正在运行的宿主和两个数据路径，查看脚本打印的日志路径。先重新执行同一安装命令。若 macOS 已完成数据目录交换，重试会沿用已迁移的目录和原 socket。

如需恢复安装前的磁盘数据，先在新应用中结束会话并退出后台。保留当前的 `~/.ohtty` 以备恢复升级后的数据，将它移动到一个未使用的目录名。通过 `readlink ~/.ohssh` 确认旧路径是本次迁移创建的软链，再用 `unlink ~/.ohssh` 移除软链。用 `ditto` 将选定的 `~/.ohtty-migration-backup-*` 目录复制到要启动的应用对应的数据路径。恢复 ohtty 时，将数据复制到 `~/.ohtty` 并重新创建 `ln -s .ohtty ~/.ohssh`，以继续识别历史文件。恢复旧版时，将备份复制到 `~/.ohssh`，再用隐藏备份中的完整旧应用替换兼容入口。此备份恢复文件和配置，活进程由上面的原子升级路径接管。
