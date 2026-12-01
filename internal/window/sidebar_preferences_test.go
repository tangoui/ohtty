package window

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/ohssh/internal/ipc"
)

func TestSidebarPreferencesPersistAcrossWindows(t *testing.T) {
	profile := ipc.Profile{Root: filepath.Join(t.TempDir(), "profile")}
	if err := os.Mkdir(profile.Root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile.Root, "window.json"), []byte(`{"sidebarWidth":272,"sidebarPresentation":{"mode":"unknown"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil, profile, nil)
	w, other := &Window{manager: m}, &Window{manager: m}
	m.windows = []*Window{w, other}
	if got := w.sidebarPreferences(); got != (sidebarPreferences{Mode: sidebarList}) || !got.cardsFor("attention") || got.cardsFor("project") {
		t.Fatalf("legacy defaults = %+v", got)
	}
	w.setSidebarMode(sidebarCards)
	w.setSidebarDensity(true)
	w.setSidebarAttentionCards(false)
	want := sidebarPreferences{Mode: sidebarCards, Compact: true, PlainAttention: true}
	if got := other.sidebarPreferences(); got != want || !got.cardsFor("project") {
		t.Fatalf("other window settings = %+v", got)
	}
	reopened := &Window{manager: NewManager(nil, profile, nil)}
	if got := reopened.sidebarPreferences(); got != want {
		t.Fatalf("reopened settings = %+v", got)
	}
	reopened.setSidebarMode(sidebarList)
	if reopened.sidebarPreferences().cardsFor("attention") {
		t.Fatal("the mixed setting was lost when returning to list mode")
	}
}
