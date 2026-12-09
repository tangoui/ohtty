package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/legacyapp"
	"github.com/tangoui/ohtty/internal/core/model"
)

func TestE2ERenameInstalledApps(t *testing.T) {
	oldApp, newApp := os.Getenv("OHTTY_RENAME_OLD_APP"), os.Getenv("OHTTY_RENAME_NEW_APP")
	if oldApp == "" || newApp == "" {
		t.Skip("set OHTTY_RENAME_OLD_APP and OHTTY_RENAME_NEW_APP to packaged fixtures")
	}
	home, err := os.MkdirTemp("/private/tmp", "t30-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	// Tango keeps the single-instance socket in the temp directory.
	t.Setenv("TMPDIR", home)
	legacyRoot := filepath.Join(home, ".ohssh")
	root := filepath.Join(home, ".ohtty")
	apps := filepath.Join(home, "Applications")
	legacy := filepath.Join(apps, legacyapp.BundleName)
	legacyProgram := filepath.Join(legacy, "Contents", "MacOS", "ohssh")
	program := filepath.Join(apps, "ohtty.app", "Contents", "MacOS", "ohtty")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", args[0], err, out)
		} else if len(out) != 0 {
			t.Log(strings.TrimSpace(string(out)))
		}
	}
	run("/usr/bin/ditto", oldApp, legacy)
	claude := filepath.Join(home, "claude")
	if err := os.WriteFile(claude, []byte("#!/bin/sh\nprintf 'SIMULATED_AGENT_READY\\n'\nexec sleep 600\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	old := exec.Command(filepath.Join(legacy, "Contents", "Helpers", "ohssh.app", "Contents", "MacOS", "ohssh"), "daemon")
	old.Stdout, old.Stderr = os.Stderr, os.Stderr
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = old.Process.Kill(); _ = old.Wait() })
	oldProfile := ipc.Profile{Root: legacyRoot}
	remote := waitRenameIPC(t, oldProfile)
	defer remote.Close()
	call := func(remote *client.Client, request ipc.Control) ipc.Result {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		var result ipc.Result
		if err := remote.Call(ctx, request, &result); err != nil {
			t.Fatalf("%s: %v", request.Op, err)
		}
		return result
	}
	host := func(profile ipc.Profile, pane string) ipc.HostState {
		t.Helper()
		path := filepath.Join(profile.Root, ipc.HostProfile(profile, pane).Socket+".state")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var state ipc.HostState
		if err := json.Unmarshal(data, &state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	type pane struct {
		entry ipc.Result
		state ipc.HostState
	}
	var panes []pane
	for index, kind := range []model.CommandKind{model.Shell, model.Shell, model.Claude} {
		entry := call(remote, ipc.Control{Op: "create", Dir: home, Name: fmt.Sprintf("Rename fixture %d", index), Command: model.Command{Kind: kind}})
		stream, err := remote.Attach(t.Context(), entry.PaneID, false)
		if err != nil {
			t.Fatal(err)
		}
		if kind == model.Shell {
			if _, err := stream.Write([]byte("printf 'PRE_%s\\n' UPGRADE\n")); err != nil {
				t.Fatal(err)
			}
			requirePTYText(t, stream, "PRE_UPGRADE")
		} else {
			requirePTYText(t, stream, "SIMULATED_AGENT_READY")
		}
		state := host(oldProfile, entry.PaneID)
		if state.PID <= 1 || state.HostPID <= 1 || state.Instance == "" {
			t.Fatalf("invalid old host identity: %+v", state)
		}
		t.Cleanup(func() {
			// These are children of the isolated fixture daemon.
			_ = syscall.Kill(state.HostPID, syscall.SIGTERM)
			_ = syscall.Kill(state.PID, syscall.SIGTERM)
		})
		panes = append(panes, pane{entry, state})
	}
	run("sh", filepath.Join(repositoryRoot, "scripts", "install-rename.sh"), "--applications-dir", apps, newApp)
	migrated, err := ipc.NewProfile("")
	if err != nil || migrated.Root != root || migrated.LegacyRoot != legacyRoot || !legacyapp.Installed(legacy) {
		t.Fatalf("profile=%v compatibility bundle=%v error=%v", migrated, legacyapp.Installed(legacy), err)
	}
	remote = waitRenameIPC(t, migrated)
	defer remote.Close()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = remote.Call(ctx, ipc.Control{Op: "shutdownAll"}, nil)
		select {
		case <-remote.Done():
		case <-ctx.Done():
		}
	}()
	for i, pane := range panes {
		next := host(migrated, pane.entry.PaneID)
		if next.PID != pane.state.PID || next.HostPID != pane.state.HostPID || next.Instance != pane.state.Instance {
			t.Fatalf("pane %d was replaced: %+v -> %+v", i, pane.state, next)
		}
		t.Logf("pane %d kept host PID %d and child PID %d", i, next.HostPID, next.PID)
		stream, err := remote.Attach(t.Context(), pane.entry.PaneID, false)
		if err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			if _, err := stream.Write([]byte("printf 'POST_%s\\n' UPGRADE\n")); err != nil {
				t.Fatal(err)
			}
			requirePTYText(t, stream, "POST_UPGRADE")
		} else {
			requirePTYText(t, stream, "SIMULATED_AGENT_READY")
		}
	}
	status, err := legacyapp.Check(home, program)
	if err != nil || status.Sessions != 3 || status.CanRemove {
		t.Fatalf("legacy status=%+v, err=%v", status, err)
	}
	for i, item := range panes[:2] {
		env := append(os.Environ(), "OHSSH_IPC_ENDPOINT="+legacyRoot, "OHSSH_PANE_ID="+item.entry.PaneID,
			"OHSSH_SESSION_ID="+item.entry.SessionID, "OHSSH_PANE_INSTANCE="+item.state.Instance)
		cmd := exec.Command(legacyProgram, "notify", "claude", `{"hook_event_name":"Notification","notification_type":"permission_prompt","message":"rename fixture"}`)
		eventSource := "claude"
		if i == 1 {
			stamp := filepath.Join(home, "notified")
			cmd = exec.Command(legacyProgram, "notify-chain", "/bin/sh", "-c", "touch \"$1\"", "notify-fixture", stamp,
				`{"type":"agent-turn-complete","thread-id":"test-thread","last-assistant-message":"rename fixture"}`)
			eventSource = "codex"
			t.Cleanup(func() {
				if _, err := os.Stat(stamp); err != nil {
					t.Errorf("original notification chain did not execute: %v", err)
				}
			})
		}
		cmd.Env = env
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("legacy notify failed: %v: %s", err, output)
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			state := call(remote, ipc.Control{Op: "list"}).State
			if state.Attention.Latest[item.entry.PaneID].Source == eventSource {
				t.Logf("old %s notification reached renamed daemon", eventSource)
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("legacy %s notification did not reach the renamed daemon", eventSource)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	settings := filepath.Join(home, ".claude", "settings.json")
	if err := os.Mkdir(filepath.Dir(settings), 0700); err != nil {
		t.Fatal(err)
	}
	oldHook, err := json.Marshal("'" + legacyProgram + "' notify claude")
	if err != nil {
		t.Fatal(err)
	}
	settingsData := fmt.Appendf(nil, `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":%s}]}]}}`, oldHook)
	if err := os.WriteFile(settings, settingsData, 0600); err != nil {
		t.Fatal(err)
	}
	for _, item := range panes {
		call(remote, ipc.Control{Op: "closeSession", SessionID: item.entry.SessionID})
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, err = legacyapp.Check(home, program)
		if err != nil {
			t.Fatal(err)
		}
		if status.Sessions == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("legacy sessions did not exit: %+v", status)
		}
		time.Sleep(40 * time.Millisecond)
	}
	if status.CanRemove {
		t.Fatal("compatibility bundle could be removed before hook migration")
	}
	run(program, "hooks", "migrate", "--apply")
	if err := legacyapp.Remove(home, program); err != nil || legacyapp.Installed(legacy) {
		t.Fatalf("removing compatibility bundle after sessions and hooks: %v", err)
	}
}

func waitRenameIPC(t *testing.T, profile ipc.Profile) *client.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	for attempt := 1; ctx.Err() == nil; attempt++ {
		retry, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		remote, err := client.Dial(retry, profile)
		cancel()
		if err == nil {
			return remote
		}
		if attempt == 1 {
			t.Log("waiting for daemon at " + profile.Root + " with test PID " + strconv.Itoa(os.Getpid()))
		}
		time.Sleep(35 * time.Millisecond)
	}
	t.Fatal("daemon did not accept connections")
	return nil
}
