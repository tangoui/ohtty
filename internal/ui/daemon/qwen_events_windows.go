package daemon

import (
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/tangoui/ohtty/internal/core/ipc"
)

// attachQwenEvents has Qwen Code write its JSON events to a regular file,
// read as it grows: Windows has no FIFO a program opens by path.
func attachQwenEvents(profile ipc.Profile, pane string, config *hostConfig) func() {
	if !config.QwenEvents {
		return func() {}
	}
	dir, err := os.MkdirTemp(profile.Root, "qwen-event-")
	if err != nil {
		return func() {}
	}
	path := filepath.Join(dir, "stream")
	file, err := os.OpenFile(path, os.O_RDONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		_ = os.RemoveAll(dir)
		return func() {}
	}
	config.Options.Args = append(config.Options.Args, "--json-file", path)
	config.Options.Env = append(config.Options.Env, "OHTTY_QWEN_MANAGED_RESULT=1")
	stop, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		defer file.Close()
		readQwenEvents(&growingFile{file: file, stop: stop}, profile, pane, config.Session, config.Instance)
	}()
	return func() {
		close(stop)
		<-finished
		_ = os.RemoveAll(dir)
	}
}

// growingFile reads a file another process writes, waiting at its end for
// more until stop is closed.
type growingFile struct {
	file   *os.File
	offset int64
	stop   chan struct{}
}

func (g *growingFile) Read(p []byte) (int, error) {
	for {
		n, err := g.file.Read(p)
		g.offset += int64(n)
		if n > 0 || err != io.EOF {
			return n, err
		}
		// Qwen Code truncates the file when it opens it.
		if info, err := g.file.Stat(); err == nil && info.Size() < g.offset {
			if _, err := g.file.Seek(0, io.SeekStart); err != nil {
				return 0, err
			}
			g.offset = 0
			continue
		}
		select {
		case <-g.stop:
			return 0, io.EOF
		case <-time.After(200 * time.Millisecond):
		}
	}
}
