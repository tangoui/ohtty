# ohssh

**English** | [简体中文](README.zh-CN.md)

A terminal for running many coding agents at once, written in Go with [Tango](https://github.com/tangoui/tango). Sessions live in a background service, so closing the window never stops them, and ohssh tells you the moment an agent needs you.

> The app's interface is currently in Chinese.

> **Status: early development.** macOS is the primary platform. Linux and Windows build, but have not been tested on real desktops yet.

## Features

- **Sessions that keep running.** A background helper (an embedded `daemon.app`, no Dock icon) owns every terminal. Close the window, quit with ⌘Q, or reopen later: the screen is restored exactly, including scrollback, colors and full-screen programs.
- **Tree sidebar + session tabs.** The sidebar lists every session, grouped by host, with collapsible groups and sessions you can expand to see each split. Tabs at the top hold the sessions open in this window; closing a tab does not end the session.
- **Free splits.** Split left/right or top/bottom, drag dividers, maximize a pane, jump with the keyboard.
- **Agent and command notifications.**
  - Claude Code: waiting for approval, waiting for an answer, turn finished.
  - Codex: approval requests and turn finished, with a screen-based fallback marked as a guess when no hook is available.
  - Shell commands (zsh, bash, fish): long-running or failed commands, using shell integration that never edits your rc files.
  - A "needs attention" group, colored session and pane states, a menu-bar count, and system notifications that jump to the right split when clicked and are withdrawn once you have looked.
- **Safe hook installation.** Hooks for Claude Code and Codex are only written after you review the exact diff. Existing entries are kept in place, a backup is made first, and everything can be undone. A health check spots hooks that point to a missing app or were rewritten by another tool.

Planned: read-only file and Git views (with diffs), SSH sessions with a remote daemon so agents keep running and notifying across disconnects, and real-desktop testing on Linux and Windows.

## Build

Requirements: Go 1.27 and the Tango CLI from the same Tango commit as `go.mod` (the embedded helper app needs it; Tango v0.4.0 is too old).

```sh
go install github.com/tangoui/tango/cmd/tan@v0.4.1-0.20261130141900-f1794d35d1be
tan build
```

The app bundle is written under `build/`. Run the tests with `go test ./...`.

## License

[GNU AGPL-3.0](LICENSE)
