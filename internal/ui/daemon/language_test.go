package daemon

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohtty/internal/core/i18n"
	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/ohtty/internal/core/store"
)

func TestLanguageSettingPersistsIndependently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Open(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Shutdown(context.Background()) })
	request := ipc.Control{Op: "setLanguage", Settings: model.Settings{Language: i18n.Chinese}}
	if result := d.mutate(request); result.Error != "" {
		t.Fatal(result.Error)
	}
	if err := d.SetSettings(model.Settings{StartAtLogin: true}); err != nil {
		t.Fatal(err)
	}
	disk, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	state, err := disk.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := state.Settings; got.Language != i18n.Chinese || !got.StartAtLogin {
		t.Fatalf("saved settings = %+v", got)
	}
	request.Settings.Language = i18n.System
	if result := d.mutate(request); result.Error != "" || result.State.Settings.Language != i18n.System {
		t.Fatalf("reset language: %+v", result)
	}
}
