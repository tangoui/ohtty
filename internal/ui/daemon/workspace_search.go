package daemon

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

const (
	workspaceMatchLimit  = 120
	workspaceVisitLimit  = 40_000
	workspaceSearchBytes = 128 << 20
)

func searchWorkspaceFiles(ctx context.Context, root *os.Root, req ipc.InspectionRequest, names bool, progress func([]ipc.FileMatch)) (ipc.FileSearch, error) {
	var result ipc.FileSearch
	start, err := inspectionPath(req.Path, true)
	if err != nil {
		return result, err
	}
	if _, err := editPathInfo(root, start); err != nil {
		return result, err
	}
	recent := names && req.RecentFiles
	if (!recent && req.Query == "") || len(req.Query) > 1024 || req.Root == "" {
		return result, i18n.NewError("fileWorkspace.invalidQuery")
	}
	limit := workspaceMatchLimit
	if req.Limit > 0 {
		limit = min(limit, req.Limit)
	}
	var expression *regexp.Regexp
	if !names {
		pattern := req.Query
		if !req.SearchRegex {
			pattern = regexp.QuoteMeta(pattern)
		}
		if !req.SearchCase {
			pattern = "(?i:" + pattern + ")"
		}
		expression, err = regexp.Compile(pattern)
		if err != nil {
			return result, i18n.WrapError(err, "fileWorkspace.invalidPattern", "error", err)
		}
	}
	var repo gitRepository
	if req.RespectIgnore {
		var cleanup func()
		repo, cleanup = workspaceIgnoreRepository(ctx, root.Name())
		defer cleanup()
	}
	scan := workspaceScan{ctx: ctx, root: root, repo: repo, hidden: req.HideDotfiles, oneDirectory: recent}
	if recent {
		return recentlyModifiedFiles(&scan, start, limit)
	}
	remaining, sent := workspaceSearchBytes, 0
	flush := func() {
		if progress != nil && sent < len(result.Matches) {
			progress(slices.Clone(result.Matches[sent:]))
			sent = len(result.Matches)
		}
	}
	add := func(match ipc.FileMatch) bool {
		if len(result.Matches) >= limit {
			result.Limited = true
			return false
		}
		result.Matches = append(result.Matches, match)
		if len(result.Matches)-sent == 12 {
			flush()
		}
		return ctx.Err() == nil
	}
	err = scan.walk(start, func(file string, entry fs.DirEntry) bool {
		if names {
			name := strings.ToValidUTF8(entry.Name(), "�")
			if ranges := fuzzyFileName(name, req.Query); len(ranges) != 0 {
				return add(ipc.FileMatch{Path: []byte(filepath.ToSlash(file)), Text: name, Ranges: ranges})
			}
			return true
		}
		data := workspaceSearchFile(root, file)
		if data == nil {
			return true
		}
		remaining -= len(data)
		if remaining < 0 {
			result.Limited = true
			return false
		}
		lineNumber := 0
		for raw := range bytes.SplitSeq(data, []byte{'\n'}) {
			if ctx.Err() != nil {
				return false
			}
			lineNumber++
			line := strings.TrimSuffix(string(raw), "\r")
			if match, ok := workspaceLineMatch(expression, line, req.SearchWholeWord); ok {
				match.Path, match.Line = []byte(filepath.ToSlash(file)), lineNumber
				if !add(match) {
					return false
				}
			}
		}
		flush()
		return ctx.Err() == nil
	})
	flush()
	result.Limited = result.Limited || scan.visited >= workspaceVisitLimit
	return result, err
}

func recentlyModifiedFiles(scan *workspaceScan, start string, limit int) (ipc.FileSearch, error) {
	type candidate struct {
		path, name string
		modified   time.Time
	}
	var files []candidate
	err := scan.walk(start, func(file string, entry fs.DirEntry) bool {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			files = append(files, candidate{filepath.ToSlash(file), entry.Name(), info.ModTime()})
		}
		return true
	})
	slices.SortStableFunc(files, func(a, b candidate) int { return b.modified.Compare(a.modified) })
	result := ipc.FileSearch{Limited: len(files) > limit || scan.visited >= workspaceVisitLimit}
	for _, file := range files[:min(len(files), limit)] {
		result.Matches = append(result.Matches, ipc.FileMatch{Path: []byte(file.path), Text: file.name})
	}
	return result, err
}

type workspaceScan struct {
	ctx          context.Context
	root         *os.Root
	repo         gitRepository
	hidden       bool
	oneDirectory bool
	visited      int
}

func (s *workspaceScan) walk(start string, visit func(string, fs.DirEntry) bool) error {
	dirs := []string{start}
	for len(dirs) != 0 && s.visited < workspaceVisitLimit {
		dir := dirs[0]
		dirs = dirs[1:]
		if err := s.ctx.Err(); err != nil {
			return err
		}
		opened, err := s.root.Open(dir)
		if err != nil {
			if dir == start {
				return err
			}
			continue
		}
		entries, err := opened.ReadDir(workspaceVisitLimit - s.visited)
		opened.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			if dir == start {
				return err
			}
			continue
		}
		s.visited += len(entries)
		slices.SortFunc(entries, func(a, b fs.DirEntry) int { return naturalNameCompare([]byte(a.Name()), []byte(b.Name())) })
		entries = slices.DeleteFunc(entries, func(entry fs.DirEntry) bool {
			return strings.EqualFold(entry.Name(), ".git") || s.hidden && strings.HasPrefix(entry.Name(), ".") ||
				!entry.IsDir() && !entry.Type().IsRegular()
		})
		ignored, err := s.ignored(dir, entries)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := s.ctx.Err(); err != nil {
				return err
			}
			file := filepath.Join(dir, entry.Name())
			if ignored[filepath.ToSlash(file)] {
				continue
			}
			if entry.IsDir() {
				if !s.oneDirectory {
					dirs = append(dirs, file)
				}
			} else if !visit(file, entry) {
				return s.ctx.Err()
			}
		}
	}
	return s.ctx.Err()
}

func workspaceIgnoreRepository(ctx context.Context, dir string) (gitRepository, func()) {
	repo, err := openGit(ctx, dir)
	if err != nil || repo.exists {
		return repo, func() {}
	}
	// Git can evaluate the same ignore syntax for a plain folder using
	// temporary repository metadata outside the folder.
	tmp, err := os.MkdirTemp("", "ohtty-search-ignore-")
	if err != nil {
		return repo, func() {}
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }
	metadata := gitRepository{executable: repo.executable, dir: tmp}
	if _, err = metadata.run(ctx, nil, 4096, "init", "-q", "--bare", "--template="); err != nil {
		return repo, cleanup
	}
	repo.config = []string{"--git-dir=" + tmp, "--work-tree=" + dir}
	repo.exists = true
	return repo, cleanup
}

func (s *workspaceScan) ignored(dir string, entries []fs.DirEntry) (map[string]bool, error) {
	if !s.repo.exists || len(entries) == 0 {
		return nil, nil
	}
	var ignored map[string]bool
	for batch := range slices.Chunk(entries, 512) {
		var paths bytes.Buffer
		for _, entry := range batch {
			paths.WriteString("./")
			paths.WriteString(filepath.ToSlash(filepath.Join(dir, entry.Name())))
			paths.WriteByte(0)
		}
		found, err := gitIgnoredFilePaths(s.ctx, s.repo, paths.Bytes())
		if err != nil {
			return nil, err
		}
		if ignored == nil {
			ignored = found
		} else {
			for name := range found {
				ignored[name] = true
			}
		}
	}
	return ignored, nil
}

func fuzzyFileName(name, query string) []ipc.FileMatchRange {
	var ranges []ipc.FileMatchRange
	target := []rune(strings.ToLower(query))
	if len(target) == 0 {
		return nil
	}
	for offset, r := range name {
		if unicode.ToLower(r) != target[len(ranges)] {
			continue
		}
		ranges = append(ranges, ipc.FileMatchRange{Start: offset, End: offset + utf8.RuneLen(r)})
		if len(ranges) == len(target) {
			return ranges
		}
	}
	return nil
}

func workspaceSearchFile(root *os.Root, path string) []byte {
	file, info, err := openPreviewFile(root, path)
	if err != nil || file == nil {
		return nil
	}
	defer file.Close()
	if info.Size() > ipc.FileDocumentMax {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, ipc.FileDocumentMax+1))
	if err != nil || len(data) > ipc.FileDocumentMax || isBinary(data) {
		return nil
	}
	return data
}

func workspaceLineMatch(expression *regexp.Regexp, line string, wholeWord bool) (ipc.FileMatch, bool) {
	var candidates [][]int
	if !wholeWord && len(line) > 4096 {
		if hit := expression.FindStringIndex(line); hit != nil {
			candidates = [][]int{hit}
		}
	} else {
		// A generated file can have a multi-megabyte line. Bound the
		// allocation for expressions that match nearly every character.
		candidates = expression.FindAllStringIndex(line, 100_000)
	}
	if wholeWord {
		candidates = slices.DeleteFunc(candidates, func(hit []int) bool {
			before, _ := utf8.DecodeLastRuneInString(line[:hit[0]])
			after, _ := utf8.DecodeRuneInString(line[hit[1]:])
			return searchWordRune(before) || searchWordRune(after)
		})
	}
	if len(candidates) == 0 {
		return ipc.FileMatch{}, false
	}
	first := candidates[0][0]
	start, end := max(0, first-100), min(len(line), first+500)
	for start < len(line) && !utf8.RuneStart(line[start]) {
		start++
	}
	for end < len(line) && !utf8.RuneStart(line[end]) {
		end++
	}
	var ranges []ipc.FileMatchRange
	for _, hit := range candidates {
		if hit[0] >= end || len(ranges) == 32 {
			break
		}
		if hit[0] != hit[1] {
			ranges = append(ranges, ipc.FileMatchRange{Start: hit[0] - start, End: min(hit[1], end) - start})
		}
	}
	return ipc.FileMatch{Text: line[start:end], Ranges: ranges}, true
}

func searchWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

// Search clients use one connection per query. Closing it cancels traversal
// and any Git ignore command in flight.
func (d *Daemon) serveWorkspaceSearch(peer *ipc.Peer, id uint64, req ipc.Control, caps uint64) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		result := d.inspectWithProgress(ctx, req, nil, func(batch []ipc.FileMatch) {
			if !peer.Send(ipc.Marshal(ipc.FileSearchProgress, id, 0, 0, batch)) {
				cancel()
			}
		})
		frames, err := ipc.InspectionFrames(id, chatProjection(result, caps))
		if err != nil {
			frames = []ipc.Frame{ipc.Marshal(ipc.Response, id, 0, 0, fail(err))}
		}
		peer.SendInspection(frames)
	}()
	_, _ = peer.Read()
	cancel()
	<-done
}
