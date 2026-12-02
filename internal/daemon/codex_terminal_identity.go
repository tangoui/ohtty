package daemon

import (
	"errors"
	"os"
	"strings"

	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
)

const codexIdentityProblem = "无法确定 Codex 对话。没有找到唯一匹配的已保存记录。"

var errCodexRolloutMissing = errors.New("找不到这段 Codex 对话的已保存记录，请重新识别或从最近对话中选择")

func requireCodexRollout(key model.ConversationKey) error {
	if key.AgentID != "codex" {
		return nil
	}
	file, err := openConversationTranscript(model.Conversation{Key: key})
	if errors.Is(err, os.ErrNotExist) {
		return errCodexRolloutMissing
	}
	if file != nil {
		_ = file.Close()
	}
	return err
}

func codexOperationError(err error) error {
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "no rollout found") {
		return errCodexRolloutMissing
	}
	return err
}

func (d *Daemon) resolveCodexTerminal(pane model.Pane, key model.ConversationKey, cwd, selected string) (string, []ipc.ChatCandidate, error) {
	if selected == "" {
		err := requireCodexRollout(key)
		if err == nil {
			return key.NativeID, nil, nil
		}
		if !errors.Is(err, errCodexRolloutMissing) {
			return "", nil, err
		}
	}
	root, err := chatProviderRoot("codex")
	if err != nil {
		return "", nil, err
	}
	available := terminalChatCandidates(root, "codex", cwd)
	if selected != "" {
		for _, item := range available {
			if item.ID == selected {
				return selected, nil, nil
			}
		}
		return "", nil, errors.New("选中的 Codex 对话已找不到，请重新识别")
	} else {
		if pane.Status == model.Running && !terminalWriterReleased(pane) {
			var status ipc.HostState
			if readHostJSON(hostStatusPath(d.profile, pane.ID), &status) == nil && !status.Exited && !status.Remote {
				if started := foregroundCodexStartedAt(status); !started.IsZero() {
					pane.AgentStartedAt = started
				}
			}
		}
		if id := terminalTranscriptID(pane, available); id != "" {
			return id, nil, nil
		}
	}
	var recent []ipc.ChatCandidate
	for _, item := range available[:min(len(available), 6)] {
		recent = append(recent, item.ChatCandidate)
	}
	return "", recent, nil
}

// Update both references to an identity while the terminal still owns it.
func updateCodexTerminalIdentity(state *model.State, pane *model.Pane, key model.ConversationKey) (bool, error) {
	conversation := state.Conversations[pane.ConversationID]
	owned := conversation.Owner.Surface == "terminal" && conversation.Owner.Instance == pane.ID
	rekey := owned && conversation.Key != key
	if rekey {
		if conversation.Key.AgentID != key.AgentID || conversation.Key.ProfileID != key.ProfileID || conversation.PendingHandoff.ID != "" {
			return false, errors.New("源 Codex 对话状态已变化，请重试")
		}
		if other, _ := findChatTarget(*state, key); other.ID != "" && other.ID != conversation.ID {
			return false, errors.New("选中的 Codex 对话已经在另一处打开")
		}
		conversation.Key = key
		conversation.PendingHandoff = model.Handoff{}
		state.Conversations[conversation.ID] = conversation
	}
	changed := rekey || pane.AgentID != key.NativeID
	pane.AgentID = key.NativeID
	if key.NativeID != "" && pane.AgentProfile == "" {
		pane.AgentProfile = key.ProfileID
		changed = true
	}
	return changed, nil
}
