package window

import (
	"testing"
	"time"
)

func TestHiddenTrimOncePerHiddenStretch(t *testing.T) {
	var fire func()
	stopped := 0
	h := hiddenTrim{after: func(d time.Duration, fn func()) func() bool {
		if d != hiddenTrimDelay {
			t.Fatalf("delay %v", d)
		}
		fire = fn
		return func() bool { stopped++; return true }
	}}
	trims := 0
	post := func(fn func()) { fn() }
	trim := func() { trims++ }

	h.update(true, post, trim)
	h.update(false, post, trim) // back in sight before the delay
	if stopped != 1 {
		t.Fatal("showing the window did not cancel the pending trim")
	}
	fire() // a timer that fired while being stopped
	if trims != 0 {
		t.Fatal("a cancelled trim ran")
	}

	h.update(true, post, trim)
	h.update(true, post, trim) // repeated notifications while hidden
	fire()
	if trims != 1 {
		t.Fatalf("trims = %d after staying hidden", trims)
	}
	h.update(true, post, trim)
	if trims != 1 || h.pending != nil {
		t.Fatal("a hidden window trimmed twice")
	}
	h.update(false, post, trim)
	h.update(true, post, trim)
	fire()
	if trims != 2 {
		t.Fatal("hiding again did not trim again")
	}
}
