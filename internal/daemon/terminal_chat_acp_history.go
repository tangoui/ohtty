package daemon

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/agent"
	"github.com/tangoui/ohtty/internal/agent/claude"
	"github.com/tangoui/ohtty/internal/childproc"
	"github.com/tangoui/ohtty/internal/envscrub"
	"github.com/tangoui/ohtty/internal/ipc"
	"github.com/tangoui/ohtty/internal/model"
	"go.yaml.in/yaml/v3"
)

func readSessionMetadata(root *os.Root, path string) ([]byte, time.Time, bool) {
	info, err := root.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return nil, time.Time{}, false
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, time.Time{}, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 64<<10))
	return data, info.ModTime(), err == nil
}

func qwenTerminalCandidates(dir, cwd string) []terminalChatCandidate {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	project := filepath.Join("projects", claude.EncodedProject(cwd), "chats")
	entries, _ := fs.ReadDir(root.FS(), filepath.ToSlash(project))
	var result []terminalChatCandidate
	for _, entry := range entries {
		id, found := strings.CutSuffix(entry.Name(), ".runtime.json")
		if !found || !entry.Type().IsRegular() || !agent.ValidSessionID("qwen-code", id) {
			continue
		}
		data, updated, ok := readSessionMetadata(root, filepath.Join(project, entry.Name()))
		var row struct {
			ID      string  `json:"session_id"`
			CWD     string  `json:"work_dir"`
			Started float64 `json:"started_at"`
		}
		if !ok || json.Unmarshal(data, &row) != nil || row.ID != id || !sameSessionDirectory(row.CWD, cwd) {
			continue
		}
		var started time.Time
		if row.Started > 0 {
			started = time.UnixMilli(int64(row.Started * 1000))
		}
		result = append(result, terminalChatCandidate{ChatCandidate: ipc.ChatCandidate{
			ID: id, Title: "Qwen Code · " + id[:8], Updated: updated,
		}, started: started})
	}
	return result
}

func kimiTerminalCandidates(dir, cwd string) []terminalChatCandidate {
	// Python kimi-cli stores history in .kimi. Keep the established profile
	// identity for old ohtty conversations when neither override is set.
	if os.Getenv("KIMI_CODE_HOME") == "" && os.Getenv("KIMI_SHARE_DIR") == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		dir = filepath.Join(home, ".kimi")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	// The vendor uses the MD5 of the canonical directory to address its
	// session folder. This value does not authenticate the directory.
	project := filepath.Join("sessions", fmt.Sprintf("%x", md5.Sum([]byte(cwd))))
	entries, _ := fs.ReadDir(root.FS(), filepath.ToSlash(project))
	var result []terminalChatCandidate
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !agent.ValidSessionID("kimi", id) {
			continue
		}
		info, err := root.Stat(filepath.Join(project, id, "context.jsonl"))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			continue
		}
		result = append(result, terminalChatCandidate{ChatCandidate: ipc.ChatCandidate{
			ID: id, Title: "Kimi · " + id[:8], Updated: info.ModTime(),
		}})
	}
	return result
}

func copilotTerminalCandidates(dir, cwd string) []terminalChatCandidate {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	entries, _ := fs.ReadDir(root.FS(), "session-state")
	var result []terminalChatCandidate
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !agent.ValidSessionID("copilot", id) {
			continue
		}
		data, updated, ok := readSessionMetadata(root, filepath.Join("session-state", id, "workspace.yaml"))
		var row struct {
			ID, CWD, Summary string
			Created          time.Time `yaml:"created_at"`
			Client           string    `yaml:"last_client_name"`
		}
		if !ok || yaml.Unmarshal(data, &row) != nil || row.ID != id || !sameSessionDirectory(row.CWD, cwd) {
			continue
		}
		var started time.Time
		if row.Client == "github/cli" {
			started = row.Created
		}
		title := model.ChatTitle(row.Summary)
		if title == "" {
			title = "Copilot · " + id[:8]
		}
		result = append(result, terminalChatCandidate{ChatCandidate: ipc.ChatCandidate{
			ID: id, Title: title, Updated: updated,
		}, started: started})
	}
	return result
}

func sameSessionDirectory(dir, canonical string) bool {
	return filepath.IsAbs(dir) && canonicalChatDirectory(dir) == canonical
}

func (d *Daemon) openCodeTerminalCandidates(cwd string) []terminalChatCandidate {
	request, err := d.chatCommand("opencode", cwd, "", true)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := childproc.Background(exec.CommandContext(ctx, request.Instance.Path, "session", "list", "--format", "json", "--max-count", "50"))
	cmd.Dir = request.Directory
	cmd.Env = envscrub.Environ()
	data, err := cmd.Output()
	var rows []struct {
		ID, Title, Directory string
		Updated              int64
	}
	if err != nil || json.Unmarshal(data, &rows) != nil {
		return nil
	}
	var result []terminalChatCandidate
	for _, row := range rows {
		if !agent.ValidSessionID("opencode", row.ID) || !sameSessionDirectory(row.Directory, request.Directory) {
			continue
		}
		title := model.ChatTitle(row.Title)
		if title == "" {
			title = "OpenCode · " + row.ID[:12]
		}
		// Listing can also return sessions created by an ACP client or other
		// terminal. Let the user choose when the pane has no exact ID.
		result = append(result, terminalChatCandidate{ChatCandidate: ipc.ChatCandidate{
			ID: row.ID, Title: title, Updated: time.UnixMilli(row.Updated),
		}})
	}
	slices.SortStableFunc(result, func(a, b terminalChatCandidate) int { return b.Updated.Compare(a.Updated) })
	return result
}

func (d *Daemon) gooseTerminalCandidates(cwd string) []terminalChatCandidate {
	request, err := d.chatCommand("goose", cwd, "", true)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := childproc.Background(exec.CommandContext(ctx, request.Instance.Path, "session", "list", "--format", "json", "--working_dir", request.Directory, "--limit", "50"))
	cmd.Dir = request.Directory
	cmd.Env = envscrub.Environ()
	data, err := cmd.Output()
	if err != nil {
		return nil
	}
	return decodeGooseTerminalCandidates(data, request.Directory)
}

func decodeGooseTerminalCandidates(data []byte, cwd string) []terminalChatCandidate {
	var rows []struct {
		ID, Name  string
		Directory string    `json:"working_dir"`
		Type      string    `json:"session_type"`
		Created   time.Time `json:"created_at"`
		Updated   time.Time `json:"updated_at"`
	}
	if json.Unmarshal(data, &rows) != nil {
		return nil
	}
	var result []terminalChatCandidate
	for _, row := range rows {
		if row.Type != "user" || !agent.ValidSessionID("goose", row.ID) || !sameSessionDirectory(row.Directory, cwd) {
			continue
		}
		title := model.ChatTitle(row.Name)
		if title == "" {
			title = "Goose · " + row.ID
		}
		result = append(result, terminalChatCandidate{ChatCandidate: ipc.ChatCandidate{
			ID: row.ID, Title: title, Updated: row.Updated,
		}, started: row.Created})
	}
	return result
}
