# FAQ

## What happens when I close, quit, or restart?

The standalone PTY hosts keep running when you close the window or quit the window app with ⌘Q. The window and daemon can reattach to the same processes after a hot upgrade. After an OS restart, ohtty starts new processes from the saved layout and directories, replays retained history, and resumes supported agent conversations.

## How do I stop every session?

On macOS, open the ohtty menu-bar menu and choose **彻底退出（结束所有会话）** (Quit and end all sessions). Confirm to stop the live terminal processes and retain the workspace layout.

## Where is my data stored?

The default profile is **~/.ohtty**. Set **--data-dir** to use an isolated profile. The General settings page includes controls for saving and clearing terminal history.

## Why am I missing alerts?

Open **设置 → 提醒** (Settings → Alerts) and check enabled event types, elapsed-time thresholds, and mute settings. On macOS, check system notification permission as well. For Claude Code and Codex, open **设置 → 钩子** (Settings → Hooks) to check the notification command and hook trust. [Notification hooks](./guide/hooks)

## Why can't a terminal switch to chat?

Handoff needs a supported local agent and a recognized provider conversation ID. If the agent is still working or waiting for input, finish the active interaction and retry when prompted. [AI chat and handoff](./guide/chat)
