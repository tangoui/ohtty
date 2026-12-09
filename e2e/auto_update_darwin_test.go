package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/update"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/service/updater"
)

func TestE2EAutoUpdatePreservesPTY(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	tan, err := exec.LookPath("tan")
	if err != nil {
		t.Fatal(err)
	}
	tmp, err := os.MkdirTemp("/tmp", "oht-update-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	dir, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "home")
	root := filepath.Join(dir, "profile")
	profile, err := ipc.NewProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{home, filepath.Join(root, "updates")} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "updates", "preferences.json"), []byte(`{"mode":"auto"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	pub, key, err := updater.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	var manifest atomic.Pointer[[]byte]
	var requested atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			data := manifest.Load()
			if data == nil {
				http.NotFound(w, r)
				return
			}
			requested.Add(1)
			_, _ = w.Write(*data)
		case "/old.zip", "/new.zip":
			http.ServeFile(w, r, filepath.Join(dir, filepath.Base(r.URL.Path)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	// Overlay the trust root and idle threshold at compile time. The release
	// executable does not accept an environment override for either setting.
	repo, err := filepath.Abs(repositoryRoot)
	if err != nil {
		t.Fatal(err)
	}
	replacements := map[string]string{}
	for _, item := range []struct {
		name       string
		old, value string
	}{
		{"release.go", strconv.Quote(update.ManifestURL), strconv.Quote(server.URL + "/latest.json")},
		{"controller.go", "idleInterval = 5 * time.Minute", "idleInterval = 0 * time.Minute"},
	} {
		source := filepath.Join(repo, "internal/core/update", item.name)
		content, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), item.old) {
			t.Fatalf("missing overlay input %q in %s", item.old, source)
		}
		updated := strings.Replace(string(content), item.old, item.value, 1)
		if item.name == "release.go" {
			updated = strings.Replace(updated, strconv.Quote(update.PublicKey), strconv.Quote(pub), 1)
		}
		target := filepath.Join(dir, item.name)
		if err := os.WriteFile(target, []byte(updated), 0o600); err != nil {
			t.Fatal(err)
		}
		replacements[source] = target
	}
	// Allow only this test runner to seed the isolated profile through the
	// legacy desktop API. The window and installer still use OS role checks.
	runner, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	runner, err = filepath.EvalSymlinks(runner)
	if err != nil {
		t.Fatal(err)
	}
	desktopFixture := filepath.Join(dir, "ai_desktop_prod.go")
	trust := fmt.Sprintf(`package daemon
import "github.com/tangoui/ohtty/internal/core/ipc"
func isDesktopTestPeer(p ipc.ProcessIdentity) bool { return p.PID == %d && sameExecutable(p.Executable, %q) }
func devDesktopFixtureRole(ipc.ProcessIdentity) desktopRole { return desktopUnknown }
`, os.Getpid(), runner)
	if err := os.WriteFile(desktopFixture, []byte(trust), 0600); err != nil {
		t.Fatal(err)
	}
	replacements[filepath.Join(repo, "internal/ui/daemon/ai_desktop_prod.go")] = desktopFixture
	overlay, err := json.Marshal(struct{ Replace map[string]string }{replacements})
	if err != nil {
		t.Fatal(err)
	}
	overlayPath := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(overlayPath, overlay, 0o600); err != nil {
		t.Fatal(err)
	}
	command := func(args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Env = append(os.Environ(), "GOFLAGS=-overlay="+overlayPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", args, err, out)
		}
	}
	build := filepath.Join(dir, "build")
	command(tan, "build", "-C", repo, "-platform", "darwin/"+runtime.GOARCH, "-o", build)
	old := filepath.Join(build, "darwin-"+runtime.GOARCH, "ohtty.app")
	_, oldVersion := update.Installation(filepath.Join(old, "Contents/MacOS/ohtty"))
	newVersion := "99.0.0"
	newApp := filepath.Join(dir, "new", "ohtty.app")
	command("/usr/bin/ditto", old, newApp)
	helper := "Contents/Helpers/ohtty.app"
	for _, app := range []string{filepath.Join(newApp, helper), newApp} {
		for _, property := range []string{"CFBundleShortVersionString", "CFBundleVersion"} {
			command("/usr/libexec/PlistBuddy", "-c", "Set :"+property+" "+newVersion, filepath.Join(app, "Contents/Info.plist"))
		}
		command("/usr/bin/codesign", "--force", "--sign", "-", app)
	}
	manifestFor := func(app, name, version string) []byte {
		t.Helper()
		command("/usr/bin/codesign", "--verify", "--deep", "--strict", app)
		archive := filepath.Join(dir, name)
		command("/usr/bin/ditto", "-c", "-k", "--norsrc", "--keepParent", app, archive)
		file, err := updater.FileInfo(archive, server.URL+"/"+name)
		if err != nil {
			t.Fatal(err)
		}
		digest, err := updater.TreeDigest(app)
		if err != nil {
			t.Fatal(err)
		}
		body, err := updater.SignManifest(key, &updater.Manifest{
			App: update.AppID, Version: version, Notes: "Local update fixture", PubDate: time.Now(),
			Platforms: map[string]updater.Asset{"darwin-" + runtime.GOARCH: {File: file, Format: updater.FormatApp, TreeSHA256: digest}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	oldManifest := manifestFor(old, "old.zip", oldVersion)
	newManifest := manifestFor(newApp, "new.zip", newVersion)
	manifest.Store(&oldManifest)
	installed := filepath.Join(dir, "installation", "ohtty.app")
	command("/usr/bin/ditto", old, installed)
	main := filepath.Join(installed, "Contents/MacOS/ohtty")
	logPath := filepath.Join(dir, "process.log")
	log, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	start := func(binary, role string) {
		t.Helper()
		cmd := exec.Command(main, "exec-clean", binary, role, "--data-dir", root)
		cmd.Env = append(os.Environ(),
			"HOME="+home, "CODEX_HOME="+filepath.Join(home, ".codex"),
			"CLAUDE_CONFIG_DIR="+filepath.Join(home, ".claude"),
			"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
			"TANGO_LAUNCH_BACKGROUND=1", "TANGO_AUTOMATION=", "TANGO_AUTOMATION_TOKEN_FILE=")
		cmd.Stdout, cmd.Stderr = log, log
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = cmd.Wait() }()
		t.Cleanup(func() { _ = cmd.Process.Kill() })
	}
	call := func(op ipc.Control) (ipc.Result, error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		conn, err := client.Dial(ctx, profile)
		if err != nil {
			return ipc.Result{}, err
		}
		defer conn.Close()
		var result ipc.Result
		err = conn.Call(ctx, op, &result)
		return result, err
	}
	wait := func(label string, ready func() bool) {
		t.Helper()
		for stop := time.Now().Add(65 * time.Second); time.Now().Before(stop); {
			if ready() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		failure, _ := os.ReadFile(filepath.Join(root, "updates", "failure"))
		logged, _ := os.ReadFile(logPath)
		t.Fatalf("waiting for %s (manifest requests=%d): %s\n%s", label, requested.Load(), failure, logged)
	}
	t.Cleanup(func() {
		_, _ = call(ipc.Control{Op: "shutdownAll"})
		out, _ := exec.Command("/bin/ps", "-ww", "-axo", "pid=,args=").Output()
		for line := range strings.Lines(string(out)) {
			id, args, _ := strings.Cut(strings.TrimSpace(line), " ")
			if strings.HasPrefix(strings.TrimSpace(args), main+" window ") && strings.Contains(args, "--data-dir "+root) {
				if pid, err := strconv.Atoi(id); err == nil {
					_ = syscall.Kill(pid, syscall.SIGTERM)
				}
			}
		}
	})
	start(filepath.Join(installed, helper, "Contents/MacOS/ohtty"), "daemon")
	var oldDaemon int
	var loggedOriginalError bool
	wait("original daemon", func() bool {
		result, err := call(ipc.Control{Op: "updateProcess"})
		if err != nil && strings.Contains(err.Error(), "invalid ohtty protocol") && !loggedOriginalError {
			t.Logf("original daemon rejected test IPC: %v", err)
			loggedOriginalError = true
		}
		if err != nil || result.UpdateProcess == nil || result.UpdateProcess.Version != oldVersion {
			return false
		}
		oldDaemon = result.UpdateProcess.PID
		return true
	})
	created, err := call(ipc.Control{Op: "create", Dir: home, Name: "Update fixture", Command: model.Command{Kind: model.Shell}})
	if err != nil {
		t.Fatal(err)
	}
	hostState := func() ipc.HostState {
		var state ipc.HostState
		data, _ := os.ReadFile(filepath.Join(root, ipc.HostProfile(profile, created.PaneID).Socket+".state"))
		_ = json.Unmarshal(data, &state)
		return state
	}
	before := hostState()
	if before.PID <= 1 || before.HostPID <= 1 {
		t.Fatalf("missing PTY processes: %+v", before)
	}
	t.Cleanup(func() {
		if strings.Contains(processCommand(before.HostPID), root) {
			_ = syscall.Kill(before.HostPID, syscall.SIGTERM)
		}
	})
	manifest.Store(&newManifest)
	start(main, "window")
	wait("new window confirmed and backup retired", func() bool {
		_, version := update.Installation(main)
		stages, _ := filepath.Glob(filepath.Join(filepath.Dir(installed), ".ohtty-update-*"))
		if version != newVersion || len(stages) != 0 {
			return false
		}
		result, err := call(ipc.Control{Op: "updateProcess"})
		return err == nil && result.UpdateProcess != nil && result.UpdateProcess.Version == newVersion && result.UpdateProcess.PID != oldDaemon
	})
	after := hostState()
	if after.HostPID != before.HostPID || after.PID != before.PID || after.Instance != before.Instance {
		t.Fatalf("the update replaced the session processes: before %+v, after %+v", before, after)
	}
	conn, err := client.Dial(t.Context(), profile)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	stream, err := conn.Attach(t.Context(), created.PaneID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := fmt.Fprintf(stream, "printf 'UPDATED_%%s\\n' \"$$\"\n"); err != nil {
		t.Fatal(err)
	}
	requirePTYText(t, stream, fmt.Sprintf("UPDATED_%d", before.PID))
	t.Logf("updated %s to %s; retained PTY host %d and shell %d", oldVersion, newVersion, before.HostPID, before.PID)
}
