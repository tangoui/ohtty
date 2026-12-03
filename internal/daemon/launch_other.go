//go:build !windows

package daemon

import "github.com/tangoui/tango/sys/pty"

func launchable(o pty.Options) pty.Options { return o }

func launchProblem(pty.Options) error { return nil }
