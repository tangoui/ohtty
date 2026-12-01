package daemon

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/tangoui/ohssh/internal/ipc"
)

func (repo gitRepository) commits(ctx context.Context, limit int) ([]ipc.GitCommit, error) {
	if !repo.exists {
		return nil, nil
	}
	if limit <= 0 {
		limit = 30
	}
	out, err := repo.run(ctx, nil, gitOutputMax, "log", "-z", "--no-show-signature", "--no-notes",
		"--max-count="+strconv.Itoa(min(limit, 100)), "--format=%H%x00%ct%x00%an%x00%s", "--", ".")
	if gitExitCode(err) == 128 {
		if _, check := repo.run(ctx, nil, 256, "rev-parse", "--verify", "--quiet", "HEAD"); gitExitCode(check) == 1 {
			return nil, nil
		}
	}
	if err != nil || len(out) == 0 {
		return nil, err
	}
	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if len(fields)%4 != 0 {
		return nil, errors.New("invalid Git log record")
	}
	commits := make([]ipc.GitCommit, 0, len(fields)/4)
	for i := 0; i < len(fields); i += 4 {
		at, _ := strconv.ParseInt(fields[i+1], 10, 64)
		commits = append(commits, ipc.GitCommit{ID: fields[i], UnixTime: at, Author: fields[i+2], Subject: fields[i+3]})
	}
	return commits, nil
}

func validGitID(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	for _, c := range id {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

func (repo gitRepository) commitParent(ctx context.Context, id string) (string, error) {
	if !validGitID(id) {
		return "", errors.New("invalid commit ID")
	}
	out, err := repo.run(ctx, nil, 64<<10, "rev-list", "--parents", "-n", "1", id, "--")
	if err != nil {
		return "", err
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 || !strings.EqualFold(ids[0], id) {
		return "", errors.New("object is not a commit")
	}
	if len(ids) < 2 {
		return "", nil
	}
	return ids[1], nil
}

func (repo gitRepository) commitFiles(ctx context.Context, id string) ([]ipc.GitChange, error) {
	parent, err := repo.commitParent(ctx, id)
	if err != nil {
		return nil, err
	}
	args := []string{"diff-tree", "--root", "--no-commit-id", "--name-status", "-z", "-r", "-M", "--no-relative"}
	if parent != "" {
		args = append(args, parent)
	}
	out, err := repo.run(ctx, nil, gitOutputMax, append(args, id, "--", ".")...)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	records := bytes.Split(bytes.TrimSuffix(out, []byte{0}), []byte{0})
	var changes []ipc.GitChange
	for i := 0; i < len(records); {
		code := records[i]
		if len(code) == 0 || i+1 >= len(records) {
			return nil, errors.New("invalid Git commit file record")
		}
		change := ipc.GitChange{Index: string(code[0]), Path: trimGitPath(records[i+1], repo.prefix)}
		i += 2
		if code[0] == 'R' || code[0] == 'C' {
			if i >= len(records) {
				return nil, errors.New("invalid Git commit rename record")
			}
			change.Previous, change.Path = change.Path, trimGitPath(records[i], repo.prefix)
			i++
		}
		if len(change.Path) > 0 {
			changes = append(changes, change)
		}
	}
	return changes, nil
}
