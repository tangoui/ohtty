package agent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/childproc"
	"github.com/tangoui/ohtty/internal/envscrub"
)

type Host struct {
	GOOS, GUIPath, LoginPath, PathExt string
	Version                           bool
}
type Instance struct {
	AgentID                                                  ID
	Path, RealPath, Fingerprint, Version, Source, SearchPath string
	VersionKey                                               string `json:"-"`
}
type Inventory struct {
	Tool       Descriptor
	GUI, Login Instance
	Status     string
	Preferred  string
	Update     string
}

func (i Inventory) Selected() Instance {
	if i.Preferred != "" && i.Login.Path == i.Preferred {
		return i.Login
	}
	if i.GUI.Path != "" {
		return i.GUI
	}
	return i.Login
}
func Probe(ctx context.Context, host Host, id ID) (Inventory, error) {
	item, ok := Lookup(id)
	if !ok {
		return Inventory{}, errors.New("unknown AI tool")
	}
	if host.GOOS == "" {
		host.GOOS = runtime.GOOS
	}
	inv := Inventory{Tool: item, GUI: findInstance(host, item, host.GUIPath), Login: findInstance(host, item, host.LoginPath)}
	switch {
	case inv.GUI.Path == "" && inv.Login.Path == "":
		inv.Status = "missing"
	case inv.GUI.Path == "":
		inv.Status = "login-only"
	case inv.Login.Path == "":
		inv.Status = "gui-only"
	case inv.GUI.RealPath != inv.Login.RealPath:
		inv.Status = "different"
	default:
		inv.Status = "same"
	}
	if host.Version {
		inv.GUI.Version = readVersion(ctx, inv.GUI)
		if inv.GUI.RealPath == inv.Login.RealPath {
			inv.Login.Version = inv.GUI.Version
		} else {
			inv.Login.Version = readVersion(ctx, inv.Login)
		}
	}
	return inv, nil
}
func findInstance(host Host, item Descriptor, path string) Instance {
	names := []string{item.Program}
	if item.Alias != "" {
		names = append(names, item.Alias)
	}
	extensions := []string{""}
	if host.GOOS == "windows" {
		// Like exec.LookPath: Windows starts only files with an executable
		// extension. npm puts an extensionless shell script for Git Bash
		// next to the .cmd launcher, and CreateProcess cannot run it.
		extensions = nil
		ext := host.PathExt
		if ext == "" {
			ext = ".COM;.EXE;.BAT;.CMD"
		}
		for _, value := range strings.Split(ext, ";") {
			if !strings.HasPrefix(value, ".") || strings.ContainsAny(value, "/\\") {
				continue
			}
			extensions = append(extensions, value, strings.ToLower(value))
		}
	}
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, name := range names {
			for _, ext := range extensions {
				candidate := filepath.Join(dir, name+ext)
				stat, err := os.Stat(candidate)
				if err != nil || !stat.Mode().IsRegular() || host.GOOS != "windows" && stat.Mode().Perm()&0111 == 0 {
					continue
				}
				real, err := filepath.EvalSymlinks(candidate)
				if err != nil {
					continue
				}
				fingerprint := fmt.Appendf(nil, "%s\x00%s\x00%d\x00%d\x00%d", candidate, real, stat.Size(), stat.ModTime().UnixNano(), stat.Mode())
				versionKey := versionFingerprint(real, fmt.Sprintf("%d:%d", stat.ModTime().UnixNano(), stat.Size()))
				return Instance{AgentID: item.ID, Path: candidate, RealPath: real, SearchPath: path, Source: installSource(real), Fingerprint: fmt.Sprintf("%x", sha256.Sum256(fingerprint)), VersionKey: versionKey}
			}
		}
	}
	return Instance{AgentID: item.ID}
}
func installSource(path string) string {
	path = "/" + strings.ToLower(filepath.ToSlash(path)) + "/"
	switch {
	case strings.Contains(path, "/caskroom/"):
		return "brew-cask"
	case strings.Contains(path, "/cellar/"):
		return "brew"
	case strings.Contains(path, "/node_modules/"):
		return "npm"
	case strings.Contains(path, "/winget/packages/"):
		return "winget"
	default:
		return "unknown"
	}
}

var semanticVersion = regexp.MustCompile(`\b[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?\b`)

func readVersion(ctx context.Context, instance Instance) string {
	version, _ := ReadVersion(ctx, instance)
	return version
}

func ReadVersion(ctx context.Context, instance Instance) (string, bool) {
	if instance.Path == "" {
		return "", false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := childproc.Background(exec.CommandContext(ctx, instance.Path, "--version"))
	cmd.Env = append(envscrub.Environ(), "PATH="+instance.SearchPath)
	cmd.WaitDelay = 250 * time.Millisecond
	var output versionOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	if cmd.Run() != nil {
		return "", false
	}
	return ParseVersion(string(output)), true
}

func ParseVersion(output string) string { return semanticVersion.FindString(output) }

func versionFingerprint(real, identity string) string {
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%s\x00%s", real, identity)))
}

type versionOutput []byte

func (out *versionOutput) Write(data []byte) (int, error) {
	count := min(len(data), 4096-len(*out))
	*out = append(*out, data[:count]...)
	return len(data), nil
}
