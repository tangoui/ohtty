package window

import (
	"crypto/rand"

	"github.com/tangoui/ohssh/internal/ipc"
	"github.com/tangoui/ohssh/internal/model"
	"github.com/tangoui/tango/ui"
)

func (w *Window) canHandoffChat() bool {
	return w.client != nil && w.client.Welcome.Capabilities&ipc.ChatV1 != 0
}

func (w *Window) confirmTerminalHandoff(pane string) {
	if !w.canHandoffChat() {
		return
	}
	w.chatHandoffPane = pane
	w.chatHandoffOpen = true
	w.invalidate()
}

func (w *Window) terminalHandoffDialog(c *ui.Context) {
	if !w.chatHandoffOpen {
		return
	}
	pane := w.chatHandoffPane
	session := w.state.Session(w.view.session)
	if session == nil || session.Pane(pane) == nil {
		w.chatHandoffOpen = false
		return
	}
	value := session.Pane(pane)
	modal := ui.Modal(c, &w.chatHandoffOpen, "在聊天中继续").OkText("确认并继续").CancelText("取消")
	modal.Body(func() {
		if value.Status == model.Running {
			ui.Text(c, "请先正常退出终端里的 Agent，等分屏显示已退出后再继续。")
			return
		}
		ui.Text(c, "确认信任当前工作目录。聊天将用原来的对话 ID 继续，终端保留为历史。")
	})
	if modal.Ok() {
		if value.Status == model.Running {
			return
		}
		w.call(ipc.Control{Op: "terminalToChat", SessionID: session.ID, PaneID: pane,
			Chat: ipc.ChatRequest{ClientID: rand.Text(), Trusted: true}}, func(result ipc.Result) {
			w.showSession(result.SessionID)
			w.selectTab(result.TabID)
		})
	}
}

func (w *Window) continueChatInTerminal(view *chatView, conversation model.Conversation, tabID string) {
	sessionID := w.view.session
	w.operateChat(view, conversation, "chatToTerminal", ipc.ChatRequest{ClientID: rand.Text(), TabID: tabID}, func(result ipc.Result) {
		w.showSession(sessionID)
		w.selectTab(result.TabID)
		w.setPane(result.PaneID)
	})
}
