//go:build !darwin && !windows && !linux

package fswatch

func watch(string, Options, *coalescer) (Stopper, error) { return nil, ErrUnsupported }
