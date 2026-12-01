package transport

import (
	"testing"
)

func TestReadOnlyGitArgs(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		want bool
	}{
		{"history", []string{"log", "--no-show-signature", "--max-count=3", "--", "odd name\n"}, true},
		{"config read", []string{"config", "--null", "--name-only", "--get-regexp", `^filter\..*\.(clean|smudge|process|required)$`}, true},
		{"literal dashed path", []string{"diff", "--no-ext-diff", "--no-textconv", "--", "--output=literal"}, true},
		{"commit", []string{"commit", "-m", "write"}, false},
		{"config write", []string{"config", "user.name", "changed"}, false},
		{"config injection", []string{"-c", "filter.source.clean=touch x", "status"}, false},
		{"diff output", []string{"diff", "--output=/tmp/file"}, false},
		{"external diff", []string{"diff", "--ext-diff"}, false},
		{"invalid name", []string{"status", "--", "null\x00name"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := append([]string{"--no-pager", "--no-optional-locks", "-C", "/home/fixture/repo"}, test.args...)
			if got := readOnlyGitArgs(args); got != test.want {
				t.Fatalf("readOnlyGitArgs = %t, want %t", got, test.want)
			}
		})
	}
}
