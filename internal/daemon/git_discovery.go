package daemon

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/ipc"
)

const (
	discoveryDepth = 3
	discoveryCount = 200
)

var ignoredRepositoryDirectories = []string{"node_modules", "vendor", "build", "dist", "target", "__pycache__"}

// protectedHomeDirectories are macOS folders guarded by privacy prompts
// (TCC). A background repository scan that walks into them makes the system
// ask for access every time, so discovery skips them when it starts at the
// home directory; opening such a folder directly still works.
var protectedHomeDirectories = []string{
	"Desktop", "Documents", "Downloads", "Library", "Movies", "Music", "Pictures", "Public",
	"Applications", "Mobile Documents",
}

func discoverRepositories(ctx context.Context, root *os.Root, ignored []string, progress func(ipc.GitRepositoryEntry)) ipc.GitDiscovery {
	return discoverRepositoriesSkipping(ctx, root, ignored, nil, progress)
}

func discoverRepositoriesSkipping(ctx context.Context, root *os.Root, ignored, topLevel []string, progress func(ipc.GitRepositoryEntry)) ipc.GitDiscovery {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var result ipc.GitDiscovery
	dirs := []string{"."}
	visited := 0
scan:
	for depth := 0; depth <= discoveryDepth && len(dirs) != 0; depth++ {
		var next []string
		for _, directory := range dirs {
			if ctx.Err() != nil || visited >= 12000 || len(result.Entries) >= discoveryCount {
				result.Limited = true
				break scan
			}
			visited++
			if entry, ok := inspectRepositoryDirectory(ctx, root, directory); ok {
				result.Entries = append(result.Entries, entry)
				if progress != nil {
					progress(entry)
				}
			}
			if depth == discoveryDepth {
				continue
			}
			file, err := root.Open(directory)
			if err != nil {
				continue
			}
			items, _ := file.ReadDir(4096)
			_ = file.Close()
			if len(items) == 4096 {
				result.Limited = true
			}
			for _, item := range items {
				name := item.Name()
				if depth == 0 && slices.Contains(topLevel, name) {
					continue
				}
				if item.IsDir() && !strings.HasPrefix(name, ".") &&
					!slices.Contains(ignoredRepositoryDirectories, name) && !slices.Contains(ignored, name) {
					if len(next) >= 12000 {
						result.Limited = true
						break
					}
					next = append(next, filepath.Join(directory, name))
				}
			}
		}
		dirs = next
	}
	slices.SortFunc(result.Entries, func(a, b ipc.GitRepositoryEntry) int {
		return bytes.Compare(a.Path, b.Path)
	})
	return result
}

func inspectRepositoryDirectory(ctx context.Context, root *os.Root, directory string) (ipc.GitRepositoryEntry, bool) {
	if node, err := root.Lstat(directory); err != nil || !node.IsDir() {
		return ipc.GitRepositoryEntry{}, false
	}
	info, err := root.Lstat(filepath.Join(directory, ".git"))
	if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
		return ipc.GitRepositoryEntry{}, false
	}
	kind := "repository"
	var parent []byte
	if info.Mode().IsRegular() {
		if info.Size() > 8192 {
			return ipc.GitRepositoryEntry{}, false
		}
		pointer, err := root.ReadFile(filepath.Join(directory, ".git"))
		target, ok := strings.CutPrefix(strings.TrimSpace(string(pointer)), "gitdir:")
		if err != nil || !ok || strings.TrimSpace(target) == "" {
			return ipc.GitRepositoryEntry{}, false
		}
		target = filepath.Clean(strings.TrimSpace(target))
		if !filepath.IsAbs(target) {
			target = filepath.Join(root.Name(), directory, target)
		}
		target = filepath.ToSlash(target)
		if strings.HasSuffix(filepath.ToSlash(filepath.Dir(strings.TrimSuffix(target, "/"))), "/worktrees") {
			kind = "worktree"
		} else if strings.Contains(target, "/modules/") {
			kind = "submodule"
		}
		if top, _, ok := strings.Cut(target, "/.git/"); ok {
			if relative, err := filepath.Rel(root.Name(), filepath.FromSlash(top)); err == nil && filepath.IsLocal(relative) {
				parent = []byte(filepath.ToSlash(relative))
			}
		}
	}
	resolved, err := resolveInspectionPath(root, []byte(directory))
	if err != nil || !resolved.Directory {
		return ipc.GitRepositoryEntry{}, false
	}
	entry := ipc.GitRepositoryEntry{Path: []byte(filepath.ToSlash(directory)), Parent: parent, Kind: kind}
	repo, err := openGit(ctx, string(resolved.Absolute))
	if err == nil && repo.exists {
		if status, err := repo.status(ctx); err == nil {
			entry.Branch = status.Branch
			entry.Changes = len(status.Changes)
			if status.Detached {
				entry.Branch = "HEAD"
			}
		}
	}
	return entry, true
}

func listWorktrees(ctx context.Context, repo gitRepository, root *os.Root) ([]ipc.GitRepositoryEntry, error) {
	data, err := repo.run(ctx, nil, 256<<10, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	var result []ipc.GitRepositoryEntry
	var current ipc.GitRepositoryEntry
	for field := range bytes.SplitSeq(data, []byte{0}) {
		key, value, _ := bytes.Cut(field, []byte{' '})
		switch string(key) {
		case "worktree":
			// Git prints forward slashes on Windows; compare and report worktrees with native separators.
			current = ipc.GitRepositoryEntry{Path: []byte(filepath.FromSlash(string(value))), Kind: "worktree"}
		case "branch":
			current.Branch = strings.TrimPrefix(string(value), "refs/heads/")
		case "detached":
			current.Branch = "HEAD"
		case "":
			if len(current.Path) == 0 {
				continue
			}
			if root != nil {
				relative, err := filepath.Rel(root.Name(), string(current.Path))
				if err != nil || !filepath.IsLocal(relative) || relative == "." {
					current = ipc.GitRepositoryEntry{}
					continue
				}
				resolved, err := resolveInspectionPath(root, []byte(relative))
				if err != nil || string(resolved.Absolute) != string(current.Path) {
					current = ipc.GitRepositoryEntry{}
					continue
				}
				current.Path = []byte(filepath.ToSlash(relative))
			}
			result = append(result, current)
			current = ipc.GitRepositoryEntry{}
		}
	}
	return result, nil
}

// discoveryTopLevelSkips returns the top-level folders a scan rooted at dir
// leaves alone: the privacy-protected home folders when dir is the home
// directory on macOS.
func discoveryTopLevelSkips(dir string) []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	if a, err := filepath.EvalSymlinks(home); err == nil {
		home = a
	}
	if b, err := filepath.EvalSymlinks(dir); err == nil {
		dir = b
	}
	if filepath.Clean(dir) != filepath.Clean(home) {
		return nil
	}
	return protectedHomeDirectories
}
