package fswatch

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

const inotifyMask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MODIFY | unix.IN_CLOSE_WRITE |
	unix.IN_ATTRIB | unix.IN_MOVED_FROM | unix.IN_MOVED_TO | unix.IN_DELETE_SELF |
	unix.IN_MOVE_SELF | unix.IN_ONLYDIR | unix.IN_DONT_FOLLOW

type linuxWatcher struct {
	once      sync.Once
	root      string
	opts      Options
	c         *coalescer
	fd        int
	stopFD    int
	done      chan struct{}
	dirs      map[int]string
	ancestors map[int]struct{}
	count     atomic.Int32
}

func watch(root string, opts Options, c *coalescer) (Stopper, error) {
	opts.MaxWatches = min(opts.MaxWatches, 8192)
	stopFD, err := unix.Eventfd(0, unix.EFD_CLOEXEC|unix.EFD_NONBLOCK)
	if err != nil {
		return nil, err
	}
	w := &linuxWatcher{root: root, opts: opts, c: c, fd: -1, stopFD: stopFD, done: make(chan struct{})}
	if err := w.registerTree(); err != nil {
		w.closeInotify()
		unix.Close(stopFD)
		return nil, fmt.Errorf("fswatch: watch %q: %w", root, err)
	}
	go func() {
		defer close(w.done)
		defer w.closeInotify()
		if err := w.run(); err != nil {
			// An error callback may call Stop, which waits for this loop.
			go c.add(rawEvent{err: fmt.Errorf("fswatch: watch %q: %w", root, err)})
		}
	}()
	return w, nil
}

func (w *linuxWatcher) Stop() {
	w.once.Do(func() {
		w.c.stop()
		var signal [8]byte
		binary.NativeEndian.PutUint64(signal[:], 1)
		for {
			if _, err := unix.Write(w.stopFD, signal[:]); err != unix.EINTR {
				break
			}
		}
		<-w.done
		unix.Close(w.stopFD)
	})
}

func (w *linuxWatcher) closeInotify() {
	if w.fd >= 0 {
		unix.Close(w.fd)
		w.fd = -1
	}
}

func (w *linuxWatcher) registerTree() error {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return err
	}
	w.fd, w.dirs = fd, make(map[int]string)
	w.ancestors = make(map[int]struct{})
	w.count.Store(0)
	for dir := w.root; ; {
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
		wd, err := unix.InotifyAddWatch(w.fd, dir, unix.IN_MOVE_SELF|unix.IN_DELETE_SELF|unix.IN_ONLYDIR|unix.IN_DONT_FOLLOW)
		if err != nil {
			return err
		}
		w.ancestors[wd] = struct{}{}
	}
	return w.addTree(".", false)
}

func (w *linuxWatcher) addTree(dir string, reportNew bool) error {
	return filepath.WalkDir(filepath.Join(w.root, dir), func(name string, entry fs.DirEntry, err error) error {
		rel, relErr := filepath.Rel(w.root, name)
		if relErr != nil {
			return relErr
		}
		if err != nil {
			if rel != "." && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ENOTDIR)) {
				return nil // A child can disappear while we register the tree.
			}
			return err
		}
		if !entry.IsDir() {
			if rel == "." {
				return errors.New("root is not a directory")
			}
			if reportNew {
				w.c.add(rawEvent{rel: rel})
			}
			return nil
		}
		if w.skipDir(rel) {
			return fs.SkipDir
		}
		if len(w.dirs) >= w.opts.MaxWatches {
			return fmt.Errorf("inotify directory limit (%d) reached", w.opts.MaxWatches)
		}
		wd, err := unix.InotifyAddWatch(w.fd, name, inotifyMask)
		if rel != "." && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.ENOTDIR)) {
			return fs.SkipDir
		}
		if err != nil {
			return err
		}
		if _, ancestor := w.ancestors[wd]; ancestor {
			return fmt.Errorf("directory %q aliases an ancestor", rel)
		}
		if previous, ok := w.dirs[wd]; ok && previous != rel {
			return fmt.Errorf("directory %q is already watched as %q", rel, previous)
		}
		w.dirs[wd] = rel
		w.count.Store(int32(len(w.dirs)))
		if reportNew && rel != dir {
			w.c.add(rawEvent{rel: rel})
		}
		return nil
	})
}

func (w *linuxWatcher) skipDir(rel string) bool {
	return rel == "node_modules" || strings.HasSuffix(rel, "/node_modules") ||
		rel == ".git/objects" || rel == ".git/logs" ||
		w.opts.GitDir && (rel == "objects" || rel == "logs")
}

func (w *linuxWatcher) run() error {
	var buf [64 * 1024]byte
	fds := []unix.PollFd{{Fd: int32(w.stopFD), Events: unix.POLLIN}, {Events: unix.POLLIN}}
	for {
		fds[1].Fd = int32(w.fd)
		if _, err := unix.Poll(fds, -1); err != nil {
			if err == unix.EINTR {
				continue
			}
			return err
		}
		if fds[0].Revents != 0 {
			return nil
		}
		if fds[1].Revents&unix.POLLIN == 0 {
			return errors.New("inotify descriptor stopped reporting events")
		}
		n, err := unix.Read(w.fd, buf[:])
		if err == unix.EINTR || err == unix.EAGAIN {
			continue
		}
		if err != nil {
			return err
		}
		if err := w.readEvents(buf[:n]); err != nil {
			return err
		}
	}
}

func (w *linuxWatcher) readEvents(buf []byte) error {
	const header = unix.SizeofInotifyEvent
	for len(buf) >= header {
		wd := int(int32(binary.NativeEndian.Uint32(buf)))
		mask := binary.NativeEndian.Uint32(buf[4:])
		nameSize := int(binary.NativeEndian.Uint32(buf[12:]))
		if nameSize > len(buf)-header {
			return errors.New("truncated inotify event")
		}
		name, _, _ := bytes.Cut(buf[header:header+nameSize], []byte{0})
		buf = buf[header+nameSize:]
		if mask&unix.IN_Q_OVERFLOW != 0 {
			// Lost events may include directory additions and removals.
			w.closeInotify()
			if err := w.registerTree(); err != nil {
				return err
			}
			w.c.add(rawEvent{overflow: true})
			return nil
		}
		if _, ancestor := w.ancestors[wd]; ancestor {
			if mask&(unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_UNMOUNT|unix.IN_IGNORED) != 0 {
				return errors.New("an ancestor of the watched directory moved, was removed or was unmounted")
			}
			continue
		}
		dir, ok := w.dirs[wd]
		if !ok {
			continue
		}
		if dir == "." && mask&(unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_UNMOUNT|unix.IN_IGNORED) != 0 {
			return errors.New("watched directory moved, was removed or was unmounted")
		}
		if mask&unix.IN_IGNORED != 0 {
			delete(w.dirs, wd)
			w.count.Store(int32(len(w.dirs)))
			continue
		}
		if len(name) == 0 {
			// Child directory changes are reported by their parent watches.
			continue
		}
		rel := path.Join(dir, string(name))
		if mask&unix.IN_ISDIR != 0 {
			switch {
			case mask&(unix.IN_MOVED_FROM|unix.IN_DELETE) != 0:
				w.removeTree(rel)
			case mask&(unix.IN_MOVED_TO|unix.IN_CREATE) != 0 && !w.skipDir(rel):
				if err := w.addTree(rel, true); err != nil {
					return err
				}
			}
		}
		w.c.add(rawEvent{rel: rel})
	}
	return nil
}

func (w *linuxWatcher) removeTree(rel string) {
	for wd, dir := range w.dirs {
		if dir == rel || strings.HasPrefix(dir, rel+"/") {
			unix.InotifyRmWatch(w.fd, uint32(wd))
			delete(w.dirs, wd)
		}
	}
	w.count.Store(int32(len(w.dirs)))
}

func watchCount(s Stopper) int { return int(s.(*linuxWatcher).count.Load()) }
