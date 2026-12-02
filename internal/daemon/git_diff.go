package daemon

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tangoui/ohtty/internal/i18n"
	"github.com/tangoui/ohtty/internal/ipc"
)

const (
	gitDiffTextMax = 1 << 20
	gitPatchMax    = 2 << 20
)

type gitDiffSide struct {
	data      []byte
	truncated bool
	binary    bool
}

func (repo gitRepository) diff(ctx context.Context, root *os.Root, req ipc.InspectionRequest) (ipc.GitDiff, error) {
	if !repo.exists {
		return ipc.GitDiff{}, errors.New("not a Git repository")
	}
	path, err := inspectionPath(req.Path, false)
	if err != nil {
		return ipc.GitDiff{}, err
	}
	previous := path
	if len(req.Previous) > 0 {
		previous, err = inspectionPath(req.Previous, false)
		if err != nil {
			return ipc.GitDiff{}, err
		}
	}
	if root != nil {
		for _, name := range []string{path, previous} {
			info, err := root.Stat(name)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return ipc.GitDiff{}, err
			}
			if info != nil && info.IsDir() && req.Diff == ipc.UntrackedDiff {
				return ipc.GitDiff{}, errors.New("not a regular Git worktree file")
			}
		}
	}
	readWorktree := func(name string) (gitDiffSide, error) {
		if repo.remotePreview != nil {
			return repo.remotePreview(name)
		}
		return worktreeSide(root, name)
	}
	var before, after gitDiffSide
	var patch []byte
	opts := []string{"--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "--no-relative",
		"--submodule=short", "--no-indent-heuristic", "--diff-algorithm=myers", "-U3"}
	if req.IgnoreWhitespace {
		if repo.legacyRemote {
			return ipc.GitDiff{}, i18n.NewError("git.remoteIgnoreWhitespace")
		}
		opts = append(opts, "--ignore-all-space")
	}
	pathArgs := []string{"--", filepath.ToSlash(path)}
	if previous != path {
		pathArgs = append(pathArgs, filepath.ToSlash(previous))
		opts[slices.Index(opts, "--no-renames")] = "-M"
	}
	var patchTruncated bool
	switch req.Diff {
	case ipc.WorktreeDiff:
		repo.config, err = repo.filterOverrides(ctx)
		if err != nil {
			return ipc.GitDiff{}, err
		}
		before, err = repo.indexSide(ctx, previous, true)
		if err == nil {
			after, err = readWorktree(path)
		}
		if err == nil {
			patch, err = repo.run(ctx, nil, gitPatchMax, append(append([]string{"diff", "--ours", "--ignore-submodules=dirty"}, opts...), pathArgs...)...)
		}
	case ipc.StagedDiff:
		before, err = repo.treeSide(ctx, "HEAD", previous)
		if err == nil {
			after, err = repo.indexSide(ctx, path, false)
		}
		if err == nil {
			patch, err = repo.run(ctx, nil, gitPatchMax, append(append([]string{"diff", "--cached", "--ignore-submodules=dirty"}, opts...), pathArgs...)...)
		}
	case ipc.UntrackedDiff:
		after, err = readWorktree(path)
		if err == nil {
			args := append([]string{"diff", "--no-index"}, opts...)
			patch, err = repo.run(ctx, nil, gitPatchMax, append(args, "--", os.DevNull, filepath.ToSlash(path))...)
			if gitExitCode(err) == 1 {
				err = nil
			}
		}
	case ipc.CommitDiff:
		parent, parentErr := repo.commitParent(ctx, req.Commit)
		if parentErr != nil {
			return ipc.GitDiff{}, parentErr
		}
		before, err = repo.treeSide(ctx, parent, previous)
		if err == nil {
			after, err = repo.treeSide(ctx, req.Commit, path)
		}
		if err == nil {
			args := append([]string{"diff-tree", "--root", "-r", "--no-commit-id", "-p"}, opts...)
			if parent != "" {
				args = append(args, parent)
			}
			patch, err = repo.run(ctx, nil, gitPatchMax, append(append(args, req.Commit), pathArgs...)...)
		}
	default:
		return ipc.GitDiff{}, errors.New("invalid Git diff kind")
	}
	if errors.Is(err, errGitOutputLimit) {
		patchTruncated, err = true, nil
	}
	if err != nil {
		return ipc.GitDiff{}, err
	}
	binary := before.binary || after.binary || bytes.Contains(patch, []byte("\nBinary files "))
	result := ipc.GitDiff{Patch: patch, Binary: binary, Truncated: patchTruncated || before.truncated || after.truncated}
	inHunk := false
	for line := range bytes.SplitSeq(patch, []byte{'\n'}) {
		if bytes.HasPrefix(line, []byte("@@ ")) {
			inHunk = true
			continue
		}
		if bytes.HasPrefix(line, []byte("diff --git ")) {
			inHunk = false
		}
		if !inHunk || len(line) == 0 {
			continue
		}
		switch line[0] {
		case '+':
			result.Added++
		case '-':
			result.Removed++
		}
	}
	if !binary && !result.Truncated {
		result.Before, result.After = before.data, after.data
	}
	return result, nil
}

func (repo gitRepository) treeSide(ctx context.Context, tree, path string) (gitDiffSide, error) {
	if tree == "" {
		return gitDiffSide{}, nil
	}
	out, err := repo.run(ctx, nil, 64<<10, "ls-tree", "-z", "--full-tree", tree, "--", repo.relative(path))
	if tree == "HEAD" && gitExitCode(err) == 128 {
		if _, check := repo.run(ctx, nil, 256, "rev-parse", "--verify", "--quiet", "HEAD"); gitExitCode(check) == 1 {
			return gitDiffSide{}, nil
		}
	}
	if err != nil {
		return gitDiffSide{}, err
	}
	for line := range bytes.SplitSeq(out, []byte{0}) {
		meta, name, _ := bytes.Cut(line, []byte{'\t'})
		if string(name) != repo.relative(path) {
			continue
		}
		fields := strings.Fields(string(meta))
		if len(fields) == 3 {
			return repo.blobSide(ctx, fields[0], fields[2])
		}
	}
	return gitDiffSide{}, nil
}

func (repo gitRepository) indexSide(ctx context.Context, path string, ours bool) (gitDiffSide, error) {
	out, err := repo.run(ctx, nil, 64<<10, "ls-files", "--stage", "--full-name", "-z", "--", filepath.ToSlash(path))
	if err != nil {
		return gitDiffSide{}, err
	}
	for line := range bytes.SplitSeq(out, []byte{0}) {
		meta, name, _ := bytes.Cut(line, []byte{'\t'})
		if string(name) != repo.relative(path) {
			continue
		}
		fields := strings.Fields(string(meta))
		if len(fields) == 3 && (fields[2] == "0" || (ours && fields[2] == "2")) {
			return repo.blobSide(ctx, fields[0], fields[1])
		}
	}
	return gitDiffSide{}, nil
}

func (repo gitRepository) blobSide(ctx context.Context, mode, id string) (gitDiffSide, error) {
	if mode == "160000" {
		return gitDiffSide{data: []byte("Subproject commit " + id + "\n")}, nil
	}
	if mode == "040000" || !validGitID(id) {
		return gitDiffSide{}, nil
	}
	data, err := repo.run(ctx, nil, gitDiffTextMax, "cat-file", "blob", id)
	if errors.Is(err, errGitOutputLimit) {
		return gitDiffSide{truncated: true}, nil
	}
	return gitDiffSide{data: data, binary: isBinary(data)}, err
}

func worktreeSide(root *os.Root, path string) (gitDiffSide, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return gitDiffSide{}, nil
	}
	if err != nil || info.IsDir() {
		return gitDiffSide{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := root.Readlink(path)
		return gitDiffSide{data: []byte(target), binary: isBinary([]byte(target))}, err
	}
	if !info.Mode().IsRegular() {
		return gitDiffSide{}, errors.New("not a regular Git worktree file")
	}
	preview, err := readFilePreview(root, path)
	if err != nil {
		return gitDiffSide{}, err
	}
	return gitDiffSide{data: preview.Data, binary: preview.Binary, truncated: preview.Truncated || len(preview.Data) > gitDiffTextMax}, nil
}
