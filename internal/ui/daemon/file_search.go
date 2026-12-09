package daemon

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

func searchInspectionFiles(ctx context.Context, root *os.Root, req ipc.InspectionRequest) (ipc.FileSearch, error) {
	var result ipc.FileSearch
	start, err := inspectionPath(req.Path, true)
	if err != nil {
		return result, err
	}
	name := strings.TrimSpace(req.Query)
	if name == "" || len(name) > 1024 || req.Root == "" {
		return result, i18n.NewError("backend.searchTextRequired")
	}
	query := strings.ToLower(name)
	const maxBytes = 32 << 20
	const maxFile = 512 << 10
	const maxVisited = 8192
	visited, remainingBytes := 0, maxBytes
	err = fs.WalkDir(root.FS(), filepath.ToSlash(start), func(file string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if file == filepath.ToSlash(start) {
				return walkErr
			}
			return nil
		}
		visited++
		if visited > maxVisited || remainingBytes <= 0 || len(result.Matches) >= 120 {
			result.Limited = true
			return fs.SkipAll
		}
		name := path.Base(file)
		if strings.EqualFold(name, ".git") || req.HideDotfiles && strings.HasPrefix(name, ".") && name != "." {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil || info.Size() > maxFile {
			return nil
		}
		opened, _, err := openPreviewFile(root, filepath.FromSlash(file))
		if err != nil || opened == nil {
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(opened, maxFile+1))
		opened.Close()
		if err != nil || len(data) > maxFile || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return nil
		}
		remainingBytes -= len(data)
		lineNumber := 0
		for line := range bytes.SplitSeq(data, []byte{'\n'}) {
			lineNumber++
			if strings.Contains(strings.ToLower(string(line)), query) {
				line = bytes.TrimSpace(line)
				if len(line) > 500 {
					line = line[:500]
				}
				result.Matches = append(result.Matches, ipc.FileMatch{Path: []byte(file), Line: lineNumber, Text: string(line)})
				if len(result.Matches) >= 120 {
					result.Limited = true
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	return result, err
}
