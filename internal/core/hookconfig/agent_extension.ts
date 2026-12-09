// ohtty-attention: reports this agent's turns, approvals and questions to the
// ohtty pane it runs in. Installed and removed from ohtty's AI tool settings.
import { spawn } from "node:child_process";

export default function (api: any) {
  if (!process.env.OHTTY_PANE_INSTANCE || !process.env.OHTTY_IPC_ENDPOINT) return;
  const agent = OHTTY_AGENT;
  let failed = false;

  const sessionOf = (ctx: any): string => {
    try {
      return String(ctx?.sessionManager?.getSessionId?.() ?? "");
    } catch {
      return "";
    }
  };
  // Handlers are awaited, so the report is handed to a child and never waited on.
  const send = (name: string, ctx: any, extra: Record<string, unknown> = {}) => {
    try {
      const child = spawn(OHTTY_EXECUTABLE, ["notify", agent], {
        stdio: ["pipe", "ignore", "ignore"],
        windowsHide: true,
      });
      child.on("error", () => {});
      child.stdin.on("error", () => {});
      child.stdin.end(JSON.stringify({ hook_event_name: name, session_id: sessionOf(ctx), ...extra }));
    } catch {}
  };
  const settle = (ctx: any) => {
    send(failed ? "StopFailure" : "Stop", ctx);
    failed = false;
  };

  api.on("session_start", (_event: any, ctx: any) => send("SessionStart", ctx));
  api.on("input", (event: any, ctx: any) => {
    failed = false;
    if (event?.source !== "extension") send("UserPromptSubmit", ctx);
  });
  api.on("message_end", (event: any) => {
    if (event?.message?.role === "assistant" && event.message.stopReason === "error") failed = true;
  });

  if (agent === "omp") {
    api.on("tool_approval_requested", (event: any, ctx: any) =>
      send("PermissionRequest", ctx, {
        session_id: event?.sessionId || sessionOf(ctx),
        tool_use_id: event?.toolCallId ?? "",
        tool_name: event?.toolName ?? "",
      }));
    api.on("tool_approval_resolved", (event: any, ctx: any) =>
      send("PostToolUse", ctx, { session_id: event?.sessionId || sessionOf(ctx) }));
    api.on("tool_execution_start", (event: any, ctx: any) => {
      if (event?.toolName === "ask") send("Question", ctx);
    });
    api.on("tool_execution_end", (event: any, ctx: any) => {
      if (event?.toolName === "ask") send("QuestionAnswered", ctx);
    });
    api.on("agent_end", (event: any, ctx: any) => {
      if (!event?.willContinue) settle(ctx);
    });
  } else {
    // Pi has no tool approval; extensions' dialogs are its questions.
    api.on("ui_prompt_start", (event: any, ctx: any) => send("Question", ctx, { message: event?.title ?? "" }));
    api.on("ui_prompt_end", (_event: any, ctx: any) => send("QuestionAnswered", ctx));
    api.on("agent_settled", (event: any, ctx: any) => {
      if (event?.aborted) {
        failed = false;
        return;
      }
      settle(ctx);
    });
  }
}
