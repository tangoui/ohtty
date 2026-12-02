package window

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/sys/dialog"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/layout"
	"github.com/tangoui/tango/ui/text"
	"github.com/tangoui/tango/ui/theme"
)

type chatView struct {
	draft, problem                         string
	savedDraft                             string
	context, savedContext                  string
	draftLoaded                            bool
	draftGeneration                        uint64
	pendingDrafts                          map[string]string
	cursor                                 uint64
	rows                                   []agent.ChatEvent
	host                                   *ipc.ChatHostSnapshot
	loading, sending                       bool
	next                                   time.Time
	answers                                map[string]*string
	answerChoices                          map[string]*[]string
	images                                 []string
	expandedTools                          map[string]bool
	notice, noticeID, noticeDetail         string
	noticeOpen                             bool
	contextOpen                            bool
	composer                               composerView
	focusComposer, composerFocused, submit bool
	title                                  string
	handoffCandidates                      []ipc.ChatCandidate
	handoffCandidatesOpen                  bool
	terminalHistory                        []agent.ChatEvent
	terminalCursor                         uint64
	terminalHistoryLoaded                  bool
	terminalHistoryProblem                 string
	terminalHistoryID                      string
}

func (w *Window) chatView(id string) *chatView {
	if w.chats == nil {
		w.chats = make(map[string]*chatView)
	}
	if w.chats[id] == nil {
		w.chats[id] = &chatView{answers: make(map[string]*string), answerChoices: make(map[string]*[]string), expandedTools: make(map[string]bool)}
	}
	return w.chats[id]
}

func (w *Window) fetchChat(conversation model.Conversation, view *chatView) {
	if w.client == nil || view.loading || time.Now().Before(view.next) {
		return
	}
	view.loading = true
	remote := w.client
	after := view.cursor
	if view.terminalHistoryID != conversation.Key.NativeID {
		view.terminalHistoryID = conversation.Key.NativeID
		view.terminalHistory, view.terminalCursor = nil, 0
		view.terminalHistoryLoaded = false
	}
	terminalAfter := view.terminalCursor
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 3*time.Second)
		defer cancel()
		result, err := remote.Chat(ctx, "chatHistory", ipc.ChatRequest{ConversationID: conversation.ID, After: after, TerminalAfter: terminalAfter}, "")
		w.post(func() {
			view.loading = false
			if remote != w.client {
				return
			}
			if err != nil {
				view.problem = err.Error()
			} else if result.Chat != nil {
				view.restoreChatDraft(result.Chat.Conversation)
				view.merge(result.Chat.Events)
				view.host = result.ChatHost
				if result.Chat.Conversation.Owner.Surface == "terminal" {
					view.terminalHistoryLoaded = true
					view.terminalHistoryProblem = result.Chat.TerminalProblem
					view.mergeTerminalHistory(result.Chat.TerminalEvents)
				}
				if result.Chat.More || result.Chat.TerminalMore {
					view.next = time.Time{}
					return
				}
				if view.host == nil && view.draft == "" && len(view.pendingDrafts) == 1 {
					for _, draft := range view.pendingDrafts {
						view.draft = draft
					}
				}
			}
			view.next = time.Now().Add(450 * time.Millisecond)
			time.AfterFunc(480*time.Millisecond, func() {
				w.post(func() {
					session := w.state.Session(w.view.session)
					if tab := w.currentTab(session); tab != nil && tab.ConversationID == conversation.ID {
						w.invalidate()
					}
				})
			})
		})
	}()
}
func (w *Window) operateChat(view *chatView, conversation model.Conversation, operation string, request ipc.ChatRequest, done func(ipc.Result)) {
	if view.sending || w.client == nil {
		return
	}
	view.sending = true
	view.problem = ""
	request.ConversationID, request.Generation = conversation.ID, conversation.Owner.Generation
	remote := w.client
	sessionID := w.view.session
	go func() {
		timeout := 22 * time.Second
		if operation == "chatWake" || operation == "chatSend" {
			timeout = 40 * time.Second
		}
		ctx, cancel := context.WithTimeout(w.ctx, timeout)
		defer cancel()
		result, err := remote.Chat(ctx, operation, request, sessionID)
		w.post(func() {
			view.sending = false
			view.next = time.Time{}
			if w.client != remote {
				return
			}
			if err != nil {
				view.problem = err.Error()
				return
			}
			if result.State != nil {
				w.update(*result.State)
			}
			if done != nil {
				done(result)
			}
		})
	}()
}

func (w *Window) scheduleChatDraft(conversation model.Conversation, view *chatView) {
	view.draftGeneration++
	version := view.draftGeneration
	time.AfterFunc(400*time.Millisecond, func() {
		w.post(func() {
			if view.draftGeneration != version || w.client == nil || view.savedDraft == view.draft && view.savedContext == view.context {
				return
			}
			remote := w.client
			draft, quoted := view.draft, view.context
			go func() {
				ctx, cancel := context.WithTimeout(w.ctx, 3*time.Second)
				defer cancel()
				_, err := remote.Chat(ctx, "chatDraft", ipc.ChatRequest{ConversationID: conversation.ID, Text: draft, Context: quoted}, "")
				w.post(func() {
					if err == nil && view.draftGeneration == version {
						view.savedDraft = draft
						view.savedContext = quoted
					}
				})
			}()
		})
	})
}

func (w *Window) pickChatImage(view *chatView) {
	if w.manager == nil {
		return
	}
	w.manager.app.Post(func() {
		paths, err := dialog.Open(w.manager.app, dialog.FileOptions{Parent: w.surface, Title: "添加图片"})
		if err == nil && len(paths) > 0 && filepath.IsAbs(paths[0]) {
			view.images = append(view.images, paths[0])
			w.invalidate()
		}
	})
}

func (w *Window) pickChatReference(conversation model.Conversation, view *chatView) {
	if w.manager == nil {
		return
	}
	w.manager.app.Post(func() {
		paths, err := dialog.Open(w.manager.app, dialog.FileOptions{Parent: w.surface, Title: "引用工作区文件", Directory: conversation.CWD})
		if err != nil || len(paths) == 0 {
			return
		}
		relative, err := filepath.Rel(conversation.CWD, paths[0])
		if err != nil || !filepath.IsLocal(relative) {
			view.problem = "请选择当前工作目录中的文件"
			w.invalidate()
			return
		}
		root, err := os.OpenRoot(conversation.CWD)
		if err != nil {
			view.problem = err.Error()
			w.invalidate()
			return
		}
		defer root.Close()
		info, err := root.Stat(relative)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<10 {
			view.problem = "请选择不超过 16 KiB 的普通文本文件"
			w.invalidate()
			return
		}
		file, err := root.Open(relative)
		if err != nil {
			view.problem = err.Error()
			w.invalidate()
			return
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, 16<<10+1))
		if err != nil || len(data) > 16<<10 || strings.ContainsRune(string(data), 0) {
			view.problem = "无法读取文本文件"
			w.invalidate()
			return
		}
		w.addChatContext(conversation, view, chatContextDraft("@"+filepath.ToSlash(relative), string(data)))
	})
}

func (w *Window) renderChatRequest(c *ui.Context, view *chatView, conversation model.Conversation, event agent.ChatEvent) {
	background, border := theme.Hex("#fff6e7"), theme.Hex("#f3c27a")
	if c.Theme.Dark {
		background, border = theme.Hex("#362817"), theme.Hex("#815b2e")
	}
	ui.Column(c, func() {
		if event.Kind == "approval" {
			provider, _ := agent.Lookup(conversation.Key.AgentID)
			ui.Text(c, provider.Name+" 请求批准").Weight(text.Semibold)
			ui.RichText(c, ui.Span{Text: event.Text, Mono: true}).Size(12).Pre().Layout(layout.PadVH(5, 8))
		} else {
			ui.Text(c, event.Text).Weight(text.Semibold)
		}
		if event.Kind == "question" {
			for _, question := range event.Questions {
				key := event.Request + ":" + question.ID
				if view.answers[key] == nil {
					view.answers[key] = new(string)
					view.answerChoices[key] = new([]string)
				}
				ui.Key(c, key, func() {
					ui.Text(c, question.Text).Secondary()
					options := ui.Opts(question.Options...)
					switch {
					case len(options) == 0:
						ui.Input(c, view.answers[key]).A11yLabel("回答 " + question.Text).Placeholder("输入答案")
					case question.Multiple:
						ui.CheckboxGroup(c, view.answerChoices[key], options).A11yLabel(question.Text)
					default:
						ui.RadioGroup(c, view.answers[key], options).Vertical().A11yLabel(question.Text)
					}
				})
			}
			if ui.Button(c, "提交回答").Small().Disabled(view.sending).Clicked() {
				answers := make(map[string][]string)
				for _, question := range event.Questions {
					value := *view.answers[event.Request+":"+question.ID]
					if question.Multiple {
						answers[question.ID] = append([]string(nil), (*view.answerChoices[event.Request+":"+question.ID])...)
					} else if strings.TrimSpace(value) != "" {
						answers[question.ID] = []string{value}
					}
				}
				w.operateChat(view, conversation, "chatAnswer", ipc.ChatRequest{RequestID: event.Request, Decision: "allow", Answers: answers}, nil)
			}
			return
		}
		ui.Row(c, func() {
			for _, choice := range event.Choices {
				label := map[string]string{"allow": "批准", "deny": "拒绝", "accept": "批准", "decline": "拒绝", "acceptForSession": "本次会话都批准", "cancel": "取消"}[choice]
				if label == "" {
					label = fmt.Sprint(choice)
				}
				button := ui.Button(c, label).Small().Disabled(view.sending)
				if choice == "accept" || choice == "allow" {
					button.Primary()
				} else if c.Theme.Dark {
					button.Ghost()
				}
				if button.Clicked() {
					w.operateChat(view, conversation, "chatAnswer", ipc.ChatRequest{RequestID: event.Request, Decision: choice}, nil)
				}
			}
		}, layout.Gap(5))
	}, layout.Gap(8), layout.PadVH(10, 13)).Bg(background).Border(1, border).Radius(10)
}
