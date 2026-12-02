//go:build !darwin || ios

package window

import "github.com/tangoui/tango"

func attentionOnScreen(*tango.Surface) bool { return true }

func watchAttentionVisibility(*tango.Surface, func()) func() { return func() {} }
