package app

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

func TestParseLaunchRole(t *testing.T) {
	for _, tc := range []struct {
		executable string
		args       []string
		daemon     bool
	}{
		{"ohtty", nil, false}, {"ohtty", []string{"daemon"}, true},
		{"/tmp/ohtty.app/Contents/MacOS/ohtty", nil, false},
		{"/tmp/ohtty.app/Contents/Helpers/ohtty.app/Contents/MacOS/ohtty", nil, true},
		{"/tmp/ohtty.app/Contents/Helpers/daemon.app/Contents/MacOS/daemon", nil, true},
	} {
		got, err := parseLaunch(tc.args, tc.executable)
		if err != nil || got.daemon != tc.daemon {
			t.Fatalf("%+v: %+v, %v", tc, got, err)
		}
	}
}

func TestAppMenuOnlyInSharedMenuBar(t *testing.T) {
	for goos, want := range map[string]bool{"darwin": true, "windows": false, "linux": false} {
		if got := usesAppMenu(goos); got != want {
			t.Errorf("%s app menu = %v, want %v", goos, got, want)
		}
	}
}

func TestSingleInstanceDuringHotReload(t *testing.T) {
	for _, tc := range []struct {
		name    string
		daemon  bool
		devRole string
		want    bool
	}{
		{"standalone window", false, "", true},
		{"development host", false, "host", true},
		{"hot worker window", false, "worker", !tangoDevBuild},
		{"hot worker daemon", true, "worker", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldClaimSingleInstance(tc.daemon, tc.devRole); got != tc.want {
				t.Fatalf("claim = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRouteWindowRequest(t *testing.T) {
	root := filepath.Join(t.TempDir(), "profile")
	args := windowArgs(ipc.Profile{Root: root, Scope: "test"}, "id")
	got, err := parseLaunch(args, "ohtty")
	if err != nil || got.daemon || got.session != "id" || got.profile.Root != root {
		t.Fatalf("forwarded %v: %+v, %v", args, got, err)
	}
	if !reflect.DeepEqual(windowArgs(ipc.Profile{}, ""), []string{"window"}) {
		t.Fatal("default request lost")
	}
}

func TestTrayQuitRequiresConfirmation(t *testing.T) {
	for _, tc := range []struct {
		answer int
		want   bool
	}{{-1, false}, {0, false}, {1, true}} {
		running := true
		confirmQuit(func() (int, error) { return tc.answer, nil }, func() { running = false })
		if running == tc.want {
			t.Fatalf("answer %d, running = %v", tc.answer, running)
		}
	}
}

func TestLoginItemTargetsHelper(t *testing.T) {
	path := filepath.Join("/Applications", "ohtty.app", "Contents", "Helpers", "ohtty.app")
	item := loginItem(path)
	if item.Exec != filepath.Join(path, "Contents", "MacOS", "ohtty") || item.ID != appID+".daemon" || !reflect.DeepEqual(item.Args, []string{"daemon"}) {
		t.Fatalf("login target %+v", item)
	}
	item.Dir = t.TempDir()
	registration := filepath.Join(item.Dir, item.ID+".plist")
	for _, executable := range []string{filepath.Join(path, "Contents", "MacOS", "daemon"), item.Exec} {
		plist := "<plist><dict><key>ProgramArguments</key><array><string>" + executable +
			"</string><string>daemon</string><string>--tango-login</string></array></dict></plist>"
		if err := os.WriteFile(registration, []byte(plist), 0600); err != nil {
			t.Fatal(err)
		}
		if loginTargetsHelper(item) != (executable == item.Exec) {
			t.Fatalf("registered target = %q", executable)
		}
	}
}
