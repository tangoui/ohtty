package hookconfig

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestMCPConfigPreservesClientFilesAndBacksUp(t *testing.T) {
	home := t.TempDir()
	config := MCPConfig{Config: Config{Home: home, Root: filepath.Join(home, "profile"), Executable: filepath.Join(home, "ohtty executable")}}
	for _, test := range []struct {
		client   MCPClient
		existing []byte
	}{
		{MCPClaude, []byte("{\n  \"mcpServers\": { \"other\": {\"command\":\"custom\"} },\n  \"keep\": true\n}\n")},
		{MCPCodex, []byte("# preserve this comment\nmodel = 'fixture'\n\n[mcp_servers.other]\ncommand = 'custom' # keep")},
	} {
		t.Run(string(test.client), func(t *testing.T) {
			path, err := config.path(test.client)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, test.existing, 0640); err != nil {
				t.Fatal(err)
			}
			beforeInfo, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			preview, err := config.Preview(test.client, false)
			if err != nil || preview.ID == "" || !bytes.Contains(preview.Change().After, []byte("ohtty")) {
				t.Fatalf("preview: %+v %v", preview, err)
			}
			before, _ := os.ReadFile(path)
			if !bytes.Equal(before, test.existing) {
				t.Fatalf("preview wrote the client config: %s", before)
			}
			if err := config.Apply(preview, preview.ID); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != beforeInfo.Mode().Perm() {
				t.Fatalf("client config mode: %v %v", info, err)
			}
			backups, _ := filepath.Glob(filepath.Join(config.Root, "hook-backups", "*", filepath.Base(path)))
			if len(backups) != 1 {
				t.Fatalf("backups: %v", backups)
			}
			backed, _ := os.ReadFile(backups[0])
			if !bytes.Equal(backed, test.existing) {
				t.Fatalf("backup: %s", backed)
			}
			remove, err := config.Preview(test.client, true)
			if err != nil || remove.ID == "" {
				t.Fatalf("remove preview: %+v %v", remove, err)
			}
			if err := config.Apply(remove, remove.ID); err != nil {
				t.Fatal(err)
			}
			after, _ := os.ReadFile(path)
			if !bytes.Equal(after, test.existing) {
				t.Fatalf("install/remove changed original layout: %q", after)
			}
		})
	}
}

func TestMCPConfigRefusesStalePreviewAndUnmanagedEntries(t *testing.T) {
	home := t.TempDir()
	config := MCPConfig{Config: Config{Home: home, Root: home, Executable: filepath.Join(home, "ohtty")}}
	for _, test := range []struct {
		client   MCPClient
		conflict string
	}{
		{MCPClaude, `{"mcpServers":{"ohtty":{"command":"custom"}}}`},
		{MCPCodex, "mcp_servers.ohtty.command = 'custom'\n"},
	} {
		t.Run(string(test.client), func(t *testing.T) {
			path, _ := config.path(test.client)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			preview, err := config.Preview(test.client, false)
			if err != nil || preview.ID == "" {
				t.Fatalf("first-file preview: %+v %v", preview, err)
			}
			if err := os.WriteFile(path, []byte(test.conflict), 0600); err != nil {
				t.Fatal(err)
			}
			if err := config.Apply(preview, preview.ID); err == nil {
				t.Fatal("applied a stale preview")
			}
			for _, remove := range []bool{false, true} {
				if _, err := config.Preview(test.client, remove); err == nil {
					t.Fatal("accepted an unmanaged entry")
				}
			}
			if got, _ := os.ReadFile(path); string(got) != test.conflict {
				t.Fatalf("altered an unmanaged entry: %s", got)
			}
		})
	}
}

func TestMCPCodexRemovalKeepsMatchingMultilineString(t *testing.T) {
	root := t.TempDir()
	cfg := MCPConfig{Config: Config{Home: root, Root: root, Executable: filepath.Join(root, "ohtty")}}
	entry := cfg.entry(MCPCodex)
	block := codexMCPBlock(entry)
	before := append(append([]byte("value = '''"), block...), []byte("'''\n")...)
	full := append(bytes.Clone(before), block...)
	got, err := editCodexMCP(full, entry, true)
	if err != nil || !bytes.Equal(got, before) {
		t.Fatalf("remove changed multiline string: %q %v", got, err)
	}
}
