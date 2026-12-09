package window

import (
	"bytes"
	"io"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/tangoui/ohtty/internal/core/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/terminal"
)

func TestPastePathsQuoteForTheShell(t *testing.T) {
	for _, tc := range []struct {
		paths []string
		shell pathShell
		want  string
	}{
		{[]string{`C:\Users\me\My Shot.png`}, gitBashShell, `C:/Users/me/My\ Shot.png`},
		{[]string{`D:\My Shot.png`}, wslShell, `/mnt/d/My\ Shot.png`},
		{[]string{"/tmp/good", "/tmp/line\nbreak"}, posixShell, ""},
		{[]string{"/tmp/a.png"}, posixShell, "/tmp/a.png"},
		{[]string{"/Users/me/My Shot (1).png", "/tmp/截图.png"}, posixShell, `/Users/me/My\ Shot\ \(1\).png /tmp/截图.png`},
		{[]string{"/tmp/it's"}, posixShell, `/tmp/it\'s`},
		{[]string{`C:\Users\me\a b.png`, `C:\x.png`}, cmdShell, `"C:\Users\me\a b.png" C:\x.png`},
	} {
		if got := pastePaths(tc.paths, tc.shell); got != tc.want {
			t.Errorf("pastePaths(%q, %v) = %q, want %q", tc.paths, tc.shell, got, tc.want)
		}
	}
}

func TestSaveClipboardImage(t *testing.T) {
	root := t.TempDir()
	path, err := saveClipboardImage(root, []byte("png"))
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "png" || !strings.HasSuffix(path, ".png") {
		t.Fatalf("saved %q: %q, %v", path, data, err)
	}
}

// Files dropped on a local terminal reach its program as their paths; an
// SSH pane takes no drop, since local paths mean nothing remotely.
func TestDroppedFilesPasteIntoLocalTerminal(t *testing.T) {
	for _, tc := range []struct {
		name, host, launched, foreground, want string
	}{
		{"local", "", "zsh", "", `/tmp/My\ Shot.png`},
		{"pwsh", "", "pwsh.exe", "", `'/tmp/My Shot.png'`},
		{"cmd inside pwsh", "", "pwsh.exe", "cmd.exe", `"/tmp/My Shot.png"`},
		{"bash inside cmd", "", "cmd.exe", "bash.exe", `/tmp/My\ Shot.png`},
		{"ssh inside shell", "", "zsh", "ssh", ""},
		{"ssh", "server", "pwsh.exe", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := &recordingConn{done: make(chan struct{}), drained: make(chan struct{})}
			term := terminal.New(terminal.Options{Conn: conn})
			t.Cleanup(func() { _ = term.Close() })
			s := model.Session{ID: "s", Tabs: []model.Tab{{ID: "t", HostID: tc.host, Kind: model.TerminalTab,
				Root: &model.Node{PaneID: "p"}, Panes: []model.Pane{{ID: "p", Status: model.Running, Command: model.Command{Kind: model.Shell}, LastCommand: tc.launched, Foreground: tc.foreground}}}}}
			w := &Window{state: model.State{Sessions: []model.Session{s}}, view: selection{session: "s", tab: "t", pane: "p"}}
			view := &paneView{term: term, source: newPaneSource(t.Context(), "p")}
			w.terms = map[string]*paneView{"p": view}
			d := ui.NewDriver(func(c *ui.Context) { w.renderTerminal(c, "p", view) }, ui.DriverOptions{Width: 400, Height: 200})
			d.Settle()
			d.DropFiles(geom.Pt(200, 100), "/tmp/My Shot.png")
			d.Settle()
			// Settle drains UI events, but terminal writes use a separate FIFO.
			// A marker also proves the SSH case has no pending paste.
			if term.SendInput([]byte{0}).AcceptedBytes != 1 {
				t.Fatal("terminal rejected marker")
			}
			<-conn.drained
			if got := strings.TrimSuffix(conn.written(), "\x00"); got != tc.want {
				t.Fatalf("terminal received %q, want %q", got, tc.want)
			}
		})
	}
}

type recordingConn struct {
	done    chan struct{}
	drained chan struct{}
	once    sync.Once
	mu      sync.Mutex
	in      bytes.Buffer
}

func (*recordingConn) Resize(int, int, int, int) error { return nil }
func (c *recordingConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n, err := c.in.Write(b)
	if bytes.IndexByte(b, 0) >= 0 {
		close(c.drained)
	}
	return n, err
}
func (c *recordingConn) Read([]byte) (int, error) {
	<-c.done
	return 0, io.EOF
}
func (c *recordingConn) Close() error {
	c.once.Do(func() { close(c.done) })
	return nil
}
func (c *recordingConn) written() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.in.String()
}
