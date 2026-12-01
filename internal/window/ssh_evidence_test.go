package window

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/tangoui/tango/ui"
)

func writeRemoteToolsEvidence(t *testing.T, name string, d *ui.Driver) {
	t.Helper()
	if dir := os.Getenv("OHTTY_SSH_EVIDENCE"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, d.Frame()); err != nil {
			t.Fatal(err)
		}
	}
}
