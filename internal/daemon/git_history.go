package daemon

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tangoui/ohssh/internal/ipc"
)

func (repo gitRepository) commits(ctx context.Context, limit int) ([]ipc.GitCommit, error) {
	page, err := repo.history(ctx, ipc.InspectionRequest{Limit: limit})
	return page.Commits, err
}

const gitLogFormat = "--format=%H%x00%ct%x00%an%x00%s"

func (repo gitRepository) history(ctx context.Context, req ipc.InspectionRequest) (ipc.GitHistory, error) {
	var page ipc.GitHistory
	if !repo.exists {
		return page, nil
	}
	path := "."
	if len(req.Path) != 0 {
		var err error
		path, err = inspectionPath(req.Path, false)
		if err != nil {
			return page, err
		}
		path = filepath.ToSlash(path)
	}
	if repo.legacyRemote {
		out, err := repo.run(ctx, nil, gitOutputMax, "log", "-z", "--no-show-signature", "--no-notes", "--max-count=30", gitLogFormat, "--", path)
		if gitExitCode(err) == 128 {
			return page, nil
		}
		if err != nil {
			return page, err
		}
		page.Commits, err = parseGitCommits(out, false)
		return page, err
	}
	head, err := repo.run(ctx, nil, 256, "rev-parse", "--verify", "--quiet", "HEAD")
	if gitExitCode(err) == 1 {
		return page, nil
	}
	if err != nil {
		return page, err
	}
	page.Head = strings.TrimSpace(string(head))
	if !validGitID(page.Head) {
		return page, errors.New("invalid Git HEAD")
	}
	offset := max(0, req.Offset)
	if offset > 0 && req.HistoryHead != page.Head {
		page.Reset, offset = true, 0
	}
	limit := min(req.Limit, 100)
	if limit <= 0 {
		limit = 30
	}
	out, err := repo.run(ctx, nil, gitOutputMax, "log", "-z", "--no-show-signature", "--no-notes",
		"--max-count="+strconv.Itoa(limit+1), "--skip="+strconv.Itoa(offset), gitLogFormat, page.Head, "--", path)
	if err != nil {
		return page, err
	}
	page.Commits, err = parseGitCommits(out, false)
	if len(page.Commits) > limit {
		page.More, page.Commits = true, page.Commits[:limit]
	}
	return page, err
}

func parseGitCommits(out []byte, withMessage bool) ([]ipc.GitCommit, error) {
	if len(out) == 0 {
		return nil, nil
	}
	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	stride := 4
	if withMessage {
		stride++
	}
	if len(fields)%stride != 0 {
		return nil, errors.New("invalid Git log record")
	}
	commits := make([]ipc.GitCommit, 0, len(fields)/stride)
	for i := 0; i < len(fields); i += stride {
		at, _ := strconv.ParseInt(fields[i+1], 10, 64)
		item := ipc.GitCommit{ID: fields[i], UnixTime: at, Author: fields[i+2], Subject: fields[i+3]}
		if withMessage {
			item.Message = strings.TrimRight(fields[i+4], "\r\n")
		}
		commits = append(commits, item)
	}
	return commits, nil
}

func (repo gitRepository) commitDetail(ctx context.Context, id string) (ipc.GitCommit, []ipc.GitChange, error) {
	var detail ipc.GitCommit
	changes, err := repo.commitFiles(ctx, id)
	if err != nil {
		return detail, nil, err
	}
	out, err := repo.run(ctx, nil, gitOutputMax, "log", "-z", "--no-show-signature", "--no-notes", "--max-count=1", gitLogFormat+"%x00%B", id, "--")
	if err != nil {
		return detail, changes, err
	}
	records, err := parseGitCommits(out, true)
	if err != nil || len(records) != 1 {
		return detail, changes, errors.New("invalid Git commit detail")
	}
	return records[0], changes, nil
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
	if repo.legacyRemote {
		return changes, nil
	}
	args[3] = "--numstat"
	stats, err := repo.run(ctx, nil, gitOutputMax, append(args, id, "--", ".")...)
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]*ipc.GitChange, len(changes))
	for i := range changes {
		byPath[string(changes[i].Path)] = &changes[i]
	}
	fields := bytes.Split(stats, []byte{0})
	for i := 0; i < len(fields); i++ {
		parts := bytes.SplitN(fields[i], []byte{'\t'}, 3)
		if len(parts) != 3 {
			continue
		}
		path := parts[2]
		if len(path) == 0 && i+2 < len(fields) {
			i += 2
			path = fields[i]
		}
		if change := byPath[string(trimGitPath(path, repo.prefix))]; change != nil {
			change.Added, _ = strconv.Atoi(string(parts[0]))
			change.Removed, _ = strconv.Atoi(string(parts[1]))
		}
	}
	return changes, nil
}
