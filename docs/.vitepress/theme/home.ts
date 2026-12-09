import claude from '../../../internal/core/agent/assets/icons/claudecode-color-dark@2x.png'
import codex from '../../../internal/core/agent/assets/icons/codex-color-dark@2x.png'
import gemini from '../../../internal/core/agent/assets/icons/geminicli-color-dark@2x.png'
import qwen from '../../../internal/core/agent/assets/icons/qwen-color-dark@2x.png'
import kimi from '../../../internal/core/agent/assets/icons/kimi-color-dark@2x.png'
import copilot from '../../../internal/core/agent/assets/icons/githubcopilot-dark@2x.png'
import cursor from '../../../internal/core/agent/assets/icons/cursor-dark@2x.png'
import opencode from '../../../internal/core/agent/assets/icons/opencode-dark@2x.png'

export const agents = [
  { name: 'Claude Code', icon: claude },
  { name: 'Codex', icon: codex },
  { name: 'Gemini CLI', icon: gemini },
  { name: 'Qwen Code', icon: qwen },
  { name: 'Kimi', icon: kimi },
  { name: 'Copilot', icon: copilot },
  { name: 'Cursor Agent', icon: cursor },
  { name: 'OpenCode', icon: opencode },
]

export const copy = {
  zh: {
    hero: {
      title: '轻量级 Agent 平台',
      highlight: '任何 Agent，一个终端',
      description: '不绑定任何一家 AI。Claude Code、Codex、Gemini CLI、OpenCode 等命令行 Agent 都能接进来：谁在等你立刻提醒，终端和聊天共用同一个对话，关窗口、升级都不会中断。',
      screenshot: 'ohtty 深色工作区，Claude Code、Codex 和 Shell 在三个分屏中并行运行',
      download: '下载 macOS 版',
      start: '快速开始',
      build: '或从源码构建',
    },
    tools: '开箱即用，已适配 45 个编程 Agent',
    moreTools: '另有 37 个工具',
    features: '功能',
    docs: '文档',
    feedback: '反馈',
  },
  en: {
    hero: {
      title: 'A lightweight agent platform.',
      highlight: 'Any agent. One terminal.',
      description: 'Bring any CLI coding agent — Claude Code, Codex, Gemini CLI, OpenCode and more. Get notified when one needs you, continue the same conversation in terminal or chat, and keep every session alive through window close and upgrades.',
      screenshot: 'ohtty’s dark workspace with Claude Code, Codex, and a shell running in three splits',
      download: 'Download for macOS',
      start: 'Quick start',
      build: 'Or build from source',
    },
    tools: 'Works out of the box with 45 coding agents',
    moreTools: '37 more tools',
    features: 'Features',
    docs: 'Docs',
    feedback: 'Feedback',
  },
}

export const showcases = [
  {
    image: 'splits.webp',
    width: 2280,
    height: 1440,
    zh: {
      label: '需要处理',
      title: ['Agent 停下来等你，', '不再错过'],
      description: '审批、提问、跑完，侧栏「需要处理」置顶，点一下系统通知就跳回对应分屏。本地和 SSH 命令跑完或失败也会提醒。',
      screenshot: '侧栏「需要处理」置顶显示 Claude Code 正在等待回答',
    },
    en: {
      label: 'Needs attention',
      title: ['When an agent needs you,', 'you’ll know'],
      description: 'Approvals, questions, and completed tasks rise to the top of the sidebar. Click a system notification to jump to the right pane. Get alerts when local or SSH commands finish or fail.',
      screenshot: 'Claude Code waiting for an answer at the top of the Needs Attention sidebar group',
    },
  },
  {
    image: 'chat-models.webp',
    width: 2280,
    height: 1440,
    zh: {
      label: '终端 ⇄ 聊天',
      title: ['同一个对话，', '两种用法'],
      description: '终端里跑着的 Claude Code、Codex，切到聊天就用同一个对话 ID 接着聊。在分屏里原地切换，一键分叉。模型、思考强度、快速模式随手换。',
      screenshot: 'Codex 聊天分屏打开模型和思考强度菜单',
    },
    en: {
      label: 'Terminal ⇄ Chat',
      title: ['One conversation,', 'two ways to work'],
      description: 'Move a running Claude Code or Codex session from terminal to chat and keep the same conversation ID. Switch views in the same pane or fork in one click. Change the model, reasoning effort, or fast mode as you work.',
      screenshot: 'The model and reasoning effort controls open in a Codex chat pane',
    },
  },
  {
    image: 'remote-files.webp',
    width: 2120,
    height: 1200,
    zh: {
      label: '永不中断',
      title: ['关窗口、升级、重启，', '都能接着干'],
      description: '每个终端分屏由独立的 pty-host 持有，关闭窗口或热升级时终端进程继续运行。电脑重启后恢复布局和历史，支持接续的 Agent 可以回到原对话。',
      screenshot: 'ohtty 工作区中的远程文件列表、文件预览和 Shell 分屏',
    },
    en: {
      label: 'Persistent sessions',
      title: ['Close, upgrade, restart.', 'Pick up where you left off.'],
      description: 'Each terminal pane has its own PTY host, keeping the terminal process alive when you close the window or upgrade ohtty. After a system restart, restore the layout and terminal history and resume supported agent conversations.',
      screenshot: 'Remote files, a file preview, and a shell pane in the ohtty workspace',
    },
  },
]

export const features = [
  {
    guide: 'ssh',
    zh: ['SSH 与远程文件', '主机配置、钥匙串、SFTP/FTP/FTPS、端口转发。'],
    en: ['SSH and remote files', 'Host profiles, Keychain, SFTP/FTP/FTPS, and port forwarding.'],
  },
  {
    guide: 'git-files',
    zh: ['Git 与文件', '查看改动、diff 和历史，在文件树中右键操作。'],
    en: ['Git and files', 'Browse changes, diffs, and history, with file actions in the tree’s context menu.'],
  },
  {
    guide: 'chat',
    zh: ['45 个 AI 工具', '用官方图标识别工具，集中检测、安装和更新。'],
    en: ['45 AI tools', 'Recognize tools by their official icons, then detect, install, or update them in one place.'],
  },
  {
    guide: 'sessions',
    zh: ['自由分屏', '拖动调整分屏，双击复位，位置自动记住。'],
    en: ['Flexible splits', 'Drag to resize, double-click to reset, and keep your pane positions.'],
  },
  {
    guide: 'hooks',
    zh: ['安全的钩子', '按次加载，保留全局配置。写入前先预览改动。'],
    en: ['Safe hooks', 'Load hooks per session, keep global settings intact, and preview changes before applying them.'],
  },
  {
    guide: 'settings',
    zh: ['macOS 权限向导', '查看每项权限的用途，一键打开对应的系统设置。'],
    en: ['macOS permissions guide', 'See what each permission does and open the matching system setting in one click.'],
  },
]
