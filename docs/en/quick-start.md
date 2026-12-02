# Quick start

## Install

Check [GitHub Releases](https://github.com/tangoui/ohtty/releases) for downloadable builds. If no installers are listed, follow the [source build instructions](./development). macOS is the primary development platform. Linux and Windows build, and real-desktop testing is planned.

## First launch

1. On macOS, open the app in Finder. To receive system notifications, request access in **设置 → 权限** (Settings → Permissions).
2. To start the background helper at sign-in, enable the login option under **设置 → 通用** (Settings → General) and allow the background item in macOS as prompted. [macOS permissions](./guide/settings#macos-permissions)
3. Choose **新建会话** (New session) in the sidebar. Pick a project directory and a shell or installed agent. Sign in through the provider CLI where required.
4. Press ⌘D or ⌘⇧D to split left/right or top/bottom. Drag the divider to resize. Open the menu next to the plus in the tab bar to add another tool to the same session.

![New-tab picker for shells and installed agents](/screenshots/agent-picker.webp)

You can close the window while work runs. When you reopen ohtty, select the same session in the sidebar. [Sessions and splits](./guide/sessions)
