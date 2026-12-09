package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

// Git paths come from the worktree platform. A colon is ordinary on Unix.
func gitWorktreePath(raw []byte) (string, error) {
	if runtime.GOOS == "windows" {
		return inspectionPath(raw, false)
	}
	name := string(raw)
	if name == "." || !filepath.IsLocal(name) || strings.ContainsRune(name, 0) {
		return "", errors.New("invalid Git path")
	}
	for component := range strings.SplitSeq(name, "/") {
		if component == ".." || strings.EqualFold(component, ".git") {
			return "", errors.New("invalid Git path")
		}
	}
	name = filepath.Clean(name)
	if name == "." {
		return "", errors.New("invalid Git path")
	}
	return name, nil
}

func gitStageFiles(ctx context.Context, repo *gitWriteRepo, req ipc.GitWriteRequest) ipc.GitWriteResult {
	read, err := openGit(ctx, repo.inspectionDir)
	if err != nil {
		return gitWriteError(ctx, "repository-unavailable", err)
	}
	status, err := read.status(ctx)
	if err != nil {
		return gitWriteError(ctx, "git-status", err)
	}
	staging := req.Action == ipc.GitStage || req.Action == ipc.GitStageAll
	group := req.Action == ipc.GitStageAll || req.Action == ipc.GitUnstageAll
	if group == (len(req.Paths) != 0) {
		return gitWriteError(ctx, "invalid-paths", ipc.ErrProtocol)
	}
	allowed := make(map[string]bool)
	var candidates [][]byte
	for _, change := range status.Changes {
		if change.Index == "U" || change.Worktree == "U" {
			continue
		}
		include := change.Index != ""
		if staging {
			include = change.Worktree != ""
		}
		if group && !include {
			continue
		}
		for _, raw := range [][]byte{change.Path, change.Previous} {
			if len(raw) > 0 && !allowed[string(raw)] {
				allowed[string(raw)] = true
				candidates = append(candidates, raw)
			}
		}
	}
	if !group {
		candidates = req.Paths
	}
	var input bytes.Buffer
	for _, raw := range candidates {
		name, err := gitWorktreePath(raw)
		if err != nil || !allowed[string(raw)] {
			return gitWriteError(ctx, "path-changed", errors.New("Git change is unavailable"))
		}
		input.WriteString(read.relative(name))
		input.WriteByte(0)
	}
	if input.Len() == 0 {
		return ipc.GitWriteResult{Status: ipc.GitWriteSuccess}
	}
	options := []string{"--pathspec-from-file=-", "--pathspec-file-nul"}
	if staging {
		return repo.run(ctx, &input, append([]string{"add", "-A"}, options...)...)
	}
	source := "HEAD"
	if status.Unborn {
		out, err := read.run(ctx, []byte{}, 256, "hash-object", "-t", "tree", "--stdin")
		if err != nil || !validGitID(strings.TrimSpace(string(out))) {
			return gitWriteError(ctx, "empty-tree", errors.New("Git empty tree is unavailable"))
		}
		source = strings.TrimSpace(string(out))
	}
	return repo.run(ctx, &input, append([]string{"restore", "--staged", "--source=" + source}, options...)...)
}

func gitPatchToken(side ipc.DiffKind, path, previous, raw []byte) string {
	sum := sha256.New()
	for _, data := range [][]byte{[]byte(side), path, previous, raw} {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(data)))
		_, _ = sum.Write(size[:])
		_, _ = sum.Write(data)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

var errGitPatchUnsupported = errors.New("unsupported Git patch selection")
var gitHunkHeader = regexp.MustCompile(`^@@ -([0-9]+)(?:,([0-9]+))? \+([0-9]+)(?:,([0-9]+))? @@`)

type gitPatchRow struct {
	raw       int
	sign      byte
	text      []byte
	noNewline bool
}

type gitPatchHunk struct {
	oldStart, oldCount int
	newStart, newCount int
	rows               []gitPatchRow
}

type gitTextPatch struct {
	diff, oldPath, newPath []byte
	mode                   []byte
	hunks                  []gitPatchHunk
}

func parseGitTextPatch(raw []byte) (gitTextPatch, error) {
	var patch gitTextPatch
	lines := bytes.Split(bytes.TrimSuffix(raw, []byte("\n")), []byte("\n"))
	if len(lines) < 5 || !bytes.HasPrefix(lines[0], []byte("diff --git ")) {
		return patch, errGitPatchUnsupported
	}
	patch.diff = lines[0]
	lines = lines[1:]
	for len(lines) > 0 {
		line := lines[0]
		switch {
		case bytes.HasPrefix(line, []byte("--- ")):
			if len(lines) < 3 || !bytes.HasPrefix(lines[1], []byte("+++ ")) {
				return patch, errGitPatchUnsupported
			}
			patch.oldPath, patch.newPath = line[4:], lines[1][4:]
			lines = lines[2:]
			goto hunks
		case bytes.HasPrefix(line, []byte("new file mode ")), bytes.HasPrefix(line, []byte("deleted file mode ")), bytes.HasPrefix(line, []byte("index ")):
			fields := bytes.Fields(line)
			mode := fields[len(fields)-1]
			if len(mode) == 6 {
				if !bytes.Equal(mode, []byte("100644")) && !bytes.Equal(mode, []byte("100755")) {
					return patch, errGitPatchUnsupported
				}
				patch.mode = mode
			}
		default:
			return patch, errGitPatchUnsupported
		}
		lines = lines[1:]
	}
hunks:
	for len(lines) > 0 {
		match := gitHunkHeader.FindSubmatch(lines[0])
		if match == nil {
			return patch, errGitPatchUnsupported
		}
		values := [4]int{0, 1, 0, 1}
		for i, value := range match[1:] {
			if len(value) == 0 {
				continue
			}
			n, err := strconv.Atoi(string(value))
			if err != nil || n > 1<<30 {
				return patch, errGitPatchUnsupported
			}
			values[i] = n
		}
		h := gitPatchHunk{oldStart: values[0], oldCount: values[1], newStart: values[2], newCount: values[3]}
		lines = lines[1:]
		index := 0
		oldCount, newCount := 0, 0
		for index < len(lines) {
			line := lines[index]
			if len(line) == 0 || (line[0] != ' ' && line[0] != '+' && line[0] != '-') {
				break
			}
			row := gitPatchRow{raw: index, sign: line[0], text: line[1:]}
			if row.sign != '+' {
				oldCount++
			}
			if row.sign != '-' {
				newCount++
			}
			index++
			if index < len(lines) && bytes.Equal(lines[index], []byte(`\ No newline at end of file`)) {
				row.noNewline = true
				index++
			}
			h.rows = append(h.rows, row)
		}
		if oldCount != h.oldCount || newCount != h.newCount || len(h.rows) == 0 {
			return patch, errGitPatchUnsupported
		}
		patch.hunks = append(patch.hunks, h)
		lines = lines[index:]
	}
	if len(patch.hunks) == 0 {
		return patch, errGitPatchUnsupported
	}
	return patch, nil
}

func reverseGitSign(sign byte) byte {
	switch sign {
	case '+':
		return '-'
	case '-':
		return '+'
	}
	return sign
}

// Git counts nonempty ranges from one and empty ranges from the line before
// the insertion. Work in zero-based boundaries when projecting the hunks.
func gitRangeBoundary(start, count int) int {
	if count > 0 {
		return start - 1
	}
	return start
}

func gitRangeStart(boundary, count int) int {
	if count > 0 {
		return boundary + 1
	}
	return boundary
}

func selectGitPatch(raw []byte, hunk int, lines []ipc.GitPatchLine, reverse bool) ([]byte, error) {
	patch, err := parseGitTextPatch(raw)
	if err != nil {
		return nil, err
	}
	if len(lines) == 0 && (hunk < 0 || hunk >= len(patch.hunks)) {
		return nil, errGitPatchUnsupported
	}
	selected := make(map[ipc.GitPatchLine]bool, len(lines))
	for _, line := range lines {
		if line.Hunk < 0 || line.Hunk >= len(patch.hunks) || line.Line < 0 {
			return nil, errGitPatchUnsupported
		}
		selected[line] = true
	}
	var body bytes.Buffer
	changeOffset := 0
	outputExists := true
	null := []byte("/dev/null")
	outputPath := patch.newPath
	if reverse {
		outputPath = patch.oldPath
	}
	for number, h := range patch.hunks {
		inputCount, inputStart := h.oldCount, h.oldStart
		if reverse {
			inputCount, inputStart = h.newCount, h.newStart
		}
		rows := make([]gitPatchRow, 0, len(h.rows))
		changed := false
		outCount := 0
		for _, row := range h.rows {
			if reverse {
				row.sign = reverseGitSign(row.sign)
			}
			line := ipc.GitPatchLine{Hunk: number, Line: row.raw}
			keep := len(lines) == 0 && number == hunk || selected[line]
			if keep && row.sign != ' ' {
				delete(selected, line)
				changed = true
			} else if row.sign == '+' {
				continue
			} else {
				row.sign = ' '
			}
			if row.sign != '-' {
				outCount++
			}
			if reverse {
				row.sign = reverseGitSign(row.sign)
			}
			rows = append(rows, row)
		}
		if !changed {
			continue
		}
		if bytes.Equal(outputPath, null) && outCount == 0 {
			outputExists = false
		}
		boundary := gitRangeBoundary(inputStart, inputCount)
		oldStart, oldCount := inputStart, inputCount
		newStart, newCount := gitRangeStart(boundary+changeOffset, outCount), outCount
		changeOffset += outCount - inputCount
		if reverse {
			oldStart, newStart = newStart, oldStart
			oldCount, newCount = newCount, oldCount
		}
		fmt.Fprintf(&body, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for _, row := range rows {
			body.WriteByte(row.sign)
			body.Write(row.text)
			body.WriteByte('\n')
			if row.noNewline {
				body.WriteString("\\ No newline at end of file\n")
			}
		}
	}
	if body.Len() == 0 || len(selected) != 0 {
		return nil, errGitPatchUnsupported
	}
	// A partial edit of a creation or deletion can leave an existing file.
	// In that case both headers name the same path and no mode change applies.
	oldPath, newPath := patch.oldPath, patch.newPath
	if outputExists && bytes.Equal(outputPath, null) {
		if reverse {
			oldPath = gitPatchPathSide(newPath, 'a')
		} else {
			newPath = gitPatchPathSide(oldPath, 'b')
		}
	}
	var result bytes.Buffer
	result.Write(patch.diff)
	result.WriteByte('\n')
	switch {
	case bytes.Equal(oldPath, null):
		fmt.Fprintf(&result, "new file mode %s\n", patch.mode)
	case bytes.Equal(newPath, null):
		fmt.Fprintf(&result, "deleted file mode %s\n", patch.mode)
	}
	fmt.Fprintf(&result, "--- %s\n+++ %s\n", oldPath, newPath)
	result.Write(body.Bytes())
	return result.Bytes(), nil
}

func gitPatchPathSide(path []byte, side byte) []byte {
	path = bytes.Clone(path)
	if path[0] == '"' {
		path[1] = side
	} else {
		path[0] = side
	}
	return path
}

func gitApplySelection(ctx context.Context, repo *gitWriteRepo, req ipc.GitWriteRequest) ipc.GitWriteResult {
	reverse := req.Action != ipc.GitStageSelection
	valid := req.Action == ipc.GitStageSelection && (req.Diff == ipc.WorktreeDiff || req.Diff == ipc.UntrackedDiff) ||
		req.Action == ipc.GitUnstageSelection && req.Diff == ipc.StagedDiff ||
		req.Action == ipc.GitDiscardSelection && (req.Diff == ipc.WorktreeDiff || req.Diff == ipc.UntrackedDiff)
	if !valid || len(req.Paths) != 1 {
		return gitWriteError(ctx, "selection-unavailable", errGitPatchUnsupported)
	}
	read, err := openGit(ctx, repo.inspectionDir)
	if err != nil {
		return gitWriteError(ctx, "repository-unavailable", err)
	}
	root, err := os.OpenRoot(repo.inspectionDir)
	if err != nil {
		return gitWriteError(ctx, "invalid-root", err)
	}
	defer root.Close()
	diff, err := read.diff(ctx, root, ipc.InspectionRequest{Path: req.Paths[0], Diff: req.Diff})
	if err != nil {
		return gitWriteError(ctx, "git-diff", err)
	}
	if diff.PatchToken == "" {
		return gitWriteError(ctx, "selection-unavailable", errGitPatchUnsupported)
	}
	if diff.PatchToken != req.Token {
		return ipc.GitWriteResult{Status: ipc.GitWriteConflict, Code: "diff-changed"}
	}
	if req.Diff == ipc.UntrackedDiff {
		path, err := gitWorktreePath(req.Paths[0])
		if err != nil {
			return gitWriteError(ctx, "selection-unavailable", err)
		}
		out, err := read.run(ctx, nil, gitPatchMax, "ls-files", "-z", "--", filepath.ToSlash(path))
		if err != nil {
			return gitWriteError(ctx, "git-status", err)
		}
		if len(out) > 0 {
			return ipc.GitWriteResult{Status: ipc.GitWriteConflict, Code: "diff-changed"}
		}
	}
	patch, err := selectGitPatch(diff.Patch, req.Hunk, req.Lines, reverse)
	if err != nil {
		return gitWriteError(ctx, "selection-unavailable", err)
	}
	if req.Action == ipc.GitDiscardSelection && req.Diff == ipc.UntrackedDiff && bytes.Contains(patch, []byte("\n--- /dev/null\n")) {
		return gitWriteError(ctx, "use-trash", errGitPatchUnsupported)
	}
	args := []string{"apply", "--whitespace=nowarn", "--unidiff-zero"}
	if req.Diff == ipc.UntrackedDiff && read.prefix != "" {
		args = append(args, "--directory="+strings.TrimSuffix(read.prefix, "/"))
	}
	if req.Action != ipc.GitDiscardSelection {
		args = append(args, "--cached")
	}
	if reverse {
		args = append(args, "-R")
	}
	return repo.run(ctx, bytes.NewReader(patch), append(args, "-")...)
}
