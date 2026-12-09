package store

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/tangoui/ohtty/internal/core/model"
)

type FileAIMark struct {
	Path      []byte
	Agent     model.CommandKind
	SessionID string
	At        time.Time
	Sequence  uint64
	Source    string
}

type FilesAICursor struct {
	Name   string
	FileID string
	Offset int64
}

type FilesAIPane struct {
	RecentTurns, LastDirectories            []string
	LastStartedAt                           time.Time
	Instance, SessionID, TurnID, LastTurnID string
	Agent                                   model.CommandKind
	Key                                     model.ConversationKey
	StartedAt, LastEndedAt                  time.Time
	LastSequence                            uint64
	HookStart                               bool
	Directories                             []string
}

type FilesAIState struct {
	Repositories map[string][]FileAIMark
	Cursors      map[model.ConversationKey]FilesAICursor
	Panes        map[string]FilesAIPane
	Sequence     uint64
}

type filesAICursorEntry struct {
	Key model.ConversationKey
	FilesAICursor
}

type filesAIDisk struct {
	Repositories map[string][]FileAIMark
	Cursors      []filesAICursorEntry
	Panes        map[string]FilesAIPane
	Sequence     uint64
}

func (s *Store) LoadFilesAI() (FilesAIState, error) {
	data, err := os.ReadFile(filepath.Join(s.Directory(), "files-ai.json"))
	var saved filesAIDisk
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return FilesAIState{}, err
	}
	state := FilesAIState{
		Repositories: saved.Repositories, Panes: saved.Panes, Sequence: saved.Sequence,
		Cursors: make(map[model.ConversationKey]FilesAICursor, len(saved.Cursors)),
	}
	if state.Repositories == nil {
		state.Repositories = make(map[string][]FileAIMark)
	}
	if state.Panes == nil {
		state.Panes = make(map[string]FilesAIPane)
	}
	for _, entry := range saved.Cursors {
		state.Cursors[entry.Key] = entry.FilesAICursor
	}
	state.TrimMarks()
	return state, nil
}

func (s *Store) SaveFilesAI(state FilesAIState) error {
	cursors := make([]filesAICursorEntry, 0, len(state.Cursors))
	for key, cursor := range state.Cursors {
		cursors = append(cursors, filesAICursorEntry{Key: key, FilesAICursor: cursor})
	}
	slices.SortFunc(cursors, func(a, b filesAICursorEntry) int {
		return cmp.Or(cmp.Compare(a.Key.AgentID, b.Key.AgentID), cmp.Compare(a.Key.HostID, b.Key.HostID),
			cmp.Compare(a.Key.ProfileID, b.Key.ProfileID), cmp.Compare(a.Key.NativeID, b.Key.NativeID))
	})
	return writeStoreJSON(filepath.Join(s.Directory(), "files-ai.json"), filesAIDisk{
		Repositories: state.Repositories, Cursors: cursors, Panes: state.Panes, Sequence: state.Sequence,
	})
}

func newerFileAIMark(a, b FileAIMark) int {
	return cmp.Or(b.At.Compare(a.At), cmp.Compare(b.Sequence, a.Sequence), bytes.Compare(a.Path, b.Path))
}

func (s *FilesAIState) TrimMarks() {
	repos := make([]string, 0, len(s.Repositories))
	for repo, marks := range s.Repositories {
		if len(marks) == 0 {
			delete(s.Repositories, repo)
			continue
		}
		slices.SortFunc(marks, newerFileAIMark)
		seen := make(map[string]struct{}, min(len(marks), 500))
		kept := marks[:0]
		for _, mark := range marks {
			if _, exists := seen[string(mark.Path)]; exists {
				continue
			}
			seen[string(mark.Path)] = struct{}{}
			kept = append(kept, mark)
			if len(kept) == 500 {
				break
			}
		}
		clear(marks[len(kept):])
		s.Repositories[repo] = kept
		repos = append(repos, repo)
	}
	if len(repos) > 50 {
		slices.SortFunc(repos, func(a, b string) int {
			return cmp.Or(newerFileAIMark(s.Repositories[a][0], s.Repositories[b][0]), cmp.Compare(a, b))
		})
		for _, repo := range repos[50:] {
			delete(s.Repositories, repo)
		}
	}
}
