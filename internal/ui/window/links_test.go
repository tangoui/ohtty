package window

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func linkFixture(t *testing.T) (dir, home string) {
	t.Helper()
	root := t.TempDir()
	dir, home = filepath.Join(root, "project"), filepath.Join(root, "home")
	for _, name := range []string{"project/src/main.go", "project/README.md", "project/shot 1.png", "home/notes.txt", "project/截图.png"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, home
}

func matchedLinks(line, dir, home string, local bool) map[string]string {
	found := map[string]string{}
	for _, m := range linkMatches(line, dir, home, local) {
		found[line[m.From:m.To]] = m.Target
	}
	return found
}

func TestLinkMatchesURLsStopAtChinesePunctuation(t *testing.T) {
	found := matchedLinks("1. 浏览器打开 https://qun.qq.com，用群主扫码。见 (https://a.example/x_(y)) 和 **https://b.example/p**", "", "", false)
	for text, target := range map[string]string{
		"https://qun.qq.com": "https://qun.qq.com", "https://a.example/x_(y)": "https://a.example/x_(y)", "https://b.example/p": "https://b.example/p",
	} {
		if found[text] != target {
			t.Errorf("%q -> %q, want %q (all %v)", text, found[text], target, found)
		}
	}
	if len(found) != 3 {
		t.Errorf("matches = %v", found)
	}
}

func TestLinkMatchesExistingLocalPaths(t *testing.T) {
	dir, home := linkFixture(t)
	abs := filepath.Join(dir, "src", "main.go")
	line := "edit src/main.go:12:3 and " + abs + " then ~/notes.txt, README.md 保存在" + filepath.Join(dir, "截图.png") + "里 missing/file.go other.md"
	found := matchedLinks(line, dir, home, true)
	want := map[string]string{
		"src/main.go:12:3": fileLink(abs), abs: fileLink(abs), "~/notes.txt": fileLink(filepath.Join(home, "notes.txt")),
		"README.md": fileLink(filepath.Join(dir, "README.md")), filepath.Join(dir, "截图.png"): fileLink(filepath.Join(dir, "截图.png")),
	}
	for text, target := range want {
		if found[text] != target {
			t.Errorf("%q -> %q, want %q (all %v)", text, found[text], target, found)
		}
	}
	if len(found) != len(want) {
		t.Errorf("matches = %v", found)
	}
	if got := matchedLinks(line, dir, home, false); len(got) != 0 {
		t.Errorf("remote pane matched local paths: %v", got)
	}
}

func TestFileLinkRoundTrip(t *testing.T) {
	dir, _ := linkFixture(t)
	path := filepath.Join(dir, "shot 1.png")
	got, ok := localLinkPath(fileLink(path))
	if !ok || got != path {
		t.Fatalf("localLinkPath(%q) = %q, %v", fileLink(path), got, ok)
	}
	for _, target := range []string{"https://example.com", "file://elsewhere/etc/passwd", "relative/path"} {
		if _, ok := localLinkPath(target); ok {
			t.Errorf("%q treated as a local path", target)
		}
	}
}

func TestOpenableWithDefaultApp(t *testing.T) {
	dir, _ := linkFixture(t)
	script := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(dir, "Evil.app")
	if err := os.Mkdir(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		filepath.Join(dir, "shot 1.png"): true, filepath.Join(dir, "src"): true, script: false, bundle: false,
		filepath.Join(dir, "x.command"): false,
	} {
		if got := safeToOpen(path); got != want {
			t.Errorf("safeToOpen(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestLinkifyChatMarkdown(t *testing.T) {
	dir, home := linkFixture(t)
	main := fileLink(filepath.Join(dir, "src", "main.go"))
	readme := fileLink(filepath.Join(dir, "README.md"))
	source := strings.Join([]string{
		"改了 `src/main.go:12` 和 README.md，见 [文档](https://x.example/README.md)。",
		"```",
		"src/main.go",
		"```",
		"`missing.go` stays, so does <https://y.example/src/main.go> and https://z.example/README.md",
	}, "\n")
	want := strings.Join([]string{
		"改了 [`src/main.go:12`](" + main + ") 和 [README.md](" + readme + ")，见 [文档](https://x.example/README.md)。",
		"```",
		"src/main.go",
		"```",
		"`missing.go` stays, so does <https://y.example/src/main.go> and https://z.example/README.md",
	}, "\n")
	if got := linkifyMarkdown(source, dir, home); got != want {
		t.Errorf("linkifyMarkdown:\n got %s\nwant %s", got, want)
	}
}

func TestLinkifyMixedURLsAndPaths(t *testing.T) {
	dir, home := linkFixture(t)
	readme := fileLink(filepath.Join(dir, "README.md"))
	if got, want := linkifyMarkdown("README.md 与 https://x.example 和 README.md", dir, home),
		"[README.md]("+readme+") 与 https://x.example 和 [README.md]("+readme+")"; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	spans := chatTextSpans("README.md 和 https://x.example 和 README.md", dir, home)
	var links []string
	for _, s := range spans {
		if s.Link != "" {
			links = append(links, s.Text)
		}
	}
	if strings.Join(links, "|") != "README.md|https://x.example|README.md" {
		t.Errorf("links = %q", links)
	}
}
