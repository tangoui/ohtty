package window

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent"
	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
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
	historyReady                           bool
	historyClient                          *client.Client
	historyOwner                           model.ConversationOwner
	historyMisses                          int
	next                                   time.Time
	answers                                map[string]*string
	answerChoices                          map[string]*[]string
	images                                 []string
	expandedTools                          map[string]bool
	linkedText                             map[string][2]string // event ID: source, linkified Markdown
	notice, noticeID, noticeDetail         string
	noticeOpen                             bool
	contextOpen                            bool
	composer                               composerView
	focusComposer, composerFocused, submit bool
	title                                  string
	handoffCandidates                      []ipc.ChatCandidate
	handoffCandidatesOpen                  bool
	handoffProblem                         string
	handoffAuthRequired                    bool
	retryTerminal                          bool
}

// Keep message keys until render time. Raw diagnostics from the daemon and
// underlying tools are already text and may be shown as received.
const chatProblemKeyPrefix = "\x00"

func localizedChatProblem(key string) string {
	return chatProblemKeyPrefix + key
}

func chatProblemText(problem string) string {
	if key, ok := strings.CutPrefix(problem, chatProblemKeyPrefix); ok {
		return i18n.Text(key)
	}
	return problem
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
	if w.client == nil || view.loading {
		return
	}
	if view.historyClient != w.client || view.historyOwner != conversation.Owner {
		view.historyClient, view.historyOwner = w.client, conversation.Owner
		view.historyMisses = 0
		view.next = time.Time{}
	}
	if view.historyMisses >= maxChatHistoryMisses || time.Now().Before(view.next) {
		return
	}
	view.loading = true
	remote := w.client
	after := view.cursor
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 3*time.Second)
		defer cancel()
		result, err := remote.Chat(ctx, "chatHistory", ipc.ChatRequest{ConversationID: conversation.ID, After: after}, "")
		w.post(func() {
			view.loading = false
			if remote != w.client || w.state.Conversations[conversation.ID].Owner != conversation.Owner {
				return
			}
			view.historyReady = true
			if err != nil {
				view.problem = err.Error()
			} else if result.Chat != nil && result.Chat.Conversation.Owner == conversation.Owner {
				view.restoreChatDraft(result.Chat.Conversation)
				view.merge(result.Chat.Events)
				if result.ChatHost != nil {
					view.host = result.ChatHost
					view.historyMisses = 0
				}
				if result.Chat.More {
					view.next = time.Time{}
					return
				}
			}
			if result.ChatHost == nil {
				view.historyMisses++
				// Keep the controls in place if a live host misses one snapshot.
				if view.historyMisses >= 2 {
					view.host = nil
				}
			}
			if view.host == nil && view.draft == "" && len(view.pendingDrafts) == 1 {
				for _, draft := range view.pendingDrafts {
					view.draft = draft
				}
			}
			if view.historyMisses >= maxChatHistoryMisses {
				return
			}
			delay := chatHistoryDelay(view.historyMisses)
			view.next = time.Now().Add(delay)
			next := view.next
			time.AfterFunc(delay, func() {
				w.manager.app.Post(func() {
					if w.ctx.Err() != nil || w.client != remote || view.next != next {
						return
					}
					session := w.state.Session(w.view.session)
					if tab := w.currentTab(session); tab != nil && chatVisibleInTab(tab, conversation.ID) {
						w.invalidate()
					}
				})
			})
		})
	}()
}

// Allow an ACP handshake to finish before giving up on a missing host.
const maxChatHistoryMisses = 8

func chatHistoryDelay(misses int) time.Duration {
	return min(450*time.Millisecond<<misses, 8*time.Second)
}

func chatVisibleInTab(tab *model.Tab, id string) bool {
	if tab.ConversationID == id {
		return true
	}
	for _, pane := range tab.Panes {
		if pane.ChatOpen && pane.ConversationID == id {
			return true
		}
	}
	return false
}

func (w *Window) operateChat(view *chatView, conversation model.Conversation, operation string, request ipc.ChatRequest, done func(ipc.Result)) {
	if view.sending || w.client == nil {
		return
	}
	view.sending = true
	view.problem = ""
	view.retryTerminal = false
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
			view.historyMisses = 0
			if w.client != remote {
				return
			}
			if err != nil {
				view.problem = err.Error()
				view.retryTerminal = operation == "chatToTerminal"
				return
			}
			if result.State != nil {
				w.update(*result.State)
			}
			if operation == "chatWake" && result.ChatHost != nil {
				view.host = result.ChatHost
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
		paths, err := dialog.Open(w.manager.app, dialog.FileOptions{Parent: w.surface, Title: i18n.Text("chat.addImage")})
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
		paths, err := dialog.Open(w.manager.app, dialog.FileOptions{Parent: w.surface, Title: i18n.Text("chat.quoteWorkspaceFile"), Directory: conversation.CWD})
		if err != nil || len(paths) == 0 {
			return
		}
		relative, err := filepath.Rel(conversation.CWD, paths[0])
		if err != nil || !filepath.IsLocal(relative) {
			view.problem = localizedChatProblem("chat.pickWorkspaceFile")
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
			view.problem = localizedChatProblem("chat.pickSmallTextFile")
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
			view.problem = localizedChatProblem("chat.readFileFailed")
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
			ui.Text(c, i18n.Text("chat.approvalRequest", "agent", provider.Name)).Weight(text.Semibold)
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
						ui.Input(c, view.answers[key]).A11yLabel(i18n.Text("chat.answerLabel", "question", question.Text)).Placeholder(i18n.Text("chat.answerPlaceholder"))
					case question.Multiple:
						ui.CheckboxGroup(c, view.answerChoices[key], options).A11yLabel(question.Text)
					default:
						ui.RadioGroup(c, view.answers[key], options).Vertical().A11yLabel(question.Text)
					}
				})
			}
			if ui.Button(c, i18n.Text("chat.submitAnswers")).Small().Disabled(view.sending).Clicked() {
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
				label := map[string]string{"allow": i18n.Text("chat.approve"), "deny": i18n.Text("chat.deny"), "accept": i18n.Text("chat.approve"), "decline": i18n.Text("chat.deny"), "acceptForSession": i18n.Text("chat.approveForSession"), "cancel": i18n.Text("chat.cancel")}[choice]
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
