package window

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tangoui/ohtty/internal/core/i18n"
)

// Every result code the daemon's AI calls can end with reads as words in
// the AI control page's recent operations, in both languages.
func TestAIOutcomeLabelsCoverDaemonCodes(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "daemon", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`aiError\("([a-z_]+)"`)
	codes := []string{"ok"}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range pattern.FindAllSubmatch(source, -1) {
			if code := string(match[1]); !slices.Contains(codes, code) {
				codes = append(codes, code)
			}
		}
	}
	if len(codes) < 10 {
		t.Fatalf("found only %v in the daemon", codes)
	}
	previous := i18n.Current()
	t.Cleanup(func() { i18n.SetCurrent(previous) })
	for _, language := range []i18n.Language{i18n.Chinese, i18n.English} {
		i18n.SetCurrent(language)
		unknown := aiOutcomeLabel("never-a-code")
		if !strings.Contains(unknown, "never-a-code") {
			t.Fatalf("%s: unknown code label %q hides the code", language, unknown)
		}
		for _, code := range codes {
			label := aiOutcomeLabel(code)
			if label == unknown || strings.Contains(label, "aiControl.") || strings.Contains(label, code) {
				t.Errorf("%s: code %q reads %q", language, code, label)
			}
		}
	}
}
