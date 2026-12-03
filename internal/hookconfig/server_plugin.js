// ohtty-attention: reports this agent's turns, approvals and questions to the
// ohtty pane it runs in. Installed and removed from ohtty's AI tool settings.
import { spawn } from "node:child_process";

const events = {
  "session.idle": "Stop",
  "session.error": "StopFailure",
  "permission.asked": "PermissionRequest",
  "permission.updated": "PermissionRequest",
  "permission.replied": "PostToolUse",
  "question.asked": "Question",
  "question.replied": "QuestionAnswered",
  "question.rejected": "QuestionAnswered",
  "session.created": "SessionStart",
};

const errorText = (error) => error?.data?.message ?? error?.message ?? error?.name ?? "";

export const OhttyAttention = async () => {
  if (!process.env.OHTTY_PANE_INSTANCE || !process.env.OHTTY_IPC_ENDPOINT) return {};
  return {
    event: async ({ event }) => {
      const name = events[event?.type];
      if (!name) return;
      const data = event.properties ?? {};
      const info = data.info ?? {};
      // Child sessions belong to subagents, not to the user's conversation.
      if (info.parentID) return;
      try {
        const child = spawn(OHTTY_EXECUTABLE, ["notify", OHTTY_AGENT], {
          stdio: ["pipe", "ignore", "ignore"],
          windowsHide: true,
        });
        child.on("error", () => {});
        child.stdin.on("error", () => {});
        child.stdin.end(JSON.stringify({
          hook_event_name: name,
          session_id: data.sessionID ?? info.id ?? "",
          tool_name: data.permission ?? data.type ?? "",
          message: data.title ?? data.questions?.[0]?.question ?? "",
          error: errorText(data.error),
        }));
      } catch {}
    },
  };
};
