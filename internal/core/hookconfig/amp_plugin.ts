// ohtty-attention: reports this agent's turns and approvals to the ohtty
// pane it runs in. Installed and removed from ohtty's AI tool settings.
import { spawn } from "node:child_process";

export const description = "Alerts in ohtty when a turn ends, fails or waits for approval";

export default function (amp: any) {
  if (!process.env.OHTTY_PANE_INSTANCE || !process.env.OHTTY_IPC_ENDPOINT) return;
  // Handlers are awaited, so the report is handed to a child and never waited on.
  const send = (name: string, payload: Record<string, unknown>) => {
    try {
      const child = spawn(OHTTY_EXECUTABLE, ["notify", OHTTY_AGENT], {
        stdio: ["pipe", "ignore", "ignore"],
        detached: true,
        windowsHide: true,
      });
      child.on("error", () => {});
      child.stdin.on("error", () => {});
      child.stdin.end(JSON.stringify({ hook_event_name: name, ...payload }));
      child.unref();
    } catch {}
  };
  const watched = new Set<string>();

  amp.on("session.start", (event: any, ctx: any) => {
    const session_id = String(event?.thread?.id ?? "");
    send("SessionStart", { session_id });
    // A thread waiting for approval has no event of its own; its state does.
    if (watched.has(session_id)) return;
    watched.add(session_id);
    let waiting = false;
    try {
      ctx?.thread?.state?.subscribe?.((state: string) => {
        if (state === "awaiting-approval" && !waiting) send("PermissionRequest", { session_id });
        else if (state !== "awaiting-approval" && waiting) send("PostToolUse", { session_id });
        waiting = state === "awaiting-approval";
      });
    } catch {}
  });
  amp.on("agent.start", (event: any) => {
    send("UserPromptSubmit", { session_id: String(event?.thread?.id ?? "") });
  });
  amp.on("agent.end", (event: any) => {
    if (event?.status === "cancelled") return;
    send(event?.status === "error" ? "StopFailure" : "Stop", { session_id: String(event?.thread?.id ?? "") });
  });
}
