package update

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"github.com/tangoui/ohtty/internal/core/i18n"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/tango/service/updater"
	"golang.org/x/sys/unix"
)

const stagePrefix = ".ohtty-update-"
const installerReady = "installer-ready"
const windowReady = "window-ready"

var unwritable = i18n.NewError("updateErrors.appNotWritable")

func MarkWindowReady(path, version string) error {
	if !filepath.IsAbs(path) || filepath.Base(path) != windowReady ||
		!strings.HasPrefix(filepath.Base(filepath.Dir(path)), stagePrefix) {
		return errors.New("invalid update readiness location")
	}
	return writeState(path, []byte(version))
}

func discardStage(dir string) {
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func downloadBundle(ctx context.Context, source *updater.Updater, release *updater.Release, bundle string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	real, err := filepath.EvalSymlinks(bundle)
	if err != nil || real != bundle {
		return "", unwritable
	}
	stage, err := os.MkdirTemp(filepath.Dir(bundle), stagePrefix)
	if err != nil {
		return "", unwritable
	}
	keep := false
	defer func() {
		if !keep {
			discardStage(stage)
		}
	}()
	payload, err := source.Download(ctx, release, stage)
	if err != nil {
		return "", err
	}
	extracted := filepath.Join(stage, "extracted")
	if err := os.Mkdir(extracted, 0o700); err != nil {
		return "", err
	}
	candidate, err := updater.Unpack(payload.Path, extracted)
	if err != nil {
		return "", err
	}
	digest, err := updater.TreeDigest(candidate)
	if err != nil {
		return "", err
	}
	if release.TreeSHA256 == "" || digest != release.TreeSHA256 {
		return "", i18n.NewError("updateErrors.bundleDirectory")
	}
	if err := verifyBundle(ctx, candidate, bundle, release.Version); err != nil {
		return "", err
	}
	if err := os.Rename(candidate, filepath.Join(stage, filepath.Base(bundle))); err != nil {
		return "", err
	}
	if err := os.Remove(payload.Path); err != nil {
		return "", err
	}
	keep = true
	return stage, nil
}

func verifyBundle(ctx context.Context, candidate, installed, version string) error {
	app, err := readBundleInfo(candidate)
	if err != nil || app.ID != AppID || app.Version != version {
		return i18n.NewError("updateErrors.bundleIdentity")
	}
	helper, err := readBundleInfo(filepath.Join(candidate, "Contents/Helpers/ohtty.app"))
	if err != nil || helper.ID != AppID+".daemon" || helper.Version != version {
		return i18n.NewError("updateErrors.helperIdentity")
	}
	for _, relative := range []string{appExecutable, daemonExecutable} {
		info, err := os.Lstat(filepath.Join(candidate, relative))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			return i18n.NewError("updateErrors.bundleMissingFile", "file", relative)
		}
	}
	if out, err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", candidate).CombinedOutput(); err != nil {
		return i18n.WrapError(err, "updateErrors.signatureInvalid", "error", err, "detail", strings.TrimSpace(string(out)))
	}
	old, err := signedTeam(ctx, installed)
	if err != nil || old == "" {
		return err
	}
	next, err := signedTeam(ctx, candidate)
	if err != nil {
		return err
	}
	if old != next {
		return i18n.NewError("updateErrors.signingTeam")
	}
	return nil
}

func signedTeam(ctx context.Context, path string) (string, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/codesign", "-dv", "--verbose=2", path).CombinedOutput()
	if err != nil {
		return "", i18n.WrapError(err, "updateErrors.readSignature", "error", err, "detail", strings.TrimSpace(string(out)))
	}
	for line := range strings.Lines(string(out)) {
		if value, found := strings.CutPrefix(strings.TrimSpace(line), "TeamIdentifier="); found && value != "not set" {
			return value, nil
		}
	}
	return "", nil
}

func beginInstall(ctx context.Context, stage, bundle, oldVersion, version string, profile ipc.Profile) error {
	exe := filepath.Join(bundle, appExecutable)
	args := []string{"exec-clean", exe, "apply-update", stage, oldVersion, version, strconv.Itoa(os.Getpid())}
	if profile.Scope != "" {
		args = append(args, profile.Root)
	}
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(filepath.Join(stage, installerReady)); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			return ctx.Err()
		case err := <-exited:
			data, _ := os.ReadFile(filepath.Join(stage, "preflight-error"))
			if len(data) != 0 {
				var reason i18n.ErrorVersions
				if json.Unmarshal(data, &reason) == nil && reason.Original != "" {
					return reason
				}
				return errors.New(string(data))
			}
			return i18n.NewError("updateErrors.startInstaller", "error", err)
		case <-ticker.C:
		}
	}
}

func RunInstaller(args []string) error {
	if len(args) != 4 && len(args) != 5 {
		return errors.New("invalid update arguments")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	bundle, current := Installation(exe)
	stage, oldVersion, version := args[0], args[1], args[2]
	order, versionErr := updater.CompareVersions(oldVersion, version)
	if bundle == "" || current != oldVersion || versionErr != nil || order >= 0 ||
		filepath.Dir(stage) != filepath.Dir(bundle) || !strings.HasPrefix(filepath.Base(stage), stagePrefix) {
		return errors.New("invalid update location or version")
	}
	info, err := os.Lstat(stage)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return errors.New("invalid update staging directory")
	}
	windowPID, err := strconv.Atoi(args[3])
	if err != nil || windowPID != os.Getppid() || windowPID <= 1 {
		return errors.New("invalid update requester")
	}
	root := ""
	if len(args) == 5 {
		root = args[4]
	}
	profile, err := ipc.NewProfile(root)
	if err != nil {
		return err
	}
	err = install(stage, bundle, oldVersion, version, profile, windowPID)
	if err != nil {
		if _, stageErr := os.Stat(stage); stageErr == nil {
			if _, statErr := os.Stat(filepath.Join(stage, installerReady)); errors.Is(statErr, os.ErrNotExist) {
				data, _ := json.Marshal(i18n.Versions(err))
				_ = writeState(filepath.Join(stage, "preflight-error"), data)
			}
		}
	}
	return err
}

func install(stage, bundle, oldVersion, version string, profile ipc.Profile, windowPID int) error {
	lockPath := filepath.Join(filepath.Dir(bundle), ".ohtty-install.lock")
	fd, err := unix.Open(lockPath, unix.O_CREAT|unix.O_WRONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return unwritable
	}
	defer unix.Close(fd)
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return i18n.NewError("updateErrors.installInProgress")
	}
	candidate := filepath.Join(stage, filepath.Base(bundle))
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := verifyBundle(ctx, candidate, bundle, version); err != nil {
		return err
	}
	daemon, err := daemonInfo(ctx, profile)
	if err != nil || daemon.Version != oldVersion {
		return i18n.NewError("updateErrors.serviceNotReady")
	}
	hosts, err := bundleProcesses(ctx, bundle, windowPID, daemon.PID)
	if err != nil {
		return err
	}
	failure := filepath.Join(profile.Root, "updates", "failure")
	report := func(reason error) {
		data, _ := json.Marshal(installFailure{Version: version, Message: reason.Error(), MessageEnglish: i18n.ErrorText(i18n.English, reason)})
		_ = writeState(failure, data)
	}
	if err := os.WriteFile(filepath.Join(stage, installerReady), nil, 0o600); err != nil {
		return err
	}
	// Ownership transferred to the worker. Keep the backup if exchanging it back fails.
	keepBackup := false
	defer func() {
		if !keepBackup {
			discardStage(stage)
		}
	}()
	ctx, cancelWait := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelWait()
	if err := waitForExit(ctx, windowPID); err != nil {
		report(i18n.NewError("updateErrors.windowStillOpen"))
		return err
	}
	failAndReopen := func(cause error) error {
		report(cause)
		restart, cancel := context.WithTimeout(context.Background(), startupTimeout)
		defer cancel()
		return errors.Join(cause, reopenOld(restart, bundle, oldVersion, profile))
	}
	if err := shutdownDaemon(ctx, profile, daemon.PID); err != nil {
		return failAndReopen(i18n.WrapError(err, "updateErrors.serviceStillRunning", "error", err))
	}
	// Recheck for a window or helper opened during shutdown. Include hosts
	// created between staging and the moment the old daemon stopped.
	if current, err := bundleProcesses(ctx, bundle, 0, 0); err != nil {
		return failAndReopen(err)
	} else {
		for pid := range current {
			hosts[pid] = struct{}{}
		}
	}
	var next children
	err = replaceAndStart(context.Background(), func() error {
		err := unix.RenamexNp(bundle, candidate, unix.RENAME_SWAP)
		if err == nil {
			keepBackup = !keepBackup
		}
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) || errors.Is(err, unix.EROFS) {
			return errors.Join(unwritable, err)
		}
		return err
	}, func(ctx context.Context) error {
		if !keepBackup {
			report(i18n.NewError("updateErrors.restoredOldVersion"))
			return reopenOld(ctx, bundle, oldVersion, profile)
		}
		var err error
		next, err = launchAndWait(ctx, bundle, version, profile, filepath.Join(stage, windowReady))
		return err
	}, func() {
		next.stop(profile)
	}, func() error {
		for pid := range hosts {
			if !running(pid) {
				return i18n.NewError("updateErrors.missingSessionHost", "pid", pid)
			}
		}
		return nil
	})
	if err == nil {
		keepBackup = false
		_ = os.Remove(failure)
	} else {
		report(err)
	}
	return err
}

type child struct {
	process *os.Process
	done    chan struct{}
}

type children struct {
	daemon, window child
}

func launchRole(bundle, role string, profile ipc.Profile, ready string) (child, error) {
	exe := filepath.Join(bundle, appExecutable)
	binary := exe
	if role == "daemon" {
		binary = filepath.Join(bundle, daemonExecutable)
	}
	args := []string{"exec-clean", binary, role}
	if profile.Scope != "" {
		args = append(args, "--data-dir", profile.Root)
	}
	if ready != "" {
		args = append(args, "--update-ready", ready)
	}
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(), "TANGO_AUTOMATION=", "TANGO_AUTOMATION_TOKEN_FILE=")
	if err := cmd.Start(); err != nil {
		return child{}, err
	}
	c := child{process: cmd.Process, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(c.done)
	}()
	return c, nil
}

func launchAndWait(ctx context.Context, bundle, version string, profile ipc.Profile, ready string) (children, error) {
	ctx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	var started children
	var err error
	started.daemon, err = launchRole(bundle, "daemon", profile, "")
	if err != nil {
		return started, err
	}
	if err := waitForDaemon(ctx, profile, version, started.daemon); err != nil {
		return started, err
	}
	started.window, err = launchRole(bundle, "window", profile, ready)
	if err != nil {
		return started, err
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		data, err := os.ReadFile(ready)
		if err == nil && string(data) == version && running(started.window.process.Pid) && running(started.daemon.process.Pid) {
			return started, nil
		}
		select {
		case <-started.window.done:
			return started, i18n.NewError("updateErrors.newWindowExited")
		case <-started.daemon.done:
			return started, i18n.NewError("updateErrors.newServiceExited")
		case <-ctx.Done():
			return started, i18n.NewError("updateErrors.windowTimeout")
		case <-ticker.C:
		}
	}
}

func (started children) stop(profile ipc.Profile) {
	if started.window.process != nil {
		_ = started.window.process.Kill()
		<-started.window.done
	}
	if started.daemon.process != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := shutdownDaemon(ctx, profile, started.daemon.process.Pid); err != nil {
			_ = started.daemon.process.Kill()
		}
		<-started.daemon.done
	}
}

func reopenOld(ctx context.Context, bundle, version string, profile ipc.Profile) error {
	info, err := daemonInfo(ctx, profile)
	if err != nil || info.Version != version {
		daemon, err := launchRole(bundle, "daemon", profile, "")
		if err != nil {
			return err
		}
		if err := waitForDaemon(ctx, profile, version, daemon); err != nil {
			return err
		}
	}
	_, err = launchRole(bundle, "window", profile, "")
	return err
}

func daemonInfo(ctx context.Context, profile ipc.Profile) (ipc.UpdateProcess, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	remote, err := client.Dial(ctx, profile)
	if err != nil {
		return ipc.UpdateProcess{}, err
	}
	defer remote.Close()
	return readDaemonInfo(ctx, remote)
}

func readDaemonInfo(ctx context.Context, remote *client.Client) (ipc.UpdateProcess, error) {
	var result ipc.Result
	err := remote.Call(ctx, ipc.Control{Op: "updateProcess"}, &result)
	if err == nil && (result.UpdateProcess == nil || result.UpdateProcess.PID <= 1) {
		err = i18n.NewError("updateErrors.serviceStateMissing")
	}
	if err != nil {
		return ipc.UpdateProcess{}, err
	}
	return *result.UpdateProcess, nil
}

func shutdownDaemon(ctx context.Context, profile ipc.Profile, pid int) error {
	if !running(pid) {
		return nil
	}
	remote, err := client.Dial(ctx, profile)
	if err != nil {
		return err
	}
	defer remote.Close()
	info, err := readDaemonInfo(ctx, remote)
	if err != nil {
		return err
	}
	if info.PID != pid {
		return i18n.NewError("updateErrors.serviceReplaced")
	}
	err = remote.Call(ctx, ipc.Control{Op: "shutdown"}, nil)
	if err != nil && running(pid) {
		return err
	}
	return waitForExit(ctx, pid)
}

func waitForDaemon(ctx context.Context, profile ipc.Profile, version string, process child) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		info, err := daemonInfo(ctx, profile)
		if err == nil && info.PID == process.process.Pid && info.Version == version {
			return nil
		}
		select {
		case <-process.done:
			return i18n.NewError("updateErrors.serviceExited")
		case <-ctx.Done():
			return i18n.NewError("updateErrors.serviceTimeout")
		case <-ticker.C:
		}
	}
}

func running(pid int) bool {
	err := unix.Kill(pid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}

func waitForExit(ctx context.Context, pid int) error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for running(pid) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return nil
}

func bundleProcesses(ctx context.Context, bundle string, windowPID, daemonPID int) (map[int]struct{}, error) {
	out, err := exec.CommandContext(ctx, "/bin/ps", "-ww", "-axo", "pid=,args=").Output()
	if err != nil {
		return nil, err
	}
	hosts := make(map[int]struct{})
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		number, args, ok := strings.Cut(strings.TrimSpace(scanner.Text()), " ")
		if !ok {
			continue
		}
		pid, err := strconv.Atoi(number)
		if err != nil || pid == os.Getpid() {
			continue
		}
		args = strings.TrimSpace(args)
		for _, relative := range []string{appExecutable, daemonExecutable} {
			rest, match := strings.CutPrefix(args, filepath.Join(bundle, relative))
			if !match || rest != "" && rest[0] != ' ' {
				continue
			}
			role, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
			switch role {
			case "pty-host", "chat-host":
				hosts[pid] = struct{}{}
			case "", "window", "daemon":
				if pid != windowPID && pid != daemonPID {
					return nil, i18n.NewError("updateErrors.appInUse")
				}
			default:
				// The desktop roles also accept a flag as their first argument.
				if strings.HasPrefix(role, "-") && pid != windowPID && pid != daemonPID {
					return nil, i18n.NewError("updateErrors.appInUse")
				}
			}
		}
	}
	return hosts, scanner.Err()
}
