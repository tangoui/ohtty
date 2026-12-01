package window

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/tangoui/ohssh/internal/agent"
	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
)

type chatContextView struct {
	open, trusted bool
	text, source  string
	provider      agent.ID
}

func chatContextDraft(source, selection string) string {
	selection = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return -1
		}
		return r
	}, selection)
	const maxRunes = 12000
	text := []rune(strings.TrimSpace(selection))
	if len(text) > maxRunes {
		text = append(text[:maxRunes], []rune("\n…（已截断）")...)
	}
	if len(text) == 0 {
		return ""
	}
	return fmt.Sprintf("来源：%s\n\n%s", source, string(text))
}

func (v *chatView) restoreChatDraft(conversation model.Conversation) {
	if v.draftLoaded {
		return
	}
	v.draftLoaded = true
	v.savedDraft, v.savedContext = conversation.Draft, conversation.DraftContext
	if v.draftGeneration != 0 {
		return
	}
	v.draft, v.context = conversation.Draft, conversation.DraftContext
	// Older versions put a captured terminal screen directly in the editor.
	if header, body, ok := strings.Cut(v.draft, "\n\n"); v.context == "" && ok && body != "" &&
		strings.HasPrefix(header, "来源：") && (strings.HasSuffix(header, " · 可见输出") || strings.HasSuffix(header, " · 选区")) {
		v.context, v.draft = v.draft, ""
	}
}

func (w *Window) addChatContext(conversation model.Conversation, view *chatView, quoted string) {
	if quoted == "" {
		return
	}
	if view.context != "" {
		view.context += "\n\n"
	}
	view.context += quoted
	view.problem = ""
	w.scheduleChatDraft(conversation, view)
	w.invalidate()
}

func (w *Window) terminalContextQuote(id, source, selection string) (string, bool) {
	selected := strings.TrimSpace(selection) != ""
	if !selected {
		term := w.terms[id]
		if term == nil {
			return "", false
		}
		vt := term.term.Lock()
		screen := vt.Screen()
		_, rows := screen.Size()
		var buffer strings.Builder
		for row := 0; row < rows; row++ {
			for _, cell := range screen.BufferLine(screen.ScrollbackLen() + row).Cells {
				if cell.Rune != 0 {
					buffer.WriteRune(cell.Rune)
				} else if cell.Width != 0 {
					buffer.WriteByte(' ')
				}
			}
			buffer.WriteByte('\n')
		}
		term.term.Unlock()
		selection = buffer.String()
		source += " · 可见输出"
	} else {
		source += " · 选区"
	}
	text := chatContextDraft(source, selection)
	return text, text != ""
}

func (w *Window) openChatContext(source, text string) {
	if text == "" {
		return
	}
	w.chatContext = chatContextView{open: true, provider: "codex", source: source, text: text}
	w.invalidate()
}

func (w *Window) renderChatContext(c *ui.Context) {
	view := &w.chatContext
	if !view.open {
		return
	}
	modal := ui.Modal(c, &view.open, "终端上下文").OkText("放入聊天草稿").CancelText("取消").Width(650)
	modal.Body(func() {
		ui.Column(c, func() {
			ui.Text(c, view.source).Secondary()
			ui.TextArea(c, &view.text).A11yLabel("上下文预览").Rows(8)
			ui.Row(c, func() {
				for _, id := range []agent.ID{"codex", "claude"} {
					item, _ := agent.Lookup(id)
					label := item.Name
					if view.provider == id {
						label = "✓ " + label
					}
					if ui.Button(c, label).Small().Clicked() {
						view.provider = id
					}
				}
			}, layout.Gap(8))
			if view.provider == "claude" {
				ui.Checkbox(c, "确认允许 Claude 在此目录运行", &view.trusted)
			}
		}, layout.Gap(8))
	})
	if modal.Ok() {
		if strings.TrimSpace(view.text) == "" || view.provider == "claude" && !view.trusted {
			view.open = true
			return
		}
		draft := view.text
		w.call(ipc.Control{Op: "chatCreate", SessionID: w.view.session, PaneID: w.recentTerminalPane(), Dir: w.defaultDirectory(),
			Chat: ipc.ChatRequest{AgentID: view.provider, Trusted: view.trusted}}, func(result ipc.Result) { w.openDraftChat(result, draft) })
	}
}

func (w *Window) openDraftChat(result ipc.Result, draft string) {
	w.showSession(result.SessionID)
	if tab := w.state.Session(result.SessionID).Tab(result.TabID); tab != nil {
		if draft != "" {
			view := w.chatView(tab.ConversationID)
			w.addChatContext(w.state.Conversations[tab.ConversationID], view, draft)
		}
		w.selectTab(tab.ID)
	}
}

func (w *Window) forkFromChat(view *chatView, conversation model.Conversation, contextOnly bool) {
	draft := ""
	if contextOnly {
		draft = chatForkDraft(view)
	}
	w.operateChat(view, conversation, "chatFork", ipc.ChatRequest{ContextOnly: contextOnly}, func(result ipc.Result) { w.openDraftChat(result, draft) })
}

func chatForkDraft(view *chatView) string {
	var body strings.Builder
	for _, event := range view.rows[max(0, len(view.rows)-15):] {
		if event.Role == "assistant" || event.Role == "user" {
			fmt.Fprintf(&body, "%s: %s\n", event.Role, event.Text)
		}
	}
	return chatContextDraft("原对话", body.String())
}
