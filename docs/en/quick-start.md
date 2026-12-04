# Quick start

## Install

Download the package for your platform from [GitHub Releases](https://github.com/tangoui/ohtty/releases): the `.dmg` for macOS (`arm64` for Apple silicon, `amd64` for Intel), the `-setup.exe` for Windows (`amd64` for x64, `arm64` for ARM devices), the `.deb` for Debian and Ubuntu (`sudo apt install ./<file>.deb`), or the `.tar.gz` for other Linux distributions (unpack it and run `./install.sh`). The Windows installer is unsigned; if SmartScreen warns, choose **More info → Run anyway**. In-app updates are macOS-only for now. You can also follow the [source build instructions](./development).

## First launch

1. On macOS, open the app in Finder. To receive system notifications, request access in **设置 → 权限** (Settings → Permissions).
2. To start the background helper at sign-in, enable the login option under **设置 → 通用** (Settings → General) and allow the background item in macOS as prompted. [macOS permissions](./guide/settings#macos-permissions)
3. Choose **新建会话** (New session) in the sidebar. Pick a project directory and a shell or installed agent. Sign in through the provider CLI where required.
4. Press ⌘D or ⌘⇧D to split left/right or top/bottom. Drag the divider to resize. Open the menu next to the plus in the tab bar to add another tool to the same session.

![New-tab picker for shells and installed agents](/screenshots/agent-picker.webp)

You can close the window while work runs. When you reopen ohtty, select the same session in the sidebar. [Sessions and splits](./guide/sessions)
