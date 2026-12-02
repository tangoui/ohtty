package window

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
)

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
		text = append(text[:maxRunes], []rune("\n"+i18n.Text("chat.contextTruncated"))...)
	}
	if len(text) == 0 {
		return ""
	}
	return i18n.Text("chat.contextSourcePrefix") + source + "\n\n" + string(text)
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
		source = i18n.Text("chat.visibleOutput", "source", source)
	} else {
		source = i18n.Text("chat.selection", "source", source)
	}
	text := chatContextDraft(source, selection)
	return text, text != ""
}

func (w *Window) chatDirectoryTrusted(directory string) bool {
	if w.agentPicker.trusted && w.agentPicker.scope.Directory == directory {
		return true
	}
	for _, conversation := range w.state.Conversations {
		if agent.ChatNeedsTrust(conversation.Key.AgentID) && conversation.CWD == directory && conversation.Trusted {
			return true
		}
	}
	return false
}

func (w *Window) openChatContext(provider agent.ID, pane, directory, draft, quoted string) {
	if !w.chatPickerCapable(provider) {
		provider = w.lastAgentChoice("local").AgentID
		if !w.chatPickerCapable(provider) {
			provider = "codex"
		}
	}
	if directory == "" {
		directory = w.defaultDirectory()
	}
	sessionID := w.view.session
	if current := w.state.Session(sessionID); current != nil && current.HostID != "local" {
		sessionID, pane, directory = "", "", w.home
	}
	w.call(ipc.Control{Op: "chatCreate", SessionID: sessionID, PaneID: pane, Dir: directory,
		Chat: ipc.ChatRequest{AgentID: provider, Trusted: agent.ChatNeedsTrust(provider) && w.chatDirectoryTrusted(directory),
			DeferTrust: true, Text: draft, Context: quoted}}, func(result ipc.Result) { w.openDraftChat(result, "") })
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
	return chatContextDraft(i18n.Text("chat.originalConversation"), body.String())
}

func (w *Window) forkTerminalConversation(request ipc.Control) {
	request.Op = "terminalFork"
	w.callWithCodexIdentification(request, func(result ipc.Result) {
		w.activateTabLocally(result.TabID)
		w.setPane(result.PaneID)
	})
}
