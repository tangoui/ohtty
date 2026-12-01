package credentials

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/ebitengine/purego"
)

func TestMigrationInPrivateKeychain(t *testing.T) {
	if os.Getenv("OHTTY_RENAME_KEYCHAIN_TEST") == "" {
		t.Skip("set OHTTY_RENAME_KEYCHAIN_TEST=1 to run the native Keychain fixture")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "fixture.keychain-db")
	const testPassword = "synthetic-fixture-pass"
	run := func(args ...string) {
		t.Helper()
		if output, err := exec.Command("/usr/bin/security", args...).CombinedOutput(); err != nil {
			t.Fatalf("security %s: %v: %s", args[0], err, output)
		}
	}
	run("create-keychain", "-p", testPassword, path)
	t.Cleanup(func() { run("delete-keychain", path) })
	run("unlock-keychain", "-p", testPassword, path)
	lib, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_LAZY)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var open func(string, *uintptr) int32
	purego.RegisterLibFunc(&open, lib, "SecKeychainOpen")
	var handle uintptr
	if code := open(path, &handle); code != 0 {
		t.Fatalf("opening private keychain returned %d", code)
	}
	defer security().release(handle)
	store := keychainForProfile(handle, filepath.Join(dir, ".ohtty"), filepath.Join(dir, ".ohssh"))
	for _, id := range []string{"ssh-host", "ssh-host/totp"} {
		run("add-generic-password", "-A", "-a", id, "-s", store.legacy.name, "-w", "synthetic", path)
		if got, err := store.Read(id); err != nil || got != "synthetic" {
			t.Fatalf("read legacy %s: %q, %v", id, got, err)
		}
		if got, err := store.keychain.Read(id); err != nil || got != "synthetic" {
			t.Fatalf("read migrated %s: %q, %v", id, got, err)
		}
		if got, err := store.legacy.Read(id); err != nil || got != "synthetic" {
			t.Fatalf("original %s disappeared: %q, %v", id, got, err)
		}
		if err := store.Save(id, "new-value"); err != nil {
			t.Fatal(err)
		}
		if got, err := store.Read(id); err != nil || got != "new-value" {
			t.Fatalf("new service should take precedence for %s: %q, %v", id, got, err)
		}
	}
}
