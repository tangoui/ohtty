package main

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/tangoui/ohssh/internal/ipc"
)

func TestParseLaunchRole(t *testing.T) {
	for _, tc := range []struct {
		executable string
		args       []string
		daemon     bool
	}{
		{"ohssh", nil, false}, {"ohssh", []string{"daemon"}, true}, {"/tmp/ohssh.app/Contents/Helpers/daemon.app/Contents/MacOS/daemon", nil, true},
	} {
		got, err := parseLaunch(tc.args, tc.executable)
		if err != nil || got.daemon != tc.daemon {
			t.Fatalf("%+v: %+v, %v", tc, got, err)
		}
	}
}

func TestRouteWindowRequest(t *testing.T) {
	args := windowArgs(ipc.Profile{Root: "/tmp/profile", Scope: "test"}, "id")
	got, err := parseLaunch(args, "ohssh")
	if err != nil || got.daemon || got.session != "id" || got.profile.Root != "/tmp/profile" {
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
	path := filepath.Join("/Applications", "ohssh.app", "Contents", "Helpers", "daemon.app")
	item := loginItem(path)
	if item.Exec != filepath.Join(path, "Contents", "MacOS", "daemon") || !reflect.DeepEqual(item.Args, []string{"daemon"}) {
		t.Fatalf("login target %+v", item)
	}
}
