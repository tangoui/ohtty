package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/core/agent/claude"
	"github.com/tangoui/ohtty/internal/core/client"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
	"github.com/tangoui/ohtty/internal/ui/daemon"
	"github.com/tangoui/tango/automation"
	"github.com/tangoui/tango/sys/pty"
	"github.com/tangoui/tango/ui/a11y"
)

func TestE2EFilesWorkbenchAI(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	for _, appearance := range []string{"light", "dark"} {
		for _, width := range []int{1100, 1440} {
			t.Run(fmt.Sprintf("%s-%d", appearance, width), func(t *testing.T) {
				fixtureHome := filesWorkbenchHome(t)
				isolateGitWorkbenchTools(t)
				t.Setenv("TANGO_LAUNCH_BACKGROUND", "0")
				t.Setenv("OHTTY_E2E_WINDOW_WIDTH", fmt.Sprint(width))
				repo := filepath.Join(fixtureHome, "work")
				fixtureDir := filepath.Join(fixtureHome, "bin")
				for _, dir := range []string{repo, fixtureDir, filepath.Join(fixtureHome, ".codex", "sessions")} {
					if err := os.MkdirAll(dir, 0700); err != nil {
						t.Fatal(err)
					}
				}
				t.Setenv("PATH", fixtureDir+":"+os.Getenv("PATH"))
				filesAIIsolateLoginPath(t)
				script := "#!/bin/sh\nwhile IFS= read -r line; do :; done\n"
				if err := os.WriteFile(filepath.Join(fixtureDir, "claude"), []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
				cmd := exec.CommandContext(t.Context(), "git", "-C", repo, "init", "-b", "main")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git init: %v %s", err, out)
				}

				instances := make(chan string, 1)
				profile, desktop, remote := workspaceFixtureWithDaemon(t, nil, func(db *store.Store, _ ipc.Profile) (*daemon.Daemon, error) {
					return daemon.Open(db, func(options pty.Options) (daemon.Process, error) {
						for _, entry := range options.Env {
							if value, ok := strings.CutPrefix(entry, "OHTTY_PANE_INSTANCE="); ok {
								select {
								case instances <- value:
								default:
								}
							}
						}
						return pty.Start(options)
					})
				})
				call := func(req ipc.Control) ipc.Result {
					t.Helper()
					var out ipc.Result
					if err := remote.Call(t.Context(), req, &out); err != nil {
						t.Fatalf("%s: %v", req.Op, err)
					}
					return out
				}
				created := call(ipc.Control{Op: "create", Dir: repo, Name: "文件工作台", Command: model.Command{Kind: model.Claude}})
				session := created.SessionID
				state := desktop.State()
				pane := state.Session(session).AllPanes()[0]
				var instance string
				select {
				case instance = <-instances:
				default:
					t.Fatal("fixture PTY launched without an instance ID")
				}
				transcript := filepath.Join(fixtureHome, ".claude", "projects", claude.EncodedProject(repo), pane.AgentID+".jsonl")
				if err := os.MkdirAll(filepath.Dir(transcript), 0700); err != nil {
					t.Fatal(err)
				}
				files := call(ipc.Control{Op: "openInspectionTab", SessionID: session, TabKind: model.FilesTab,
					Inspect: ipc.InspectionRequest{UseSessionDir: true}})
				hook := func(turn string, start bool) {
					report := ipc.HookReport{Agent: model.Claude, AgentID: pane.AgentID, Instance: instance, TurnID: turn}
					if start {
						report.Prompt, report.Event = true, "UserPromptSubmit"
					} else {
						report.Reason, report.Event = model.Done, "Stop"
					}
					call(ipc.Control{Op: "notifyEvent", SessionID: session, PaneID: pane.ID, Hook: report})
				}
				edit := func(name string) {
					t.Helper()
					f, err := os.OpenFile(transcript, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
					if err != nil {
						t.Fatal(err)
					}
					line := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"sessionId":%q,"message":{"content":[{"type":"tool_use","name":"Write","input":{"file_path":%q}}]}}`,
						time.Now().UTC().Format(time.RFC3339Nano), pane.AgentID, name)
					_, err = fmt.Fprintln(f, line)
					closeErr := f.Close()
					if err != nil || closeErr != nil {
						t.Fatalf("write fixture log: %v %v", err, closeErr)
					}
					if err := os.WriteFile(filepath.Join(repo, name), []byte("package fixture\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				marks := func() map[string]string {
					t.Helper()
					status := call(ipc.Control{Op: "gitStatus", SessionID: session, TabID: files.TabID,
						Inspect: ipc.InspectionRequest{Root: repo}}).Inspect.Status
					data, err := json.Marshal(status)
					if err != nil {
						t.Fatal(err)
					}
					// Decode the optional field through its wire name so this E2E
					// can also run on the baseline as the red test.
					var wire struct {
						Changes []struct {
							Path        []byte
							Attribution *struct{ Source string }
						}
					}
					if err := json.Unmarshal(data, &wire); err != nil {
						t.Fatal(err)
					}
					out := make(map[string]string)
					for _, row := range wire.Changes {
						if row.Attribution != nil {
							out[string(row.Path)] = row.Attribution.Source
						}
					}
					return out
				}
				hook("first", true)
				for _, name := range []string{"fourth.go", "third.go", "second.go", "agent.go"} {
					edit(name)
				}
				hook("first", false)
				if remote.Welcome.Capabilities&(1<<34) != 0 {
					waitT34(t, "exact file attribution", func() bool { return marks()["agent.go"] == "exact" })
				}
				win := launchGitFixtureWindow(t, profile, appearance, session, files.TabID)
				stash := func(scene string) {
					if dir := os.Getenv("OHTTY_FILES_WB_P2_EVIDENCE"); dir != "" {
						win.Move(4, 4)
						win.SaveScreenshot(filepath.Join(dir, fmt.Sprintf("%s-%s-%d.png", scene, appearance, width)))
					}
				}
				if got := win.Find(a11y.RoleWindow, "").Bounds().W; got != float32(width) {
					t.Fatalf("width=%v want %d", got, width)
				}
				win.Find(a11y.RoleText, "最近 AI 改动").Wait()
				win.Find(a11y.RoleButton, "fourth.go").Wait()
				if win.Find(a11y.RoleButton, "third.go").Count() != 0 {
					t.Fatal("recent list exceeded three files")
				}
				win.Find(a11y.RoleText, "AI").First().Wait()
				stash("recent")
				win.Find(a11y.RoleButton, "agent.go").Click()
				win.FindContains(a11y.RoleText, "AI · Claude Code ·").Wait()
				win.Find(a11y.RoleButton, "仅改动").Click()
				win.Find(a11y.RoleText, "AI").First().Wait()
				stash("status")
				editor := win.Find(a11y.RoleTextbox, "文件预览")
				editor.Click()
				win.Type("// saved\n")
				win.Press("CmdOrCtrl+S")
				waitWorkspaceDisk(t, win, repo, "agent.go", "// saved")
				win.Find(a11y.RoleText, "用户改动").Wait()
				if err := os.Remove(filepath.Join(repo, "fourth.go")); err != nil {
					t.Fatal(err)
				}
				if marks()["fourth.go"] != "" {
					t.Fatal("clean path retained attribution")
				}
				settings := desktop.State().Settings
				if remote.Welcome.Capabilities&(1<<34) != 0 {
					// Exercise the negotiated settings request without a product
					// dependency in the baseline build.
					data, _ := json.Marshal(settings)
					data = []byte(strings.TrimSuffix(string(data), "}") + `,"filesAIMarks":false}`)
					if err := json.Unmarshal(data, &settings); err != nil {
						t.Fatal(err)
					}
					call(ipc.Control{Op: "settings", Settings: settings})
					hook("disabled", true)
					edit("disabled.go")
					hook("disabled", false)
					if got := marks(); len(got) != 0 {
						t.Fatalf("disabled settings returned marks: %v", got)
					}
					data = []byte(strings.ReplaceAll(string(data), `"filesAIMarks":false`, `"filesAIMarks":true`))
					if err := json.Unmarshal(data, &settings); err != nil {
						t.Fatal(err)
					}
					call(ipc.Control{Op: "settings", Settings: settings})
					hook("enabled", true)
					edit("enabled.go")
					hook("enabled", false)
					waitT34(t, "new attribution after re-enabling", func() bool { return marks()["enabled.go"] != "" })
					if marks()["disabled.go"] != "" {
						t.Fatal("reopening attributed a turn from the disabled period")
					}
				}
			})
		}
	}
}

// macOS zsh's system startup adds external CLI directories via path_helper.
func filesAIIsolateLoginPath(t *testing.T) {
	t.Helper()
	t.Setenv("ZDOTDIR", os.Getenv("HOME"))
	t.Setenv("OHTTY_T76_FIXTURE_PATH", os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".zprofile"),
		[]byte("export PATH=\"$OHTTY_T76_FIXTURE_PATH\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestE2EFilesWorkbenchAIHostedResume(t *testing.T) {
	if os.Getenv(automation.EnvE2E) == "" || testing.Short() {
		t.Skip("set TANGO_E2E=1")
	}
	fixtureHome := filesWorkbenchHome(t)
	isolateGitWorkbenchTools(t)
	shortBase, err := os.MkdirTemp("/private/tmp", "ohtty-t76-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shortBase) })
	repo := filepath.Join(fixtureHome, "work")
	bin := filepath.Join(fixtureHome, "bin")
	logs := filepath.Join(fixtureHome, ".codex", "sessions")
	for _, dir := range []string{repo, bin, logs} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	filesAIIsolateLoginPath(t)
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nwhile IFS= read -r line; do :; done\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "git", "-C", repo, "init", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}

	binary := filepath.Join(shortBase, "ohtty")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-tags", "tango_dev", "-o", binary, repositoryRoot).CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	profile, err := ipc.NewProfile(filepath.Join(shortBase, "data"))
	if err != nil {
		t.Fatal(err)
	}
	start := func() (*client.Client, <-chan struct{}) {
		t.Helper()
		cmd := exec.Command(binary, "exec-clean", binary, "daemon", "--data-dir", profile.Root)
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stopped := reapFixtureDaemon(t, cmd, profile)
		var conn *client.Client
		waitT34(t, "isolated hosted daemon", func() bool {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			conn, err = client.Dial(ctx, profile)
			return err == nil
		})
		t.Cleanup(conn.Close)
		return conn, stopped
	}
	remote, stopped := start()
	call := func(req ipc.Control) ipc.Result {
		t.Helper()
		var out ipc.Result
		if err := remote.Call(t.Context(), req, &out); err != nil {
			t.Fatalf("%s: %v", req.Op, err)
		}
		return out
	}
	pane := call(ipc.Control{Op: "create", Dir: repo, Name: "Codex fixture", Command: model.Command{Kind: model.Codex}})
	statePath := filepath.Join(profile.Root, ipc.HostProfile(profile, pane.PaneID).Socket+".state")
	hostState := func() ipc.HostState {
		t.Helper()
		var state ipc.HostState
		data, err := os.ReadFile(statePath)
		if err != nil || json.Unmarshal(data, &state) != nil || state.Instance == "" {
			t.Fatalf("read host state: %v", err)
		}
		return state
	}
	before := hostState()

	const nativeID = "12345678-1234-4234-8234-123456789abc"
	transcript := filepath.Join(logs, "rollout-fixture-"+nativeID+".jsonl")
	meta := fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"cwd":%q}}`+"\n", nativeID, repo)
	if err := os.WriteFile(transcript, []byte(meta), 0600); err != nil {
		t.Fatal(err)
	}
	report := func(turn string, start bool) {
		t.Helper()
		hook := ipc.HookReport{Agent: model.Codex, AgentID: nativeID, Instance: before.Instance, TurnID: turn}
		if start {
			hook.Event, hook.Prompt = "UserPromptSubmit", true
		} else {
			hook.Event, hook.Reason = "Stop", model.Done
		}
		call(ipc.Control{Op: "notifyEvent", SessionID: pane.SessionID, PaneID: pane.PaneID, Hook: hook})
	}
	runTurn := func(turn, name string) {
		t.Helper()
		report(turn, true)
		if turn == "first" {
			waitT34(t, "initial Codex cursor", func() bool {
				data, _ := os.ReadFile(filepath.Join(profile.Root, "files-ai.json"))
				return strings.Contains(string(data), "rollout-fixture")
			})
		}
		patch := "*** Begin Patch\n*** Add File: " + name + "\n+package fixture\n*** End Patch"
		entry := fmt.Sprintf(`{"type":"response_item","timestamp":%q,"payload":{"type":"custom_tool_call","name":"apply_patch","input":%q}}`+"\n",
			time.Now().UTC().Format(time.RFC3339Nano), patch)
		file, err := os.OpenFile(transcript, os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = file.WriteString(entry)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			t.Fatalf("append Codex record: %v %v", err, closeErr)
		}
		if err := os.WriteFile(filepath.Join(repo, name), []byte("package fixture\n"), 0600); err != nil {
			t.Fatal(err)
		}
		report(turn, false)
	}
	waitMark := func(name string) {
		t.Helper()
		waitT34(t, "Codex attribution for "+name, func() bool {
			status := call(ipc.Control{Op: "gitStatus", SessionID: pane.SessionID, Inspect: ipc.InspectionRequest{Root: repo}}).Inspect.Status
			for _, change := range status.Changes {
				if string(change.Path) == name && change.Attribution != nil && change.Attribution.Source == "exact" {
					return true
				}
			}
			return false
		})
	}
	runTurn("first", "first.go")
	waitMark("first.go")
	call(ipc.Control{Op: "shutdown"})
	<-stopped
	remote, _ = start()
	after := hostState()
	if before.Instance != after.Instance || before.HostPID != after.HostPID || before.PID != after.PID {
		t.Fatalf("daemon replacement changed PTY identity: before=%+v after=%+v", before, after)
	}
	waitMark("first.go")
	runTurn("second", "second.go")
	waitMark("second.go")
}
