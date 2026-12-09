package fswatch

import (
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
)

type windowsRead struct {
	dir     windows.Handle
	overlap windows.Overlapped
	buf     [64 * 1024]byte
	subtree bool
	pending bool
}

func openWindowsRead(path string, subtree bool) (*windowsRead, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	dir, err := windows.CreateFile(name, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, err
	}
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(dir)
		return nil, err
	}
	r := &windowsRead{dir: dir, subtree: subtree, overlap: windows.Overlapped{HEvent: event}}
	if err := r.arm(); err != nil {
		r.close()
		return nil, err
	}
	return r, nil
}

func (r *windowsRead) arm() error {
	event := r.overlap.HEvent
	if err := windows.ResetEvent(event); err != nil {
		return err
	}
	r.overlap = windows.Overlapped{HEvent: event}
	mask := uint32(windows.FILE_NOTIFY_CHANGE_DIR_NAME)
	if r.subtree {
		mask |= windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_SIZE |
			windows.FILE_NOTIFY_CHANGE_LAST_WRITE | windows.FILE_NOTIFY_CHANGE_CREATION
	}
	err := windows.ReadDirectoryChanges(r.dir, &r.buf[0], uint32(len(r.buf)), r.subtree, mask, nil, &r.overlap, 0)
	if err != nil && !errors.Is(err, windows.ERROR_IO_PENDING) {
		return err
	}
	r.pending = true
	return nil
}

func (r *windowsRead) finish(wait bool) (uint32, error) {
	var size uint32
	err := windows.GetOverlappedResult(r.dir, &r.overlap, &size, wait)
	r.pending = false
	return size, err
}

func (r *windowsRead) close() {
	if r.pending {
		windows.CancelIoEx(r.dir, &r.overlap)
		r.finish(true)
	}
	windows.CloseHandle(r.overlap.HEvent)
	windows.CloseHandle(r.dir)
}

type windowsWatcher struct {
	once sync.Once
	stop windows.Handle
	done chan struct{}
	c    *coalescer
}

func watch(root string, _ Options, c *coalescer) (Stopper, error) {
	read, err := openWindowsRead(root, true)
	if err != nil {
		return nil, fmt.Errorf("fswatch: watch %q: %w", root, err)
	}
	var parent *windowsRead
	if dir := filepath.Dir(root); dir != root {
		parent, err = openWindowsRead(dir, false)
		if err != nil {
			read.close()
			return nil, fmt.Errorf("fswatch: watch parent of %q: %w", root, err)
		}
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		read.close()
		if parent != nil {
			parent.close()
		}
		return nil, err
	}
	w := &windowsWatcher{stop: stop, done: make(chan struct{}), c: c}
	go func() {
		defer close(w.done)
		defer read.close()
		if parent != nil {
			defer parent.close()
		}
		if err := w.run(root, read, parent); err != nil {
			// An error callback may call Stop, which waits for this loop.
			go c.add(rawEvent{err: fmt.Errorf("fswatch: watch %q: %w", root, err)})
		}
	}()
	return w, nil
}

func (w *windowsWatcher) Stop() {
	w.once.Do(func() {
		w.c.stop()
		windows.SetEvent(w.stop)
		<-w.done
		windows.CloseHandle(w.stop)
	})
}

func (w *windowsWatcher) run(root string, read, parent *windowsRead) error {
	handles := []windows.Handle{w.stop, read.overlap.HEvent}
	if parent != nil {
		handles = append(handles, parent.overlap.HEvent)
	}
	name := filepath.Base(root)
	for {
		index, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		if err != nil {
			return err
		}
		var r *windowsRead
		switch index {
		case windows.WAIT_OBJECT_0:
			return nil
		case windows.WAIT_OBJECT_0 + 1:
			r = read
		case windows.WAIT_OBJECT_0 + 2:
			r = parent
		default:
			return fmt.Errorf("unexpected wait result %d", index)
		}
		size, err := r.finish(false)
		if err != nil && !errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR) {
			return err
		}
		if size == 0 || errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR) {
			if r == parent {
				// The parent stream may have lost a rename or removal of root.
				return errors.New("lost directory notifications in the parent")
			}
			w.c.add(rawEvent{overflow: true})
		} else {
			rootMoved := false
			valid := readWindowsNotifications(r.buf[:size], func(action uint32, rel string) {
				if r == read {
					w.c.add(rawEvent{rel: rel})
				} else if strings.EqualFold(rel, name) {
					rootMoved = rootMoved || action == windows.FILE_ACTION_REMOVED || action == windows.FILE_ACTION_RENAMED_OLD_NAME
				}
			})
			if rootMoved || !valid && r == parent {
				return errors.New("watched directory moved or was removed")
			}
			if !valid {
				w.c.add(rawEvent{overflow: true})
			}
		}
		if err := r.arm(); err != nil {
			return err
		}
	}
}

func readWindowsNotifications(buf []byte, handle func(action uint32, rel string)) bool {
	const header = 12 // NextEntryOffset, Action, FileNameLength
	for len(buf) >= header {
		next := int(binary.LittleEndian.Uint32(buf))
		action := binary.LittleEndian.Uint32(buf[4:])
		length := int(binary.LittleEndian.Uint32(buf[8:]))
		if length <= 0 || length%2 != 0 || length > len(buf)-header ||
			next != 0 && (next < header+length || next > len(buf)) {
			return false
		}
		units := make([]uint16, length/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(buf[header+2*i:])
		}
		handle(action, filepath.ToSlash(windows.UTF16ToString(units)))
		if next == 0 {
			return true
		}
		buf = buf[next:]
	}
	return false
}
