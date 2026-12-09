package migrate

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/tangoui/ohtty/internal/core/hookconfig"
	"github.com/tangoui/ohtty/internal/core/ipc"
)

func Hooks(args []string) error {
	migration := len(args) == 2 && args[0] == "migrate"
	agentChange := len(args) == 3 && (args[0] == "install" || args[0] == "remove")
	if !migration && !agentChange || (args[len(args)-1] != "--dry-run" && args[len(args)-1] != "--apply") {
		return fmt.Errorf("用法: ohtty hooks migrate (--dry-run | --apply)；ohtty hooks install|remove <qwen|opencode|kimi|copilot|goose> (--dry-run | --apply)")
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
	if migration && filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(program)))) != "ohtty.app" {
		program = "/Applications/ohtty.app/Contents/MacOS/ohtty"
	}
	config := hookconfig.Config{Home: home, Root: profile.Root, Executable: program}
	var changes []hookconfig.Change
	if migration {
		changes, err = config.MigrationPreview()
	} else {
		changes, err = config.PreviewAgent(args[1], args[0] == "remove")
	}
	if err != nil {
		return err
	}
	if args[len(args)-1] == "--apply" {
		if len(changes) != 0 {
			if err := ipc.Prepare(profile); err != nil {
				return err
			}
		}
		return config.Apply(changes)
	}
	for _, change := range changes {
		name, err := filepath.Rel(home, change.Path)
		if err == nil && filepath.IsLocal(name) {
			change.Path = "~/" + filepath.ToSlash(name)
		}
		fmt.Print(change.Diff(0))
	}
	return nil
}
