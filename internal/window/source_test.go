package window

import (
	"errors"
	"io"
	"testing"
	"time"
)

func TestPaneSourceCloseUnblocksIO(t *testing.T) {
	source := newPaneSource(t.Context(), "pane")
	defer source.Close()
	errs := make(chan error, 1)
	go func() {
		_, err := source.next()
		errs <- err
	}()
	if _, err := source.Write([]byte("input")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errs:
		if !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("closing a disconnected terminal left a reader blocked")
	}
}
