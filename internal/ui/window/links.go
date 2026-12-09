package window

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tangoui/ohtty/internal/core/ipc"
	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/sys/shell"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/terminal"
)

// Links in terminal output and chat messages: web URLs open in the browser;
// local paths that exist become file:// targets and open in the Files tab
// (inside the session directory) or with the default application.

// cjkPunct covers CJK symbols and punctuation and the fullwidth forms, which
// end a URL or path in Chinese text ("打开 https://qun.qq.com，用…").
const cjkPunct = `\x{3000}-\x{303F}\x{FF00}-\x{FFEF}`

var (
	webLinkPattern = regexp.MustCompile(`(?i)\b(?:https?://|mailto:)[!#$%&()*+,\-./0-9:;=?@A-Z\[\]^_a-z{}~]+`)
	// Group 1 is the path. The leading character keeps "a/b" inside a word
	// from matching; Han characters may precede a path ("保存在/tmp/a.png").
	pathPattern = regexp.MustCompile(`(?:^|[\s(<{"'=` + "`" + cjkPunct + `\p{Han}])(` +
		`(?:~|\.{1,2})?/[^\s<>"'` + "`" + `|\[\]` + cjkPunct + `]+` +
		`|[A-Za-z]:[\\/][^\s<>"'` + "`" + `|\[\]` + cjkPunct + `]+` +
		`|[\p{Latin}0-9_.@+~-]+(?:[/\\][\p{Latin}0-9_.@+~-]+)+(?::\d+){0,2}` +
		`|[\p{Latin}0-9_@+~-][\p{Latin}0-9_.@+~-]*\.[A-Za-z][A-Za-z0-9]{0,9}(?::\d+){0,2})`)
	lineSuffix = regexp.MustCompile(`(?::\d+){1,2}$|#L\d+(?:-L?\d+)?$`)
)

// trimLink drops trailing punctuation and unbalanced closing brackets.
func trimLink(value string) string {
	for {
		trimmed := strings.TrimRight(value, ".,;:!?*")
		if trimmed == "" {
			return ""
		}
		last := trimmed[len(trimmed)-1]
		if i := strings.IndexByte(")]}", last); i >= 0 && strings.Count(trimmed, string(last)) > strings.Count(trimmed, string("([{"[i])) {
			trimmed = trimmed[:len(trimmed)-1]
		}
		if trimmed == value {
			return value
		}
		value = trimmed
	}
}

// linkMatches finds web links and, when local, paths that exist on this
// machine. Relative paths resolve against dir.
func linkMatches(line, dir, home string, local bool) []terminal.LinkMatch {
	var out []terminal.LinkMatch
	var taken [][2]int
	overlaps := func(from, to int) bool {
		for _, r := range taken {
			if from < r[1] && to > r[0] {
				return true
			}
		}
		return false
	}
	for _, m := range webLinkPattern.FindAllStringIndex(line, -1) {
		value := trimLink(line[m[0]:m[1]])
		if value == "" || !shell.Allowed(value) {
			continue
		}
		out = append(out, terminal.LinkMatch{From: m[0], To: m[0] + len(value), Target: value})
		taken = append(taken, [2]int{m[0], m[0] + len(value)})
	}
	if !local {
		return out
	}
	for _, m := range pathPattern.FindAllStringSubmatchIndex(line, -1) {
		from := m[2]
		path, n, ok := resolveLinkPath(trimLink(line[from:m[3]]), dir, home)
		if ok && !overlaps(from, from+n) {
			out = append(out, terminal.LinkMatch{From: from, To: from + n, Target: fileLink(path)})
			taken = append(taken, [2]int{from, from + n})
		}
	}
	// Matches never overlap; callers walk them left to right.
	slices.SortFunc(out, func(a, b terminal.LinkMatch) int { return a.From - b.From })
	return out
}

// resolveLinkPath returns the existing absolute path text names and how many
// bytes of text it used. Non-ASCII text glued to the end is dropped when
// the whole does not exist.
func resolveLinkPath(text, dir, home string) (string, int, bool) {
	try := func(text string) (string, bool) {
		p := lineSuffix.ReplaceAllString(text, "")
		switch {
		case p == "":
			return "", false
		case p == "~" || strings.HasPrefix(p, "~/"):
			if home == "" {
				return "", false
			}
			p = filepath.Join(home, p[1:])
		case !filepath.IsAbs(p):
			if !filepath.IsAbs(dir) {
				return "", false
			}
			p = filepath.Join(dir, p)
		}
		p = filepath.Clean(p)
		return p, linkPathExists(p)
	}
	if p, ok := try(text); ok {
		return p, len(text), true
	}
	if t := trimLink(strings.TrimRightFunc(text, func(r rune) bool { return r >= utf8.RuneSelf })); t != text && t != "" {
		if p, ok := try(t); ok {
			return p, len(t), true
		}
	}
	return "", 0, false
}

// Existence checks run while painting hovered terminal lines and chat
// messages, so results are kept briefly.
var linkStats struct {
	sync.Mutex
	seen map[string]linkStat
}

type linkStat struct {
	ok bool
	at time.Time
}

func linkPathExists(path string) bool {
	now := time.Now()
	linkStats.Lock()
	if s, found := linkStats.seen[path]; found && now.Sub(s.at) < 3*time.Second {
		linkStats.Unlock()
		return s.ok
	}
	linkStats.Unlock()
	_, err := os.Stat(path)
	linkStats.Lock()
	if linkStats.seen == nil || len(linkStats.seen) >= 1024 {
		linkStats.seen = map[string]linkStat{}
	}
	linkStats.seen[path] = linkStat{err == nil, now}
	linkStats.Unlock()
	return err == nil
}

// fileLink is the file:// URL of an absolute path.
func fileLink(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/x
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// localLinkPath returns the path of a file:// URL on this machine.
func localLinkPath(target string) (string, bool) {
	u, err := url.Parse(target)
	if err != nil || !strings.EqualFold(u.Scheme, "file") || u.Path == "" {
		return "", false
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		if host, err := os.Hostname(); err != nil || !strings.EqualFold(u.Host, host) {
			return "", false
		}
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) > 2 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	p = filepath.FromSlash(p)
	return p, filepath.IsAbs(p)
}

// Opening these runs code, so a click only reveals them.
var runnableExtensions = map[string]bool{
	".app": true, ".command": true, ".tool": true, ".terminal": true, ".workflow": true, ".scpt": true,
	".scptd": true, ".applescript": true, ".pkg": true, ".mpkg": true, ".jar": true, ".sh": true,
	".bash": true, ".zsh": true, ".fish": true, ".csh": true, ".py": true, ".rb": true, ".pl": true,
	".exe": true, ".com": true, ".bat": true, ".cmd": true, ".ps1": true, ".vbs": true, ".js": true,
	".jse": true, ".wsf": true, ".msi": true, ".lnk": true, ".url": true, ".scr": true, ".desktop": true,
	".appimage": true, ".run": true, ".webloc": true, ".inetloc": true, ".fileloc": true,
}

// safeToOpen reports whether opening path with its default application
// cannot run it: a plain directory, or a non-executable document.
func safeToOpen(path string) bool {
	if runnableExtensions[strings.ToLower(filepath.Ext(path))] {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.IsDir() || info.Mode().IsRegular() && info.Mode().Perm()&0o111 == 0
}

// openLink opens a clicked link. Local file links are honored only from
// sources on this machine (local is false for SSH panes).
func (w *Window) openLink(target string, local bool) {
	if path, ok := localLinkPath(target); ok {
		if local {
			w.openLocalPath(path)
		}
		return
	}
	if !shell.Allowed(target) || w.manager == nil {
		return
	}
	w.manager.app.Post(func() { w.fileActionError(shell.OpenURL(w.manager.app, target)) })
}

// openLocalPath shows a path inside the session directory in the Files tab
// (text, images, folders); anything else opens with its default
// application, or is revealed when opening could run it.
func (w *Window) openLocalPath(path string) {
	s := w.state.Session(w.view.session)
	if s != nil && w.client != nil && w.client.Welcome.Capabilities&ipc.TypedTabsV1 != 0 {
		if dir := expandHome(s.Dir, w.home); filepath.IsAbs(dir) {
			if rel, err := filepath.Rel(dir, path); err == nil && filepath.IsLocal(rel) {
				var relative []byte
				if rel != "." {
					relative = []byte(filepath.ToSlash(rel))
				}
				w.openInspectionTabIn(model.FilesTab, relative, true)
				return
			}
		}
	}
	if w.manager == nil {
		return
	}
	open := shell.OpenPath
	if !safeToOpen(path) {
		open = shell.RevealPath
	}
	w.manager.app.Post(func() { w.fileActionError(open(w.manager.app, path)) })
}

func expandHome(path, home string) string {
	if home != "" && (path == "~" || strings.HasPrefix(path, "~/")) {
		return filepath.Join(home, path[1:])
	}
	return path
}

// linkifyMarkdown turns local paths in chat Markdown into file links: code
// spans that name an existing path, and existing paths in plain text.
// Fenced code, links, autolinks and HTML stay as written; web URLs are
// already linked by the Markdown renderer.
func linkifyMarkdown(source, dir, home string) string {
	var out strings.Builder
	fence := ""
	for i, line := range strings.Split(source, "\n") {
		if i > 0 {
			out.WriteByte('\n')
		}
		trimmed := strings.TrimLeft(line, " ")
		if marker := fenceMarker(trimmed); marker != "" && len(line)-len(trimmed) < 4 {
			if fence == "" {
				fence = marker
			} else if strings.HasPrefix(trimmed, fence) && strings.TrimSpace(strings.TrimLeft(trimmed, fence[:1])) == "" {
				fence = ""
			}
			out.WriteString(line)
			continue
		}
		if fence != "" {
			out.WriteString(line)
			continue
		}
		linkifyMarkdownLine(&out, line, dir, home)
	}
	return out.String()
}

func fenceMarker(line string) string {
	for _, c := range []string{"`", "~"} {
		n := len(line) - len(strings.TrimLeft(line, c))
		if n >= 3 {
			return strings.Repeat(c, n)
		}
	}
	return ""
}

func linkifyMarkdownLine(out *strings.Builder, line, dir, home string) {
	plain := 0 // start of the pending plain text
	flush := func(end int) {
		text := line[plain:end]
		at := 0
		for _, m := range linkMatches(text, dir, home, true) {
			if _, ok := localLinkPath(m.Target); !ok {
				continue
			}
			out.WriteString(text[at:m.From])
			out.WriteString("[" + text[m.From:m.To] + "](" + m.Target + ")")
			at = m.To
		}
		out.WriteString(text[at:])
	}
	for i := 0; i < len(line); {
		switch c := line[i]; {
		case c == '\\' && i+1 < len(line):
			i += 2
		case c == '`':
			n := len(line[i:]) - len(strings.TrimLeft(line[i:], "`"))
			e := strings.Index(line[i+n:], strings.Repeat("`", n))
			if e < 0 {
				i += n
				continue
			}
			end := i + n + e + n
			code := strings.TrimSpace(line[i+n : i+n+e])
			path, used, ok := resolveLinkPath(code, dir, home)
			flush(i)
			if ok && used == len(code) {
				out.WriteString("[" + line[i:end] + "](" + fileLink(path) + ")")
			} else {
				out.WriteString(line[i:end])
			}
			i, plain = end, end
		case c == '[' || c == '!' && strings.HasPrefix(line[i:], "!["):
			end := markdownLinkEnd(line, i)
			if end < 0 {
				i++
				continue
			}
			flush(i)
			out.WriteString(line[i:end])
			i, plain = end, end
		case c == '<':
			e := strings.IndexByte(line[i:], '>')
			if e < 0 {
				i++
				continue
			}
			flush(i)
			out.WriteString(line[i : i+e+1])
			i, plain = i+e+1, i+e+1
		default:
			i++
		}
	}
	flush(len(line))
}

// markdownLinkEnd returns the end of the inline link or image at i
// ("[text](dest)" or "![alt](src)"), or -1.
func markdownLinkEnd(line string, i int) int {
	if line[i] == '!' {
		i++
	}
	depth := 0
	j := i
	for ; j < len(line); j++ {
		switch line[j] {
		case '\\':
			j++
		case '[':
			depth++
		case ']':
			depth--
		}
		if depth == 0 {
			break
		}
	}
	if j >= len(line)-1 || line[j+1] != '(' {
		return -1
	}
	depth = 0
	for k := j + 1; k < len(line); k++ {
		switch line[k] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return k + 1
			}
		}
	}
	return -1
}

// terminalLinkDirectory is the directory relative paths in pane id resolve
// against, and whether its paths are on this machine.
func (w *Window) terminalLinkDirectory(id string) (string, bool) {
	s := w.state.Session(w.view.session)
	if s == nil || s.Pane(id) == nil || !w.acceptsLocalPaths(id) {
		return "", false
	}
	if dir := s.Pane(id).CurrentDir; filepath.IsAbs(dir) {
		return dir, true
	}
	return expandHome(s.Dir, w.home), true
}

// linkified caches linkifyMarkdown per chat event; a streaming message is
// redone when its text changes.
func (v *chatView) linkified(id, source, dir, home string) string {
	if cached, ok := v.linkedText[id]; ok && cached[0] == source {
		return cached[1]
	}
	if v.linkedText == nil {
		v.linkedText = map[string][2]string{}
	}
	out := linkifyMarkdown(source, dir, home)
	v.linkedText[id] = [2]string{source, out}
	return out
}

// chatTextSpans splits plain text into spans, linking web URLs and
// existing local paths.
func chatTextSpans(text, dir, home string) []ui.Span {
	var spans []ui.Span
	at := 0
	for _, m := range linkMatches(text, dir, home, true) {
		if m.From < at {
			continue
		}
		if m.From > at {
			spans = append(spans, ui.Span{Text: text[at:m.From]})
		}
		spans = append(spans, ui.Span{Text: text[m.From:m.To], Link: m.Target})
		at = m.To
	}
	if at < len(text) || len(spans) == 0 {
		spans = append(spans, ui.Span{Text: text[at:]})
	}
	return spans
}
