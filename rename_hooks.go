package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/tangoui/ohtty/internal/hookconfig"
	"github.com/tangoui/ohtty/internal/ipc"
)

func migrateHooks(args []string) error {
	if len(args) != 2 || args[0] != "migrate" || (args[1] != "--dry-run" && args[1] != "--apply") {
		return fmt.Errorf("用法: ohtty hooks migrate --dry-run 或 --apply")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	profile, err := ipc.NewProfile("")
	if err != nil {
		return err
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	// Preview the production destination even when invoked from an
	// unpacked build. A packaged copy can migrate a custom installation.
	if filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(program)))) != "ohtty.app" {
		program = "/Applications/ohtty.app/Contents/MacOS/ohtty"
	}
	config := hookconfig.Config{Home: home, Root: profile.Root, Executable: program}
	changes, err := config.MigrationPreview()
	if err != nil {
		return err
	}
	if args[1] == "--apply" {
		if len(changes) != 0 {
			if err := ipc.Prepare(profile); err != nil {
				return err
			}
		}
		return config.Apply(changes)
	}
	for _, change := range changes {
		name, err := filepath.Rel(home, change.Path)
		if err != nil {
			return err
		}
		change.Path = "~/" + filepath.ToSlash(name)
		fmt.Print(change.Diff(0))
	}
	return nil
}
