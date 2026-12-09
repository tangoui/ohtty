//go:build darwin && !ios && cgo

package main

import "C"

import (
	"os"
	"runtime"
	"unsafe"

	"github.com/tangoui/ohtty/internal/ui/app"
)

//export TangoMain
func TangoMain(argc C.int, argv **C.char) {
	// AppKit must run on the original thread of the native launcher.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	args := unsafe.Slice(argv, int(argc))
	os.Args = make([]string, len(args))
	for i, arg := range args {
		os.Args[i] = C.GoString(arg)
	}
	app.Main()
}

func main() {}
