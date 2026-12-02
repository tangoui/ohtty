# ohtty

**English** | [简体中文](README.zh-CN.md)

A terminal for running many coding agents at once, written in Go with [Tango](https://github.com/tangoui/tango). Sessions live in a background service, so closing the window never stops them, and ohtty tells you the moment an agent needs you.

> The app's interface is currently in Chinese.

> **Status: early development.** macOS is the primary platform. Linux and Windows build, but have not been tested on real desktops yet.

## Features

- **Sessions that never get interrupted.** Every split runs in its own small `pty-host` process. Closing the window, quitting with ⌘Q, or updating ohtty keeps your shells and agents running with the same process IDs. After a reboot, each split replays its saved history and reopens in the same directory, and Claude Code / Codex resume the same conversation. Saving terminal history can be turned off or cleared in Settings.
- **Sidebar, session tabs and free splits.** Sessions are grouped by project and host in a tree, compact list or card view. Each session holds its own tabs (terminal, files, Git, SSH, remote files); tabs split left/right or top/bottom with draggable dividers.
- **Agent and command notifications.**
  - Claude Code: waiting for approval, waiting for an answer, turn finished.
  - Codex: approval requests and turn finished, with a screen-based fallback marked as a guess when no hook is available.
  - Shell commands (zsh, bash, fish, locally and over SSH): long-running or failed commands, using shell integration that never edits your rc files.
  - A "needs attention" group, colored session and pane states, a menu-bar count, and system notifications that jump to the right split when clicked and are withdrawn once you have looked.
- **AI agents and chat.** Pick Claude Code, Codex or another installed agent when opening a tab, manage AI CLI tools locally and on SSH hosts, and use structured chat tabs that can hand a conversation over to a terminal (and back) with the same conversation ID.
- **Themes and colors.** shadcn-style light and dark themes, live terminal color settings and a color scheme editor.
- **Files.** Browse with syntax highlighting, Markdown and image previews, search by file name or content, and use the context menu to create, rename, duplicate, copy/paste or move to the Trash. The file view can follow the focused terminal.
- **Git.** Worktree and staged changes, diffs, commits and history, refreshed when a command or agent turn completes. Read-only by design.
- **SSH.** Host profiles (import from `~/.ssh/config`), keys, passwords and MFA with secrets kept in the system keychain, host-key verification, SFTP upload/download with a transfer queue, read-only remote Git, and local, remote and SOCKS5 port forwarding.
- **Safe hook installation.** Hooks for Claude Code and Codex are only written after you review the exact diff. Existing entries are kept in place, a backup is made first, and everything can be undone. A health check spots hooks that point to a missing app or were rewritten by another tool.

Planned: a remote daemon so agents on servers keep running and notifying across long disconnects, and real-desktop testing on Linux and Windows.

## Build

Requirements: Go 1.27 and the Tango CLI from the same Tango commit as `go.mod` (the embedded helper app needs it; Tango v0.4.0 is too old).

```sh
go install github.com/tangoui/tango/cmd/tan@v0.4.1-0.20261201004012-570bf98593db
tan build
```

The app bundle is written under `build/`. Run the tests with `go test ./...`. On macOS, set `TANGO_E2E=1` to run the desktop end-to-end tests in `./e2e` with a temporary `HOME`.

### Starting the app after a macOS upgrade

Use LaunchAgent to start the daemon when its login item is registered. The migration installer tries `launchctl kickstart` for the registered helper and falls back to launching it with a filtered environment.

When launching from an agent session, run the window through `exec-clean` so the caller's Claude, Codex, and terminal session markers stay out of the new instance. Avoid calling `open` directly from an agent session.

```sh
/Applications/ohtty.app/Contents/MacOS/ohtty exec-clean /usr/bin/open -a /Applications/ohtty.app
```

The filter preserves user settings such as `PATH`, `SSH_AUTH_SOCK`, `CODEX_HOME` and `CLAUDE_CONFIG_DIR`.

## License

[GNU AGPL-3.0](LICENSE)
