package daemon

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

const directoryEntryLimit = 10000

type directoryOptions struct {
	respectIgnore, hideDotfiles bool
}

func listDirectory(ctx context.Context, root *os.Root, path string, options directoryOptions) (ipc.Directory, error) {
	dir, err := root.OpenRoot(path)
	if err != nil {
		return ipc.Directory{}, err
	}
	defer dir.Close()
	file, err := dir.Open(".")
	if err != nil {
		return ipc.Directory{}, err
	}
	defer file.Close()
	names, err := file.ReadDir(directoryEntryLimit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return ipc.Directory{}, err
	}
	result := ipc.Directory{Limited: len(names) > directoryEntryLimit}
	names = names[:min(len(names), directoryEntryLimit)]
	var paths bytes.Buffer
	for _, entry := range names {
		if strings.EqualFold(entry.Name(), ".git") || options.hideDotfiles && strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		relative := filepath.Join(path, entry.Name())
		isDir := entry.IsDir()
		if entry.Type()&os.ModeSymlink != 0 {
			if info, err := root.Stat(relative); err == nil {
				isDir = info.IsDir()
			}
		}
		result.Entries = append(result.Entries, ipc.DirectoryEntry{Name: []byte(entry.Name()), Dir: isDir})
		if options.respectIgnore {
			paths.WriteString("./")
			paths.WriteString(filepath.ToSlash(relative))
			paths.WriteByte(0)
		}
	}
	if options.respectIgnore && paths.Len() != 0 {
		ignored, err := ignoredFilePaths(ctx, root.Name(), paths.Bytes())
		if err != nil {
			return ipc.Directory{}, err
		}
		filtered := result.Entries[:0]
		for _, entry := range result.Entries {
			if !ignored[filepath.ToSlash(filepath.Join(path, string(entry.Name)))] {
				filtered = append(filtered, entry)
			}
		}
		result.Entries = filtered
	}
	sort.Slice(result.Entries, func(i, j int) bool {
		a, b := result.Entries[i], result.Entries[j]
		if a.Dir != b.Dir {
			return a.Dir
		}
		return naturalNameCompare(a.Name, b.Name) < 0
	})
	return result, nil
}

func naturalNameCompare(a, b []byte) int {
	left, right := a, b
	for len(left) > 0 && len(right) > 0 {
		if asciiDigit(left[0]) && asciiDigit(right[0]) {
			i, j := digitRun(left), digitRun(right)
			x, y := bytes.TrimLeft(left[:i], "0"), bytes.TrimLeft(right[:j], "0")
			if len(x) != len(y) {
				return len(x) - len(y)
			}
			if order := bytes.Compare(x, y); order != 0 {
				return order
			}
			left, right = left[i:], right[j:]
			continue
		}
		if left[0] != right[0] {
			return int(left[0]) - int(right[0])
		}
		left, right = left[1:], right[1:]
	}
	if len(left) != len(right) {
		return len(left) - len(right)
	}
	return bytes.Compare(a, b)
}

func asciiDigit(b byte) bool { return '0' <= b && b <= '9' }

func digitRun(name []byte) int {
	for i, b := range name {
		if !asciiDigit(b) {
			return i
		}
	}
	return len(name)
}

// openPreviewFile returns the metadata alone for a special file.
func openPreviewFile(root *os.Root, path string) (*os.File, os.FileInfo, error) {
	info, err := root.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, info, nil
	}
	file, err := root.OpenFile(path, os.O_RDONLY|nonBlockingRead, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err = file.Stat()
	if err == nil && info.Mode().IsRegular() {
		return file, info, nil
	}
	file.Close()
	if err != nil {
		return nil, nil, err
	}
	return nil, info, nil
}

func readFilePreview(root *os.Root, path string) (ipc.FilePreview, error) {
	file, info, err := openPreviewFile(root, path)
	if err != nil {
		return ipc.FilePreview{}, err
	}
	if file == nil {
		return ipc.FilePreview{Size: info.Size(), Special: specialFileType(info.Mode())}, nil
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, ipc.FilePreviewMax+utf8.UTFMax))
	if err != nil {
		return ipc.FilePreview{}, err
	}
	result := ipc.FilePreview{
		Size:      max(info.Size(), int64(len(data))),
		MIME:      http.DetectContentType(data),
		Truncated: max(info.Size(), int64(len(data))) > ipc.FilePreviewMax,
	}
	if result.Truncated && len(data) > ipc.FilePreviewMax {
		end := ipc.FilePreviewMax
		for end > ipc.FilePreviewMax-utf8.UTFMax && !utf8.RuneStart(data[end]) {
			end--
		}
		data = data[:end]
	}
	result.Binary = isBinary(data)
	if !result.Binary || (!result.Truncated && isPreviewImage(result.MIME)) {
		result.Data = data
	}
	if result.Binary && result.MIME == "application/octet-stream" {
		if typ := mime.TypeByExtension(filepath.Ext(path)); typ != "" {
			result.MIME = typ
		}
	}
	return result, nil
}

func specialFileType(mode os.FileMode) string {
	switch {
	case mode.IsDir():
		return "directory"
	case mode&os.ModeNamedPipe != 0:
		return "pipe"
	case mode&os.ModeSocket != 0:
		return "socket"
	case mode&os.ModeDevice != 0:
		return "device"
	}
	return "special"
}

func isPreviewImage(mime string) bool {
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

func isBinary(data []byte) bool {
	if !utf8.Valid(data) {
		return true
	}
	for _, b := range data {
		if b < 32 && !strings.ContainsRune("\t\r\n\f\b\x1b", rune(b)) {
			return true
		}
	}
	return false
}

func ignoredFilePaths(ctx context.Context, dir string, stdin []byte) (map[string]bool, error) {
	repo, err := openGit(ctx, dir)
	if err != nil || !repo.exists {
		// File inspection remains usable on machines without Git.
		return nil, nil
	}
	return gitIgnoredFilePaths(ctx, repo, stdin)
}

func gitIgnoredFilePaths(ctx context.Context, repo gitRepository, stdin []byte) (map[string]bool, error) {
	out, err := repo.run(ctx, stdin, gitOutputMax, "check-ignore", "-z", "--stdin")
	if gitExitCode(err) == 1 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ignored := make(map[string]bool)
	for record := range bytes.SplitSeq(out, []byte{0}) {
		if len(record) != 0 {
			ignored[strings.TrimPrefix(string(record), "./")] = true
		}
	}
	return ignored, nil
}
