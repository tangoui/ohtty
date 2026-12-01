//go:build unix

package daemon

import "syscall"

const nonBlockingRead = syscall.O_NONBLOCK
