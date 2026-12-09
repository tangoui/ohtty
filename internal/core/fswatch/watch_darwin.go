package fswatch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	fsNoDefer      = 0x02
	fsWatchRoot    = 0x04
	fsFileEvents   = 0x10
	fsDropped      = 0x01 | 0x02 | 0x04 // MustScanSubDirs, UserDropped, KernelDropped
	fsRootChanged  = 0x20
	fsUTF8Encoding = 0x08000100
)

type fsStreamContext struct {
	version                            int
	info, retain, release, description uintptr
}

type fsEventAPI struct {
	create           func(uintptr, uintptr, *fsStreamContext, uintptr, uint64, float64, uint32) uintptr
	setDispatchQueue func(uintptr, uintptr)
	start            func(uintptr) bool
	stop             func(uintptr)
	invalidate       func(uintptr)
	release          func(uintptr)
	createString     func(uintptr, string, uint32) uintptr
	createArray      func(uintptr, *uintptr, int, uintptr) uintptr
	cfRelease        func(uintptr)
	createQueue      func(string, uintptr) uintptr
	releaseQueue     func(uintptr)
	callback         uintptr
}

var (
	darwinAPI = sync.OnceValues(loadFSEvents)
	streamID  atomic.Uintptr
	streams   sync.Map // context ID -> *darwinWatcher
)

func loadFSEvents() (*fsEventAPI, error) {
	api := new(fsEventAPI)
	for _, lib := range []struct {
		path    string
		symbols []struct {
			name string
			fn   any
		}
	}{
		{"/System/Library/Frameworks/CoreServices.framework/CoreServices", []struct {
			name string
			fn   any
		}{
			{"FSEventStreamCreate", &api.create},
			{"FSEventStreamSetDispatchQueue", &api.setDispatchQueue},
			{"FSEventStreamStart", &api.start},
			{"FSEventStreamStop", &api.stop},
			{"FSEventStreamInvalidate", &api.invalidate},
			{"FSEventStreamRelease", &api.release},
		}},
		{"/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", []struct {
			name string
			fn   any
		}{
			{"CFStringCreateWithCString", &api.createString},
			{"CFArrayCreate", &api.createArray},
			{"CFRelease", &api.cfRelease},
		}},
		{"/usr/lib/libSystem.B.dylib", []struct {
			name string
			fn   any
		}{
			{"dispatch_queue_create", &api.createQueue},
			{"dispatch_release", &api.releaseQueue},
		}},
	} {
		handle, err := purego.Dlopen(lib.path, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			return nil, err
		}
		for _, sym := range lib.symbols {
			addr, err := purego.Dlsym(handle, sym.name)
			if err != nil {
				return nil, err
			}
			purego.RegisterFunc(sym.fn, addr)
		}
	}
	api.callback = purego.NewCallback(receiveFSEvents)
	return api, nil
}

type darwinWatcher struct {
	once                sync.Once
	api                 *fsEventAPI
	c                   *coalescer
	root                string
	info, stream, queue uintptr
	started             bool
}

func watch(root string, _ Options, c *coalescer) (Stopper, error) {
	stat, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !stat.IsDir() {
		return nil, fmt.Errorf("fswatch: %q is not a directory", root)
	}
	api, err := darwinAPI()
	if err != nil {
		return nil, err
	}
	cfPath := api.createString(0, root, fsUTF8Encoding)
	if cfPath == 0 {
		return nil, errors.New("fswatch: cannot encode FSEvents root")
	}
	defer api.cfRelease(cfPath)
	paths := api.createArray(0, &cfPath, 1, 0)
	if paths == 0 {
		return nil, errors.New("fswatch: cannot allocate FSEvents paths")
	}
	defer api.cfRelease(paths)
	queue := api.createQueue("ohtty.fswatch", 0)
	if queue == 0 {
		return nil, errors.New("fswatch: cannot allocate FSEvents queue")
	}
	w := &darwinWatcher{api: api, c: c, root: root, info: streamID.Add(1), queue: queue}
	ctx := fsStreamContext{info: w.info}
	w.stream = api.create(0, api.callback, &ctx, paths, ^uint64(0), 0.05, fsFileEvents|fsNoDefer|fsWatchRoot)
	if w.stream == 0 {
		api.releaseQueue(queue)
		return nil, errors.New("fswatch: cannot create FSEvents stream")
	}
	api.setDispatchQueue(w.stream, queue)
	streams.Store(w.info, w)
	w.started = api.start(w.stream)
	if !w.started {
		w.Stop()
		return nil, errors.New("fswatch: cannot start FSEvents stream")
	}
	return w, nil
}

func (w *darwinWatcher) Stop() {
	w.once.Do(func() {
		w.c.stop()
		streams.Delete(w.info)
		if w.started {
			w.api.stop(w.stream)
		}
		w.api.invalidate(w.stream)
		w.api.release(w.stream)
		w.api.releaseQueue(w.queue)
	})
}

func receiveFSEvents(_ uintptr, info, count uintptr, paths **byte, flags *uint32, _ *uint64) {
	value, ok := streams.Load(info)
	if !ok {
		return
	}
	w := value.(*darwinWatcher)
	pathList := unsafe.Slice(paths, count)
	flagList := unsafe.Slice(flags, count)
	for i, flag := range flagList {
		switch {
		case flag&fsRootChanged != 0:
			go w.c.add(rawEvent{err: fmt.Errorf("fswatch: FSEvents root changed: %q", w.root)})
			return
		case flag&fsDropped != 0:
			w.c.add(rawEvent{overflow: true})
		default:
			name := fsEventPath(pathList[i])
			rel, err := filepath.Rel(w.root, name)
			if err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
				w.c.add(rawEvent{rel: rel})
			}
		}
	}
}

func fsEventPath(p *byte) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}
