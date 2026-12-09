import { spawn } from "node:child_process";
import { Plugin } from "@opencode/plugin/tui";

export default Plugin.define({
  id: "ohtty.attention",
  setup(context) {
    if (!process.env.OHTTY_PANE_INSTANCE || !process.env.OHTTY_IPC_ENDPOINT) return;

    const report = (name, { sessionID, id, requestID, action, error }) => {
      const route = context.ui.router.current();
      if (route.type !== "session" || route.sessionID !== sessionID) return;
      const child = spawn(OHTTY_EXECUTABLE, ["notify", OHTTY_AGENT], {
        stdio: ["pipe", "ignore", "ignore"],
        windowsHide: true,
      });
      child.on("error", () => {});
      child.stdin.on("error", () => {});
      child.stdin.end(JSON.stringify({
        hook_event_name: name,
        session_id: sessionID,
        tool_use_id: requestID ?? id,
        tool_name: action,
        error: error?.data?.message ?? error?.message ?? error?.name ?? "",
      }));
    };

    // OpenCode 2.1 ends a turn with session.execution.*; earlier releases
    // sent session.idle and session.error. A turn reports once either way.
    const ended = new Set();
    const finish = (name) => (event) => {
      const id = event.data?.sessionID;
      if (ended.has(id)) return;
      ended.add(id);
      report(name, event.data);
    };
    const subscriptions = [
      context.data.on("session.execution.started", (event) => {
        ended.delete(event.data?.sessionID);
        report("UserPromptSubmit", event.data);
      }),
      context.data.on("session.execution.succeeded", finish("Stop")),
      context.data.on("session.execution.interrupted", finish("Stop")),
      context.data.on("session.execution.failed", finish("StopFailure")),
      context.data.on("session.idle", finish("Stop")),
      context.data.on("session.error", finish("StopFailure")),
      context.data.on("permission.asked", (event) => report("PermissionRequest", event.data)),
      context.data.on("permission.replied", (event) => report("PostToolUse", event.data)),
    ];
    return () => subscriptions.reverse().forEach((off) => off());
  },
});
