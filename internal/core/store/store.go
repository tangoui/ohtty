package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/tangoui/ohtty/internal/core/model"
)

type Store struct{ path string }

func (s *Store) Directory() string { return filepath.Dir(s.path) }

func Open(path string) (*Store, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("state file path must be absolute")
	}
	return &Store{path: path}, nil
}

func (s *Store) Load() (model.State, error) {
	return s.load(true)
}

func (s *Store) LoadForRecovery() (model.State, error) {
	return s.load(false)
}

func (s *Store) load(interrupt bool) (model.State, error) {
	state := model.NewState()
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return model.State{}, err
	}
	state = model.State{}
	if err := json.Unmarshal(data, &state); err != nil {
		return model.State{}, fmt.Errorf("read state: %w", err)
	}
	if err := state.Validate(); err != nil {
		return model.State{}, err
	}
	changed := interrupt && state.MarkInterrupted()
	for i := range state.Sessions {
		changed = state.Sessions[i].MigrateTabs() || changed
		if state.Sessions[i].GroupID == "" {
			state.AssignProjectGroup(&state.Sessions[i])
			changed = true
		}
	}
	if changed {
		state.Revision++
		if err := s.Save(state); err != nil {
			return model.State{}, err
		}
	}
	return state, nil
}

func (s *Store) Save(state model.State) error {
	if err := state.Validate(); err != nil {
		return err
	}
	return writeStoreJSON(s.path, state)
}

func writeStoreJSON(path string, value any) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, "state-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	err = encoder.Encode(value)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	// Replacement is already visible. Directory syncing is best effort
	// so a filesystem that rejects it cannot cause a spurious rollback.
	if runtime.GOOS != "windows" {
		if parent, err := os.Open(dir); err == nil {
			_ = parent.Sync()
			_ = parent.Close()
		}
	}
	return nil
}
