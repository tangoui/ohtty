package daemon

import (
	"context"
	"os"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/sys/pty"
)

// Helpers that only tests call; the app uses the variants they wrap.

func saveWorkspaceDocument(ctx context.Context, root *os.Root, raw, revision string, data []byte) (ipc.FilePreview, bool, error) {
	return saveWorkspaceDocumentIdentity(ctx, root, raw, revision, data, "", nil)
}

func createWorkspaceDocument(ctx context.Context, root *os.Root, raw []byte, data []byte) (ipc.FilePreview, error) {
	return createWorkspaceDocumentIdentity(ctx, root, raw, data, nil)
}

func (repo gitRepository) commits(ctx context.Context, limit int) ([]ipc.GitCommit, error) {
	page, err := repo.history(ctx, ipc.InspectionRequest{Limit: limit})
	return page.Commits, err
}

func discoverRepositories(ctx context.Context, root *os.Root, ignored []string, progress func(ipc.GitRepositoryEntry)) ipc.GitDiscovery {
	return discoverRepositoriesSkipping(ctx, root, ignored, nil, progress)
}

func commandOptions(dir string, command model.Command) (pty.Options, string, error) {
	return commandOptionsWithPath(dir, command, "")
}

func handoffPaneIdentity(pane model.Pane) (model.ConversationKey, error) {
	if !terminalWriterReleased(pane) {
		return model.ConversationKey{}, i18n.NewError("backend.exitAgentBeforeContinue")
	}
	return terminalConversationIdentity(pane)
}

func (d *Daemon) publishAttention(event model.AttentionEvent) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.publishAttentionLocked(event)
}

func (t *terminal) enqueueAI(data []byte, command string) (uint64, string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.enqueueAILocked(data, command)
}

func (state *aiTerminalState) latest() aiCommand {
	if len(state.recent) == 0 {
		return aiCommand{}
	}
	return state.recent[len(state.recent)-1]
}
