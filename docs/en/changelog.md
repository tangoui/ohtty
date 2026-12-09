# Changelog

Development milestones drawn from Git history. Downloadable versions are listed on [GitHub Releases](https://github.com/tangoui/ohtty/releases).

## 2026-12-09

- Released 0.1.6: relicensed under MIT and reorganized the source tree, with no functional changes.

## 2026-12-07

- Released 0.1.5: fixed garbled mouse reports in terminals restored after a computer restart.
- Released 0.1.4: the Git changes list, file tree, and open files update automatically as local files change.
- Released 0.1.3: a select-all checkbox in the Git changes list stages or unstages every change at once.
- Released 0.1.2: URLs, file paths, and image paths in terminals and chat open with a click.

## 2026-12-04

- From 0.1.1, packages are split by system and chip: separate Apple silicon and Intel macOS builds, plus a new Windows arm64 installer.
- Released the first version, 0.1.0, with macOS, Windows, and Linux (deb and tar.gz) packages.
- Aligned agent alert hooks with each agent's real events, making completion, question, and error alerts more accurate for Cursor, Copilot, Qwen Code, Kiro, and Grok.

## 2026-12-02

- Unified terminal and chat entry points in session tabs and added in-place agent handoff within a split.
- Added provider-supported models, reasoning effort, speed, and permissions to the chat composer, plus native conversation forking.
- Added official agent icons to the picker, with SSH hosts and remote actions available there.
- Refined the host drawer, sidebar, and split dividers and made dialogs adapt to window size.
- Added retries in the original tool tab and routed notification clicks to the corresponding terminal or chat.
- Added a macOS Permissions page with background helper status and links to the corresponding system settings.

## 2026-12-01

- Renamed the app to ohtty, added live-session migration, and added terminal color-scheme imports.
- Kept PTY hosts live across daemon restarts and added saved-history replay and workspace recovery after OS restarts.
- Added Git diffs, file previews, SSH profiles, remote files, and port forwarding.

## 2026-11-30

- Introduced local terminals, splits, a session sidebar, and agent alerts.

[Full Git history](https://github.com/tangoui/ohtty/commits/main/)
