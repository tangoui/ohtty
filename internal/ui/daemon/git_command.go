package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/tangoui/ohtty/internal/core/childproc"
	"github.com/tangoui/ohtty/internal/core/envscrub"
)

const gitOutputMax = 3 << 20

var errGitOutputLimit = errors.New("Git output limit exceeded")

type gitRepository struct {
	outputOffset            int64
	remoteRange             func(context.Context, int64, int, []string) ([]byte, error)
	remoteRun               func(context.Context, []byte, int, []string) ([]byte, error)
	remotePreview           func(string) (gitDiffSide, error)
	executable, dir, prefix string
	exists                  bool
	legacyRemote            bool
	canonicalRemotePatch    bool
	config                  []string
}

func openGit(ctx context.Context, dir string) (gitRepository, error) {
	executable, err := exec.LookPath("git")
	if err != nil {
		return gitRepository{}, errors.New("Git executable is unavailable")
	}
	repo := gitRepository{executable: executable, dir: dir}
	out, err := repo.run(ctx, nil, 64<<10, "rev-parse", "--is-inside-work-tree", "--show-prefix")
	if gitExitCode(err) == 128 && strings.Contains(err.Error(), "not a git repository") {
		return repo, nil
	}
	if err != nil {
		return repo, err
	}
	inside, prefix, _ := bytes.Cut(out, []byte{'\n'})
	repo.exists = string(inside) == "true"
	repo.prefix = string(bytes.TrimSuffix(prefix, []byte{'\n'}))
	return repo, nil
}

func (repo gitRepository) run(ctx context.Context, stdin []byte, limit int, args ...string) ([]byte, error) {
	commandCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	argv := []string{
		"--no-pager", "--no-optional-locks", "-C", repo.dir,
		"-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false",
		"-c", "core.hooksPath=" + os.DevNull, "-c", "protocol.allow=never",
		"-c", "maintenance.auto=false", "-c", "gc.auto=0",
	}
	argv = append(argv, repo.config...)
	if repo.remoteRun != nil {
		for i, arg := range argv {
			if strings.HasPrefix(arg, "core.hooksPath=") {
				argv[i] = "core.hooksPath=/dev/null"
			}
		}
		if repo.outputOffset > 0 && repo.remoteRange != nil {
			return repo.remoteRange(commandCtx, repo.outputOffset, limit, append(argv, args...))
		}
		return repo.remoteRun(commandCtx, stdin, limit, append(argv, args...))
	}
	cmd := childproc.Background(exec.CommandContext(commandCtx, repo.executable, append(argv, args...)...))
	cmd.Env = inspectionGitEnv()
	if args[0] == "check-ignore" {
		cmd.Env = append(cmd.Env, "GIT_LITERAL_PATHSPECS=0")
	}
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.WaitDelay = 200 * time.Millisecond
	out := gitOutput{remaining: limit, skip: repo.outputOffset, stop: stop}
	stderr := gitOutput{remaining: 4096, stop: stop}
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	switch {
	case out.exceeded || stderr.exceeded:
		return out.buffer.Bytes(), errGitOutputLimit
	case commandCtx.Err() != nil:
		return nil, commandCtx.Err()
	case err != nil:
		return out.buffer.Bytes(), fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.buffer.String()))
	}
	return out.buffer.Bytes(), nil
}

// A read-only Git status may compare worktree contents to the index and
// ordinarily honors repository clean/process filters during that comparison.
func (repo gitRepository) filterOverrides(ctx context.Context) ([]string, error) {
	out, err := repo.run(ctx, nil, 64<<10, "config", "--null", "--name-only", "--get-regexp", "^filter\\..*\\.(clean|smudge|process|required)$")
	if gitExitCode(err) == 1 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var args []string
	for key := range strings.SplitSeq(string(out), "\x00") {
		i := strings.LastIndexByte(key, '.')
		if i <= len("filter.") || !strings.HasPrefix(key, "filter.") || strings.Contains(key, "=") {
			continue
		}
		name := key[:i]
		if seen[name] {
			continue
		}
		seen[name] = true
		args = append(args, "-c", name+".clean=", "-c", name+".process=", "-c", name+".required=false")
	}
	return args, nil
}

func inspectionGitEnv() []string {
	inherited := envscrub.Environ()
	env := make([]string, 0, len(inherited)+9)
	for _, entry := range inherited {
		key, _, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		if !strings.HasPrefix(key, "GIT_") && key != "LC_ALL" {
			env = append(env, entry)
		}
	}
	return append(env, "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0",
		"GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_LITERAL_PATHSPECS=1",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_PROTOCOL_FROM_USER=0")
}

type gitOutput struct {
	skip      int64
	buffer    bytes.Buffer
	remaining int
	exceeded  bool
	stop      context.CancelFunc
}

func (out *gitOutput) Write(data []byte) (int, error) {
	skipped := int(min(int64(len(data)), out.skip))
	out.skip -= int64(skipped)
	data = data[skipped:]
	n := min(len(data), out.remaining)
	out.buffer.Write(data[:n])
	out.remaining -= n
	if n != len(data) {
		out.exceeded = true
		out.stop()
		return n + skipped, io.ErrShortWrite
	}
	return n + skipped, nil
}

func gitExitCode(err error) int {
	var remote remoteGitExit
	if errors.As(err, &remote) {
		return int(remote)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return 0
}

func (repo gitRepository) relative(path string) string {
	return repo.prefix + filepath.ToSlash(path)
}
