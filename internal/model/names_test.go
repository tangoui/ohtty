package model

import (
	"path/filepath"
	"testing"
)

func TestDefaultSessionName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "project")
	for _, tc := range []struct {
		kind Command
		want string
	}{
		{Command{Kind: Shell}, "project 3"},
		{Command{Kind: Claude}, "project · claude"},
		{Command{Kind: Custom, Text: "/bin/sleep 1"}, "project · sleep"},
	} {
		if got := DefaultSessionName(dir, tc.kind, []Session{{Name: "project"}, {Name: "project 2"}}); got != tc.want {
			t.Fatalf("%q != %q", got, tc.want)
		}
	}
}
