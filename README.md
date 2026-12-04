# ohtty

**English** · [简体中文](README.zh-CN.md)

**A lightweight agent platform: any agent, one terminal.**

ohtty brings any CLI coding agent — Claude Code, Codex, Gemini CLI, OpenCode and more — into one native terminal. It tells you when an agent needs you, lets the same conversation continue in terminal or chat, and keeps every session alive through window close and upgrades. Built with Go and [Tango](https://github.com/tangoui/tango).

![Light workspace with Claude Code, Codex, and shell splits](docs/public/screenshots/hero-light.webp)

[![License AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSE)
[![Platforms](https://img.shields.io/badge/platforms-macOS%20%7C%20Linux%20%7C%20Windows-lightgrey)](#install)
[![Documentation](https://img.shields.io/badge/docs-English-blue)](https://tangoui.github.io/ohtty/en/)
[⭐ Star on GitHub](https://github.com/tangoui/ohtty/stargazers)

The desktop interface is available in Chinese and English. macOS is the primary development platform. Windows and Linux installers are built for every release and installed and run on real machines before it ships; in-app updates are macOS-only for now.

## Contents

- [Features](#features)
- [Install](#install)
- [Keyboard shortcuts](#keyboard-shortcuts)
- [FAQ](#faq)
- [Roadmap](#roadmap)
- [Contributing](#contributing)
- [License](#license)

## Features

### Persistent terminal sessions

Each terminal split has its own `pty-host` process. Closing the window, quitting with ⌘Q, or performing a hot upgrade keeps live shells and agents running. After an operating-system restart, ohtty restores the workspace, replays retained output, and starts new processes in the saved directories. Supported Claude Code and Codex sessions can resume their saved conversation IDs.

![The same workspace in dark mode](docs/public/screenshots/hero-dark.webp)

### Sidebar, tabs, and free splits

Group sessions by project and use the tree, compact list, or card view in the sidebar. Open terminals, chats, Git, files, and SSH as tabs within a session. Split a terminal left/right or top/bottom and drag the divider to resize it. Maximize one pane temporarily when you want more space.

![An expanded sidebar with a three-pane workspace and an agent waiting for an answer](docs/public/screenshots/splits.webp)

### Agent and command alerts

Claude Code can signal a pending approval, a question, or a finished turn. Codex can report approvals and completed turns, with an explicitly labeled screen-based estimate available when a hook is unavailable. Shell integration detects qualifying long or failed commands locally and over SSH without editing your shell startup files. Click a system notification or an entry under **需要处理** (Needs attention) to reach the relevant terminal split or chat.

![Notification preferences for approvals, answers, completed work, and command failures](docs/public/screenshots/attention.webp)

### AI chat and terminal handoff

For supported local providers, switch a conversation between terminal and structured chat with the same provider conversation ID. A split can swap its own view in place while neighboring panes keep running. The conversation menu can fork a supported conversation into a new branch. The chat composer exposes the models, reasoning effort, speed, and permission modes available through the current provider.

![Codex chat with a conversation, composer, and model picker](docs/public/screenshots/chat-models.webp)

### AI tool detection and management

The catalog recognizes 45 AI tools, including Claude Code, Codex, Gemini CLI, and OpenCode. Pick installed tools by name or brand icon, and inspect supported install and update operations before running them. Tool discovery and supported management operations also work through a connected SSH host.

![New-tab picker showing installed tools and their official icons](docs/public/screenshots/agent-picker.webp)

![AI tool management and version listings](docs/public/screenshots/agent-tools.webp)

### Files and Git

Browse files with syntax highlighting, Markdown and image previews, and search by name or content. Use the file context menu to create, rename, duplicate, copy, or move items to the Trash. Git shows working-tree and staged changes, diffs, and commit history in a read-only view that refreshes after terminal or agent activity.

![Working-tree changes and a source diff](docs/public/screenshots/git-diff.webp)

![Local file tree and Markdown preview](docs/public/screenshots/files.webp)

### SSH and remote files

Create SSH profiles or import hosts from `~/.ssh/config`. Host verification, key or password authentication, MFA, and the system keychain support recurring connections. Browse and transfer files over SFTP, FTP, or FTPS with a transfer queue. SSH also provides read-only remote Git and local, remote, or SOCKS5 port forwarding.

![Remote SFTP file list and preview](docs/public/screenshots/remote-files.webp)

![SSH host configuration drawer](docs/public/screenshots/ssh-host.webp)

### Appearance and adaptive dialogs

Choose a light, dark, or system theme, then tune terminal fonts and colors or import a terminal scheme. SSH hosts can use their own palette and color marker. Dialogs adapt to the available window space and scroll when needed.

![Appearance settings with a terminal palette preview](docs/public/screenshots/appearance.webp)

### Previewable hook installation

For managed launches, choose per-launch hooks to avoid changes to global agent settings. Global Claude Code and Codex hooks use an exact diff preview, keep existing entries, and back up the configuration before writing. The hook page also offers health checks and a removal preview.

![Global hook installation preview](docs/public/screenshots/hooks.webp)

### macOS permissions

Open **设置 → 权限** (Settings → Permissions) to check notification, Full Disk Access, Automation, and login-item status. The page includes instructions and shortcuts to System Settings, plus guidance for local network access and Keychain prompts. Grant only the access needed for the features you use.

![macOS permissions page with example statuses](docs/public/screenshots/macos-permissions.webp)

## Install

Download the latest build from [GitHub Releases](https://github.com/tangoui/ohtty/releases):

| Platform | File | Notes |
| --- | --- | --- |
| macOS on Apple silicon | `ohtty-<version>-macos-arm64.dmg` | Drag ohtty into Applications. Later versions install from inside the app. |
| macOS on Intel | `ohtty-<version>-macos-amd64.dmg` | As above. |
| Windows (x64, arm64) | `ohtty-<version>-windows-<arch>-setup.exe` | Installs for the current user. The installer is unsigned, so SmartScreen may warn: choose **More info → Run anyway**. |
| Debian and Ubuntu (x64, arm64) | `ohtty-<version>-linux-<arch>.deb` | `sudo apt install ./ohtty-<version>-linux-<arch>.deb` also installs GTK 3 and WebKitGTK 4.1. |
| Other Linux (x64, arm64) | `ohtty-<version>-linux-<arch>.tar.gz` | Unpack it and run `./install.sh`, which installs to `~/.local`. Needs GTK 3 and WebKitGTK 4.1. |

Windows and Linux builds do not update themselves yet. To upgrade, choose **彻底退出（结束所有会话）** (Quit and end all sessions) from the tray icon, then install the new version.

To build from source, use Go 1.27 and the Tango CLI version below. Older `tan` releases cannot read the `macos.sharedExecutablePackage` setting in `tan.json`, which lets the app and its background helper share one Go library.

~~~sh
git clone https://github.com/tangoui/ohtty.git
cd ohtty
go install github.com/tangoui/tango/cmd/tan@v0.5.1
tan build
~~~

The build writes to `build/`. On macOS, open the app bundle from Finder. Use **设置 → 权限** (Settings → Permissions) to request notifications for system banners, check background login registration, or look up the permissions needed for a particular task.

### Reopen after a macOS hot upgrade

The migration installer tries `launchctl kickstart` for the registered helper and falls back to launching with a filtered environment. To reopen the window from an agent session, use `exec-clean` to remove inherited Claude, Codex, and terminal session markers. It preserves settings such as `PATH`, `SSH_AUTH_SOCK`, `CODEX_HOME`, and `CLAUDE_CONFIG_DIR`.

~~~sh
/Applications/ohtty.app/Contents/MacOS/ohtty exec-clean /usr/bin/open -a /Applications/ohtty.app
~~~

## Keyboard shortcuts

The table uses macOS keys. On Linux and Windows, use Ctrl in place of ⌘.

| Shortcut | Action |
| --- | --- |
| ⌘N / ⌘⇧N | New session / new window |
| ⌘T | New tab using the configured action |
| ⌘K / ⌘B | Search sessions / toggle the sidebar |
| ⌘D / ⌘⇧D | Split left/right / top/bottom |
| ⌘⌥← / ⌘⌥→ | Move focus between splits |
| ⌘⇧Enter | Toggle the focused pane between maximized and split views |
| ⌘1–9 / ⌘⇧[ / ⌘⇧] | Jump to a tab / previous tab / next tab |
| ⌘⇧J | Switch a supported agent between terminal and chat |
| ⌘⇧E / ⌘⇧G | Open files / Git |
| ⌘F | Find in the current view |
| ⌘W / ⌘⇧W | Close the current pane / tab |
| ⌘, | Open settings |

## FAQ

**Why does my shell survive a window close or upgrade?** The shell runs inside its own PTY host. The window and daemon reconnect to that host when they reopen. An OS reboot ends live processes and ohtty reconstructs eligible sessions from saved state.

**How do I stop everything?** On macOS, open the menu-bar icon and choose **彻底退出（结束所有会话）** (Quit and end all sessions). The confirmation stops live terminal processes and keeps the saved workspace layout. ⌘Q quits the window app while terminals continue in the background.

**Where is my data?** The default ohtty profile is `~/.ohtty`. Use `--data-dir` for a separate profile. The terminal history controls in Settings let you turn off saving or clear existing history.

**Why is a model or chat action unavailable?** Structured chat, forking, and each composer control depend on the provider and CLI capabilities. Inspect a tool in **设置 → AI 工具** (Settings → AI Tools).

## Roadmap

- A remote daemon that keeps server-side agents running and relays notifications through longer disconnects.
- In-app updates for Windows and Linux.

## Contributing

Run `go test ./...` for the Go suite. Desktop E2E tests on macOS use `TANGO_E2E=1`, an isolated data directory, and a temporary home. See [AGENTS.md](AGENTS.md) and the [development guide](https://tangoui.github.io/ohtty/en/development.html).

## License

[GNU Affero General Public License v3.0](LICENSE)
