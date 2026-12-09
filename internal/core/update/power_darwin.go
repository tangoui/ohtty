package update

import (
	"math"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var idleFunction = sync.OnceValue(func() func(int32, uint32) float64 {
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY)
	if err != nil {
		return nil
	}
	var query func(int32, uint32) float64
	purego.RegisterLibFunc(&query, lib, "CGEventSourceSecondsSinceLastEventType")
	return query
})

func systemIdle() time.Duration {
	secondsSinceInput := idleFunction()
	if secondsSinceInput == nil {
		return 0
	}
	// Combined session state, all event types.
	seconds := secondsSinceInput(0, math.MaxUint32)
	if seconds < 0 || math.IsInf(seconds, 0) || math.IsNaN(seconds) {
		return 0
	}
	return time.Duration(min(seconds, (24*time.Hour).Seconds()) * float64(time.Second))
}

// OnWake registers on the AppKit thread. Its cleanup runs on the same thread.
func OnWake(wake func()) func() {
	workspace := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace"))
	center := workspace.Send(objc.RegisterName("notificationCenter"))
	name := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), "NSWorkspaceDidWakeNotification")
	block := objc.NewBlock(func(_ objc.Block, _ objc.ID) { wake() })
	observer := center.Send(objc.RegisterName("addObserverForName:object:queue:usingBlock:"), name, objc.ID(0), objc.ID(0), block)
	block.Release()
	return func() { center.Send(objc.RegisterName("removeObserver:"), observer) }
}
