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

    const stop = context.data.on("session.idle", (event) => report("Stop", event.data));
    const ask = context.data.on("permission.asked", (event) => report("PermissionRequest", event.data));
    const reply = context.data.on("permission.replied", (event) => report("PostToolUse", event.data));
    const failed = context.data.on("session.error", (event) => report("StopFailure", event.data));
    return () => {
      stop();
      ask();
      reply();
      failed();
    };
  },
});
