package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestImportOpenSSHConfig(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".ssh")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{
		"config":     "Include hosts.conf\nHost fixture\n  HostName ignored.example\n",
		"hosts.conf": "Host fixture\n  HostName fixture.example\n  User tester\n  Port 2222\n  ProxyJump gateway\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	hosts, _, err := Discover(home)
	if err != nil || len(hosts) != 1 || hosts[0].Host != "fixture.example" ||
		hosts[0].Port != 2222 || hosts[0].ProxyJump != "gateway" {
		t.Fatalf("import = %+v, %v", hosts, err)
	}
}
