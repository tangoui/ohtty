//go:build darwin && !ios

package window

import (
	"github.com/ebitengine/purego/objc"
	"github.com/tangoui/tango"
)

func attentionOnScreen(surface *tango.Surface) bool {
	win := objc.ID(surface.Native())
	if win == 0 {
		return true // A Tango development host can own the native window.
	}
	const visible = 1 << 1 // NSWindowOcclusionStateVisible
	return win.Send(objc.RegisterName("isOnActiveSpace")) != 0 &&
		uintptr(win.Send(objc.RegisterName("occlusionState")))&visible != 0
}

func watchAttentionVisibility(surface *tango.Surface, changed func()) func() {
	win := objc.ID(surface.Native())
	if win == 0 {
		return func() {}
	}
	center := objc.ID(objc.GetClass("NSNotificationCenter")).Send(objc.RegisterName("defaultCenter"))
	workspace := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace"))
	workspaceCenter := workspace.Send(objc.RegisterName("notificationCenter"))
	queue := objc.ID(objc.GetClass("NSOperationQueue")).Send(objc.RegisterName("mainQueue"))
	block := objc.NewBlock(func(_ objc.Block, _ objc.ID) { changed() })
	defer block.Release()
	observe := func(center objc.ID, name string, object objc.ID) objc.ID {
		label := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), name)
		return center.Send(objc.RegisterName("addObserverForName:object:queue:usingBlock:"), label, object, queue, block)
	}
	occlusion := observe(center, "NSWindowDidChangeOcclusionStateNotification", win)
	space := observe(workspaceCenter, "NSWorkspaceActiveSpaceDidChangeNotification", 0)
	return func() {
		center.Send(objc.RegisterName("removeObserver:"), occlusion)
		workspaceCenter.Send(objc.RegisterName("removeObserver:"), space)
	}
}
