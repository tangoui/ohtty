# Settings and appearance

Press ⌘, or use the sidebar gear menu to open settings. General settings cover the session sidebar, default directory, new-tab behavior, and terminal history. The Keyboard Shortcuts page lists commands and keys.

In Appearance, choose the system, light, or dark theme and adjust terminal font size and colors. Preview a color scheme or create or import your own. An SSH host can use its own scheme. [SSH host settings](./ssh)

![Appearance settings and terminal color scheme preview](/screenshots/appearance.webp)

Pickers, drawers, and other dialogs adapt to the available space as you resize the window. Scroll in the dialog when content extends beyond it.

## macOS permissions

Open **设置 → 权限** (Settings → Permissions) to check notifications, Full Disk Access, external-terminal Automation, and login items. Expand each row for instructions. macOS versions with local-network privacy controls may prompt when you first connect to a local SSH or SFTP host. Keychain may also prompt when you save or use a host password.

If you need Full Disk Access for protected files, follow the instructions to add the background helper, then choose **重启后台服务** (Restart background service). Live terminals stay running. You may need to reopen affected sessions so they inherit the new permission.

![macOS Permissions settings with example statuses](/screenshots/macos-permissions.webp)
