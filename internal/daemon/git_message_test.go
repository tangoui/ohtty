package daemon

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestGitMessagePrompt(t *testing.T) {
	files := []byte("one\x00space two\x00")
	for _, size := range []int{200 << 10, 200<<10 + 1} {
		source := append(bytes.Repeat([]byte("a"), size-2), []byte("界")[:2]...)
		if size == 200<<10 {
			source[size-2], source[size-1] = 'b', 'c'
		}
		prompt, truncated := gitCommitPrompt(files, source)
		if truncated != (size > 200<<10) || !utf8.Valid(prompt) ||
			!strings.Contains(string(prompt), "space two") || !strings.Contains(string(prompt), "one") {
			t.Fatalf("prompt bytes = %d, truncation %v", len(prompt), truncated)
		}
	}
	dir := gitFixture(t)
	fixtureFile(t, dir, "sample", "STAGED-ONLY")
	fixtureGit(t, dir, "add", "sample")
	fixtureFile(t, dir, "sample", "UNSTAGED-CONTENT")
	repo, err := openGit(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	prompt, truncated, err := readGitCommitPrompt(t.Context(), repo)
	if err != nil || truncated || !bytes.Contains(prompt, []byte("STAGED-ONLY")) || bytes.Contains(prompt, []byte("UNSTAGED-CONTENT")) {
		t.Fatalf("staged prompt = %q, %v", prompt, err)
	}
}
