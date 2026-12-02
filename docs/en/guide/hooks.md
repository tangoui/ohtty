# Notification hooks

Open **设置 → 钩子** (Settings → Hooks) to choose how Claude Code and Codex load notification hooks.

- **Per-launch hooks** load the built-in hooks for supported agents started by ohtty and leave the provider's global configuration alone.
- **Global hooks** offer a diff preview before installation. Confirm the preview to back up the original configuration and add the hooks while retaining existing entries. If Codex prompts for trust, review and trust the command in the provider CLI under **/hooks**.

![Hook configuration diff preview before installation](/screenshots/hooks.webp)

If the notification command stops working or another tool rewrites the configuration, run the hook health check. To remove the hooks, review the removal preview and confirm the changes. [Agent and command alerts](./attention)
