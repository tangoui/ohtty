# AI chat and handoff

Select a supported local agent in the tab picker and choose chat. To continue an existing conversation, use the terminal/chat control on the tab or split. Handoff keeps the provider conversation ID and leaves adjacent splits running. If the agent is working or waiting for input, finish the current interaction before retrying.

Choose **分叉对话** (Fork conversation) in the conversation menu to start a new branch from the current conversation. Forking requires provider support and a recognized conversation ID. Check **设置 → AI 工具** (Settings → AI Tools) for handoff and fork support.

## Composer

Open the model picker to choose a model and the available reasoning effort or speed. The permissions button lists modes supported by the provider. The app asks you to confirm permission changes where required. You can also attach selected output from a terminal or Git view as context.

![Conversation, composer, and model picker](/screenshots/chat-models.webp)

## Manage agent CLIs

**设置 → AI 工具** (Settings → AI Tools) lists local tools and versions. Connect over SSH to view tools on that host. Supported install and update actions show the command before running, and output appears in a dedicated operation tab.

![AI Tools settings showing versions and actions](/screenshots/agent-tools.webp)
