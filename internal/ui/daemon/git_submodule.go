package daemon

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
)

import "github.com/tangoui/ohtty/internal/core/ipc"

func (repo gitRepository) addSubmoduleStatus(ctx context.Context, status *ipc.GitStatus) error {
	// Most repositories have no submodules. Avoid a Git index walk for them.
	root, err := os.OpenRoot(repo.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	top := repo.dir
	if repo.prefix != "" {
		meta, err := repo.run(ctx, nil, 8192, "rev-parse", "--show-toplevel")
		if err != nil {
			return err
		}
		top = string(bytes.TrimSuffix(meta, []byte{'\n'}))
	}
	if _, err := os.Stat(filepath.Join(top, ".gitmodules")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	out, err := repo.run(ctx, nil, gitOutputMax, "ls-files", "--stage", "--full-name", "-z", "--", ".")
	if err != nil {
		return err
	}
	for record := range bytes.SplitSeq(out, []byte{0}) {
		if !bytes.HasPrefix(record, []byte("160000 ")) {
			continue
		}
		_, name, _ := bytes.Cut(record, []byte{'\t'})
		relative := trimGitPath(name, repo.prefix)
		path, err := inspectionPath(relative, false)
		if err != nil {
			continue
		}
		child, err := root.OpenRoot(path)
		if err != nil {
			continue
		}
		_, markerErr := child.Lstat(".git")
		child.Close()
		if markerErr != nil {
			continue
		}
		if err := repo.submoduleStatus(ctx, path, relative, status); err != nil {
			return err
		}
	}
	return nil
}

func (repo gitRepository) submoduleStatus(ctx context.Context, path string, relative []byte, status *ipc.GitStatus) error {
	sub, err := openGit(ctx, filepath.Join(repo.dir, path))
	if err != nil || !sub.exists || sub.prefix != "" {
		return err
	}
	sub.config, err = sub.filterOverrides(ctx)
	if err != nil {
		return err
	}
	changes, err := sub.run(ctx, nil, gitOutputMax, "status", "--porcelain=v2", "-z", "--untracked-files=normal", "--ignore-submodules=all")
	if err != nil {
		return err
	}
	flags := []byte("S...")
	for record := range bytes.SplitSeq(changes, []byte{0}) {
		if len(record) > 0 {
			if record[0] == '?' {
				flags[3] = 'U'
			} else {
				flags[2] = 'M'
			}
		}
	}
	if string(flags) == "S..." {
		return nil
	}
	for i := range status.Changes {
		change := &status.Changes[i]
		if bytes.Equal(change.Path, relative) {
			if change.Worktree == "" {
				change.Worktree = "M"
			}
			if len(change.Submodule) == 4 {
				flags[1] = change.Submodule[1]
			}
			change.Submodule = string(flags)
			return nil
		}
	}
	status.Changes = append(status.Changes, ipc.GitChange{Path: relative, Worktree: "M", Submodule: string(flags)})
	return nil
}
