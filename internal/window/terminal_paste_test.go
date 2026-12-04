package window

import (
	"bytes"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tangoui/ohtty/internal/model"
	"github.com/tangoui/tango/ui"
	"github.com/tangoui/tango/ui/geom"
	"github.com/tangoui/tango/ui/terminal"
)

func TestPastePathsQuoteForTheShell(t *testing.T) {
	for _, tc := range []struct {
		paths   []string
		windows bool
		want    string
	}{
		{[]string{"/tmp/a.png"}, false, "/tmp/a.png"},
		{[]string{"/Users/me/My Shot (1).png", "/tmp/截图.png"}, false, `/Users/me/My\ Shot\ \(1\).png /tmp/截图.png`},
		{[]string{"/tmp/it's"}, false, `/tmp/it\'s`},
		{[]string{`C:\Users\me\a b.png`, `C:\x.png`}, true, `"C:\Users\me\a b.png" C:\x.png`},
	} {
		if got := pastePaths(tc.paths, tc.windows); got != tc.want {
			t.Errorf("pastePaths(%q, %v) = %q, want %q", tc.paths, tc.windows, got, tc.want)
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
		name, host, want string
	}{
		{"local", "", pastePaths([]string{"/tmp/My Shot.png"}, runtime.GOOS == "windows")},
		{"ssh", "server", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := &recordingConn{done: make(chan struct{})}
			term := terminal.New(terminal.Options{Conn: conn})
			t.Cleanup(func() { _ = term.Close() })
			s := model.Session{ID: "s", Tabs: []model.Tab{{ID: "t", HostID: tc.host, Kind: model.TerminalTab,
				Root: &model.Node{PaneID: "p"}, Panes: []model.Pane{{ID: "p", Status: model.Running}}}}}
			w := &Window{state: model.State{Sessions: []model.Session{s}}, view: selection{session: "s", tab: "t", pane: "p"}}
			view := &paneView{term: term, source: newPaneSource(t.Context(), "p")}
			w.terms = map[string]*paneView{"p": view}
			d := ui.NewDriver(func(c *ui.Context) { w.renderTerminal(c, "p", view) }, ui.DriverOptions{Width: 400, Height: 200})
			d.Settle()
			d.DropFiles(geom.Pt(200, 100), "/tmp/My Shot.png")
			d.Settle()
			// The terminal writes its input on its own goroutine.
			deadline := time.Now().Add(2 * time.Second)
			for tc.want != "" && !strings.Contains(conn.written(), tc.want) && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if tc.want == "" {
				time.Sleep(50 * time.Millisecond)
			}
			if got := conn.written(); !strings.Contains(got, tc.want) || tc.want == "" && got != "" {
				t.Fatalf("terminal received %q, want %q", got, tc.want)
			}
		})
	}
}

type recordingConn struct {
	done chan struct{}
	once sync.Once
	mu   sync.Mutex
	in   bytes.Buffer
}

func (*recordingConn) Resize(int, int, int, int) error { return nil }
func (c *recordingConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.in.Write(b)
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
