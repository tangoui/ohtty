package daemon

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/tangoui/ohssh/internal/ipc"
)

func (repo gitRepository) status(ctx context.Context) (ipc.GitStatus, error) {
	if !repo.exists {
		return ipc.GitStatus{}, nil
	}
	guard, err := repo.filterOverrides(ctx)
	if err != nil {
		return ipc.GitStatus{}, err
	}
	repo.config = guard
	out, err := repo.run(ctx, nil, gitOutputMax, "status", "--porcelain=v2", "-z",
		"--branch", "--ahead-behind", "--untracked-files=all", "--renames", "--ignore-submodules=dirty", "--", ".")
	if err != nil {
		return ipc.GitStatus{}, err
	}
	status, err := parseGitStatus(out, repo.prefix)
	if err == nil && repo.remoteRun == nil {
		err = repo.addSubmoduleStatus(ctx, &status)
	}
	return status, err
}

func parseGitStatus(out []byte, prefix string) (ipc.GitStatus, error) {
	status := ipc.GitStatus{Repository: true}
	records := bytes.Split(bytes.TrimSuffix(out, []byte{0}), []byte{0})
	for i := 0; i < len(records); i++ {
		record := records[i]
		if len(record) == 0 {
			continue
		}
		if record[0] == '#' {
			parseGitBranch(&status, string(record))
			continue
		}
		var change ipc.GitChange
		var fields [][]byte
		switch record[0] {
		case '1':
			fields = bytes.SplitN(record, []byte{' '}, 9)
			if len(fields) != 9 {
				return status, errors.New("invalid Git file record")
			}
		case '2':
			fields = bytes.SplitN(record, []byte{' '}, 10)
			if len(fields) != 10 || i+1 >= len(records) {
				return status, errors.New("invalid Git rename record")
			}
			i++
			change.Previous = trimGitPath(records[i], prefix)
		case 'u':
			fields = bytes.SplitN(record, []byte{' '}, 11)
			if len(fields) != 11 {
				return status, errors.New("invalid Git conflict record")
			}
		case '?':
			path := trimGitPath(record[2:], prefix)
			if len(path) != 0 {
				status.Changes = append(status.Changes, ipc.GitChange{Path: path, Worktree: "?"})
			}
			continue
		default:
			continue
		}
		if len(fields[1]) != 2 {
			return status, errors.New("invalid Git XY status")
		}
		change.Path = trimGitPath(fields[len(fields)-1], prefix)
		if len(change.Path) == 0 {
			continue
		}
		change.Index, change.Worktree = gitLetter(fields[1][0]), gitLetter(fields[1][1])
		if record[0] == 'u' {
			change.Index, change.Worktree = "U", "U"
		}
		if bytes.HasPrefix(fields[2], []byte("S")) {
			change.Submodule = string(fields[2])
		}
		status.Changes = append(status.Changes, change)
	}
	return status, nil
}

func gitLetter(letter byte) string {
	if letter == '.' {
		return ""
	}
	return string(letter)
}

func trimGitPath(path []byte, prefix string) []byte {
	path, ok := bytes.CutPrefix(path, []byte(prefix))
	if !ok {
		return nil
	}
	return path
}

func parseGitBranch(status *ipc.GitStatus, record string) {
	key, value, _ := strings.Cut(strings.TrimPrefix(record, "# "), " ")
	switch key {
	case "branch.oid":
		status.Unborn = value == "(initial)"
		if !status.Unborn {
			status.Head = value
		}
	case "branch.head":
		status.Detached = value == "(detached)"
		if !status.Detached {
			status.Branch = value
		}
	case "branch.upstream":
		status.Upstream = value
	case "branch.ab":
		ahead, behind, _ := strings.Cut(value, " ")
		status.Ahead, _ = strconv.Atoi(strings.TrimPrefix(ahead, "+"))
		status.Behind, _ = strconv.Atoi(strings.TrimPrefix(behind, "-"))
	}
}
