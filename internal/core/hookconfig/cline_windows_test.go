package hookconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClineMigratesOwnedWindowsShellHook(t *testing.T) {
	c := Config{Home: t.TempDir(), Root: t.TempDir(), Isolated: true}
	c.Executable = filepath.Join(c.Home, "Old App's", testExecutableName())
	dir := filepath.Join(c.Home, ".cline", "hooks")
	legacy := filepath.Join(dir, "TaskComplete")
	script := []byte("#!/bin/sh\n# ohtty-attention\nOHTTY_HOOK_EVENT=TaskComplete exec " + c.notifyCommand("cline") + "\n")
	if err := write(legacy, script, 0700); err != nil {
		t.Fatal(err)
	}
	user := filepath.Join(dir, "TaskStart")
	if err := write(user, []byte("# user hook"), 0700); err != nil {
		t.Fatal(err)
	}
	c.Executable = filepath.Join(c.Home, "new", testExecutableName())
	changes, err := c.PreviewAgentChange("cline", false)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.ApplyAgentChange("cline", changes, false); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy script after migration: %v", err)
	}
	if data, err := os.ReadFile(user); err != nil || string(data) != "# user hook" {
		t.Fatalf("user hook = %q, %v", data, err)
	}
	for _, event := range clineEvents {
		if _, err := os.Stat(filepath.Join(dir, event+".cjs")); err != nil {
			t.Fatal(err)
		}
	}
}
