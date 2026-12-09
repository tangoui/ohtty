package agent

import (
	"testing"
	"time"
)

func TestInventoryWorkersDispatchPastSlowProbe(t *testing.T) {
	release, visited, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	go func() {
		InventoryWorkers(7, 2, func(index int) {
			switch index {
			case 0:
				<-release
			case 6:
				close(visited)
			}
		})
		close(done)
	}()
	select {
	case <-visited:
	case <-time.After(2 * time.Second):
		t.Fatal("remaining probes waited for the slow probe")
	}
	select {
	case <-done:
		t.Fatal("scan ended before the slow probe finished")
	default:
	}
}
