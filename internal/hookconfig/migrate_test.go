package hookconfig

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigratingHooksPreservesChainAndBacksUpFiles(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".ohtty")
	program := "/Applications/ohtty.app/Contents/MacOS/ohtty"
	claude := `{"note":"` + legacyExecutable + `","hooks":{"Stop":[{"hooks":[{"type":"command","command":"'` + legacyExecutable + `' notify claude"}]}]}}` + "\n"
	codex := `{"hooks":{"PermissionRequest":[{"hooks":[{"type":"command","command":"'` + legacyExecutable + `' notify codex"}]}]}}` + "\n"
	toml := "notify = [\n  '" + legacyExecutable + "', # keep this comment\n  'notify-chain', '/bin/echo', 'original',\n]\n"
	input := []string{claude, codex, toml}
	for i, name := range migrationFiles {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(input[i]), 0640); err != nil {
			t.Fatal(err)
		}
	}
	config := Config{Home: home, Root: root, Executable: program}
	changes, err := config.MigrationPreview()
	if err != nil || len(changes) != 3 {
		t.Fatalf("preview returned %d changes, %v", len(changes), err)
	}
	modes := make(map[string]os.FileMode)
	for i, change := range changes {
		before, err := os.ReadFile(change.Path)
		if err != nil || !bytes.Equal(before, change.Before) {
			t.Fatalf("preview modified %s: %v", change.Path, err)
		}
		// Windows exposes only the read-only bit, so compare with the mode the file had before migrating.
		info, err := os.Stat(change.Path)
		if err != nil {
			t.Fatal(err)
		}
		modes[change.Path] = info.Mode().Perm()
		want := strings.Replace(input[i], "'"+legacyExecutable+"'", "'"+program+"'", 1)
		if i == 2 {
			want = strings.Replace(input[i], "'"+legacyExecutable+"'", string(jsonString(program)), 1)
		}
		if string(change.After) != want {
			t.Fatalf("change %d altered a value outside the managed executable: %s", i, change.After)
		}
	}
	if err := config.Apply(changes); err != nil {
		t.Fatal(err)
	}
	for _, change := range changes {
		files, err := filepath.Glob(filepath.Join(root, "hook-backups", "*", filepath.Base(change.Path)))
		if err != nil || len(files) != 1 {
			t.Fatalf("expected one backup for %s: %v, %v", change.Path, files, err)
		}
		data, err := os.ReadFile(files[0])
		if err != nil || !bytes.Equal(data, change.Before) {
			t.Fatalf("original backup for %s: %v", change.Path, err)
		}
		info, err := os.Stat(change.Path)
		if err != nil || info.Mode().Perm() != modes[change.Path] {
			t.Fatalf("config permissions for %s: %v, %v", change.Path, info, err)
		}
	}
	if changes, err := config.MigrationPreview(); err != nil || len(changes) != 0 {
		t.Fatalf("second preview returned %d changes, %v", len(changes), err)
	}
}
