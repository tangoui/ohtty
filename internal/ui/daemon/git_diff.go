package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

const (
	gitDiffTextMax = 1 << 20
	gitPatchMax    = 2 << 20
)

type gitDiffSide struct {
	size      int64
	page      func(int64, string) (*ipc.GitDiffPreview, error)
	data      []byte
	truncated bool
	binary    bool
}

func (repo gitRepository) diff(ctx context.Context, root *os.Root, req ipc.InspectionRequest) (ipc.GitDiff, error) {
	if !repo.exists {
		return ipc.GitDiff{}, errors.New("not a Git repository")
	}
	path, err := gitWorktreePath(req.Path)
	if err != nil {
		return ipc.GitDiff{}, err
	}
	previous := path
	if len(req.Previous) > 0 {
		previous, err = gitWorktreePath(req.Previous)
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
	if repo.remoteRun == nil || repo.canonicalRemotePatch {
		opts = append(opts, "--src-prefix=a/", "--dst-prefix=b/", "--output-indicator-old=-", "--output-indicator-new=+", "--output-indicator-context= ")
	}
	if req.GitPreviewSide != "" && req.GitPreviewSide != "before" && req.GitPreviewSide != "after" {
		return ipc.GitDiff{}, ipc.ErrProtocol
	}
	preview := req.GitPreviewSide != ""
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
		if err == nil && !preview {
			patch, err = repo.run(ctx, nil, gitPatchMax, append(append([]string{"diff", "--ours", "--ignore-submodules=dirty"}, opts...), pathArgs...)...)
		}
	case ipc.StagedDiff:
		before, err = repo.treeSide(ctx, "HEAD", previous)
		if err == nil {
			after, err = repo.indexSide(ctx, path, false)
		}
		if err == nil && !preview {
			patch, err = repo.run(ctx, nil, gitPatchMax, append(append([]string{"diff", "--cached", "--ignore-submodules=dirty"}, opts...), pathArgs...)...)
		}
	case ipc.UntrackedDiff:
		after, err = readWorktree(path)
		if err == nil && !preview {
			args := append([]string{"diff", "--no-index"}, opts...)
			nullDevice := os.DevNull
			if repo.remoteRun != nil {
				nullDevice = "/dev/null"
			}
			patch, err = repo.run(ctx, nil, gitPatchMax, append(args, "--", nullDevice, filepath.ToSlash(path))...)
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
		if err == nil && !preview {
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
	result := ipc.GitDiff{Patch: patch, Binary: binary, Truncated: patchTruncated || before.truncated || after.truncated,
		BeforeSize: before.size, AfterSize: after.size}
	if preview {
		side := before
		if req.GitPreviewSide == "after" {
			side = after
		}
		if side.page != nil {
			result.Preview, err = side.page(req.GitPreviewOffset, req.GitPreviewToken)
		} else {
			result.Preview, err = gitPreviewData(side.data, side.size, "application/octet-stream", gitPatchToken(req.Diff, req.Path, req.Previous, side.data), req.GitPreviewOffset, req.GitPreviewToken)
		}
		return result, err
	}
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
		if !req.IgnoreWhitespace && req.Diff != ipc.CommitDiff && len(patch) > 0 {
			result.PatchToken = gitPatchToken(req.Diff, req.Path, req.Previous, patch)
		}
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
	if repo.remoteRun != nil && !repo.canonicalRemotePatch {
		data, err := repo.run(ctx, nil, gitDiffTextMax, "cat-file", "blob", id)
		if errors.Is(err, errGitOutputLimit) {
			return gitDiffSide{size: int64(len(data)), truncated: true}, nil
		}
		return gitDiffSide{data: data, size: int64(len(data)), binary: isBinary(data)}, err
	}
	out, err := repo.run(ctx, nil, 128, "cat-file", "-s", id)
	if err != nil {
		return gitDiffSide{}, err
	}
	size, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return gitDiffSide{}, err
	}
	side := gitDiffSide{size: size, truncated: size > gitDiffTextMax}
	side.page = func(offset int64, token string) (*ipc.GitDiffPreview, error) {
		if offset < 0 || offset > size || (offset > 0 && token != id) {
			return nil, errors.New("Git preview changed")
		}
		reader := repo
		reader.outputOffset = offset
		data, err := reader.run(ctx, nil, ipc.InspectionChunk, "cat-file", "blob", id)
		if err != nil && !errors.Is(err, errGitOutputLimit) {
			return nil, err
		}
		return &ipc.GitDiffPreview{Data: data, Size: size, MIME: http.DetectContentType(data), Token: id}, nil
	}
	if side.truncated {
		return side, nil
	}
	side.data, err = repo.run(ctx, nil, gitDiffTextMax, "cat-file", "blob", id)
	side.binary = isBinary(side.data)
	return side, err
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
	result := gitDiffSide{size: info.Size(), truncated: info.Size() > gitDiffTextMax}
	result.page = func(offset int64, token string) (*ipc.GitDiffPreview, error) {
		return gitWorktreePreview(root, path, offset, token)
	}
	if result.truncated || strings.HasPrefix(mime.TypeByExtension(filepath.Ext(path)), "image/") {
		result.binary = strings.HasPrefix(mime.TypeByExtension(filepath.Ext(path)), "image/")
		return result, nil
	}
	preview, err := readFilePreview(root, path)
	if err != nil {
		return gitDiffSide{}, err
	}
	result.data, result.binary, result.truncated = preview.Data, preview.Binary, preview.Truncated
	return result, nil
}

func gitPreviewData(data []byte, size int64, mime, token string, offset int64, expected string) (*ipc.GitDiffPreview, error) {
	if offset < 0 || offset > int64(len(data)) || (offset > 0 && token != expected) {
		return nil, errors.New("Git preview changed")
	}
	return &ipc.GitDiffPreview{Data: data[offset:min(int64(len(data)), offset+ipc.InspectionChunk)], Size: size, MIME: mime, Token: token}, nil
}

func gitWorktreePreview(root *os.Root, path string, offset int64, expected string) (*ipc.GitDiffPreview, error) {
	file, info, err := openPreviewFile(root, path)
	if err != nil {
		return nil, err
	}
	if file == nil {
		return nil, errors.New("Git preview requires a regular file")
	}
	defer file.Close()
	token := gitPatchToken("preview", []byte(path), []byte(gitFileIdentity(info, file)), []byte(fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())))
	if offset < 0 || offset > info.Size() || (offset > 0 && token != expected) {
		return nil, errors.New("Git preview changed")
	}
	data, err := io.ReadAll(io.NewSectionReader(file, offset, ipc.InspectionChunk))
	if err != nil {
		return nil, err
	}
	return &ipc.GitDiffPreview{Data: data, Size: info.Size(), MIME: http.DetectContentType(data), Token: token}, nil
}
